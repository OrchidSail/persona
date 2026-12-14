package persona.module.voice

import android.media.MediaCodec
import android.media.MediaFormat
import android.os.Build
import android.util.Log
import android.view.Surface
import java.nio.ByteBuffer
import java.util.concurrent.Executors
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Callbacks emitted by a [VoiceAvatarVideoDecoder] as H.264 access units are decoded.
 * All callbacks may run on the decoder's worker thread; consumers must be thread-safe.
 */
internal interface VoiceAvatarDecoderCallbacks {
    /**
     * Called for every decoded output frame (even hidden ones, so stall timers know the stream is alive).
     * Returns true if the decoder should render this frame to its attached Surface, or false to decode-and-drop.
     */
    fun onDecodedFrame(stamp: VoiceMediaStamp, size: VoiceAvatarVideoSize?): Boolean

    /** Called when the decoded video dimensions become known or change at a keyframe. */
    fun onVideoSize(size: VoiceAvatarVideoSize)
}

/** Abstraction for H.264 Annex-B decoding so JVM tests can substitute a deterministic fake decoder. */
internal interface VoiceAvatarVideoDecoder {
    fun attachSurface(surface: Surface?)
    fun decode(unit: VoiceAvatarAccessUnit)
    fun reset()
    fun close()
}

/**
 * Platform hardware H.264 Annex-B decoder backed by [MediaCodec] (`video/avc`) on a dedicated single-thread
 * worker (docs/assistant/voice.md §5.13).
 *
 * - Starts decoding at a keyframe carrying SPS + PPS (reconfiguring whenever SPS/PPS changes).
 * - Feeds every access unit in the run to `MediaCodec` even while hidden (e.g. cut by `clear(gen)` or during
 *   PCM fallback) so H.264 inter-frame prediction stays intact.
 * - Renders directly to the attached [Surface] when [VoiceAvatarDecoderCallbacks.onDecodedFrame] returns true,
 *   and releases without rendering (`render = false`) when hidden.
 */
internal class AndroidH264AvatarDecoder(
    private val callbacks: VoiceAvatarDecoderCallbacks,
    initialSize: VoiceAvatarVideoSize? = null,
) : VoiceAvatarVideoDecoder {
    private val executor = Executors.newSingleThreadExecutor { r ->
        Thread(r, "voice-avatar-h264").apply { isDaemon = true }
    }
    private val closed = AtomicBoolean(false)
    private val pendingStamps = LinkedBlockingQueue<VoiceMediaStamp>()

    // Accessed only on executor thread:
    private var surface: Surface? = null
    private var codec: MediaCodec? = null
    private var currentSps: ByteArray? = null
    private var currentPps: ByteArray? = null
    private var waitingForKey = true
    private var outputSize: VoiceAvatarVideoSize? = initialSize
    private var failures = 0

    override fun attachSurface(surface: Surface?) {
        if (closed.get()) return
        executor.execute {
            if (closed.get()) return@execute
            if (this.surface === surface) return@execute
            this.surface = surface
            val active = codec ?: return@execute
            if (surface != null && surface.isValid) {
                try {
                    active.setOutputSurface(surface)
                } catch (_: Exception) {
                    // Surface change rejected by this codec: rebuild on the next keyframe.
                    releaseCodec()
                    waitingForKey = true
                }
            } else {
                // Keep decoding off-surface until a surface returns: rebuild at next keyframe if needed.
                releaseCodec()
                waitingForKey = true
            }
        }
    }

    override fun decode(unit: VoiceAvatarAccessUnit) {
        if (closed.get()) return
        executor.execute {
            if (closed.get()) return@execute
            decodeOnWorker(unit)
        }
    }

    override fun reset() {
        if (closed.get()) return
        executor.execute {
            if (closed.get()) return@execute
            waitingForKey = true
            pendingStamps.clear()
            codec?.let {
                try {
                    it.flush()
                } catch (_: Exception) {
                    releaseCodec()
                }
            }
        }
    }

    override fun close() {
        if (!closed.compareAndSet(false, true)) return
        executor.execute {
            pendingStamps.clear()
            releaseCodec()
            surface = null
        }
        executor.shutdown()
        val _ = runCatching { executor.awaitTermination(300, TimeUnit.MILLISECONDS) }
    }

    private fun decodeOnWorker(unit: VoiceAvatarAccessUnit) {
        val nals = H264AnnexB.splitNalUnits(unit.annexB)
        if (nals.isEmpty()) return

        val foundSets = H264AnnexB.parameterSets(nals)
        val setsChanged = foundSets != null &&
            (!foundSets.first.contentEquals(currentSps) || !foundSets.second.contentEquals(currentPps))
        if (setsChanged) {
            currentSps = foundSets.first
            currentPps = foundSets.second
            releaseCodec()
            waitingForKey = true
        }

        val isKey = unit.keyframe || H264AnnexB.hasIdr(nals)
        if (waitingForKey) {
            if (!isKey || currentSps == null || currentPps == null) return
            waitingForKey = false
        }

        val active = ensureCodec() ?: run {
            waitingForKey = true
            return
        }

        val payload = H264AnnexB.stripAud(nals)
        if (payload.isEmpty()) return

        try {
            val inIndex = active.dequeueInputBuffer(INPUT_TIMEOUT_US)
            if (inIndex < 0) {
                // Drain output and retry once before dropping.
                drainOutput(active)
                val retry = active.dequeueInputBuffer(INPUT_TIMEOUT_US)
                if (retry < 0) {
                    recordFailure("input full")
                    return
                }
                queueInput(active, retry, payload, unit.stamp, isKey)
            } else {
                queueInput(active, inIndex, payload, unit.stamp, isKey)
            }
            drainOutput(active)
        } catch (error: Exception) {
            recordFailure(error.javaClass.simpleName)
            releaseCodec()
            waitingForKey = true
        }
    }

    private fun queueInput(codec: MediaCodec, index: Int, payload: ByteArray, stamp: VoiceMediaStamp, isKey: Boolean) {
        val buf = codec.getInputBuffer(index) ?: return
        buf.clear()
        if (payload.size > buf.capacity()) {
            recordFailure("payload>${buf.capacity()}")
            return
        }
        buf.put(payload)
        pendingStamps.offer(stamp)
        val flags = if (isKey) MediaCodec.BUFFER_FLAG_KEY_FRAME else 0
        codec.queueInputBuffer(index, 0, payload.size, stamp.ptsUs.coerceAtLeast(0L), flags)
    }

    private fun drainOutput(active: MediaCodec) {
        val info = MediaCodec.BufferInfo()
        while (!closed.get()) {
            val outIndex = active.dequeueOutputBuffer(info, OUTPUT_TIMEOUT_US)
            when {
                outIndex >= 0 -> {
                    val stamp = takeStamp(info.presentationTimeUs)
                    val render = if (stamp != null && surface?.isValid == true) {
                        callbacks.onDecodedFrame(stamp, outputSize)
                    } else {
                        if (stamp != null) callbacks.onDecodedFrame(stamp, outputSize)
                        false
                    }
                    active.releaseOutputBuffer(outIndex, render && surface?.isValid == true)
                }
                outIndex == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED -> {
                    val size = parseOutputSize(active.outputFormat)
                    if (size != null && size != outputSize) {
                        outputSize = size
                        callbacks.onVideoSize(size)
                    }
                }
                else -> break
            }
        }
    }

    private fun takeStamp(ptsUs: Long): VoiceMediaStamp? {
        val exact = pendingStamps.firstOrNull { it.ptsUs == ptsUs }
        if (exact != null) {
            pendingStamps.remove(exact)
            return exact
        }
        return pendingStamps.poll()
    }

    private fun ensureCodec(): MediaCodec? {
        codec?.let { return it }
        val sps = currentSps ?: return null
        val pps = currentPps ?: return null
        val width = outputSize?.width ?: DEFAULT_WIDTH
        val height = outputSize?.height ?: DEFAULT_HEIGHT
        return try {
            val format = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, width, height).apply {
                setByteBuffer("csd-0", ByteBuffer.wrap(H264AnnexB.withStartCode(sps)))
                setByteBuffer("csd-1", ByteBuffer.wrap(H264AnnexB.withStartCode(pps)))
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                    setInteger(MediaFormat.KEY_LOW_LATENCY, 1)
                }
            }
            val created = MediaCodec.createDecoderByType(MediaFormat.MIMETYPE_VIDEO_AVC)
            val targetSurface = surface?.takeIf { it.isValid }
            created.configure(format, targetSurface, null, 0)
            created.start()
            codec = created
            created
        } catch (error: Exception) {
            recordFailure("init:${error.javaClass.simpleName}")
            null
        }
    }

    private fun parseOutputSize(format: MediaFormat): VoiceAvatarVideoSize? {
        val width = if (format.containsKey("crop-left") && format.containsKey("crop-right")) {
            format.getInteger("crop-right") - format.getInteger("crop-left") + 1
        } else if (format.containsKey(MediaFormat.KEY_WIDTH)) {
            format.getInteger(MediaFormat.KEY_WIDTH)
        } else {
            0
        }
        val height = if (format.containsKey("crop-top") && format.containsKey("crop-bottom")) {
            format.getInteger("crop-bottom") - format.getInteger("crop-top") + 1
        } else if (format.containsKey(MediaFormat.KEY_HEIGHT)) {
            format.getInteger(MediaFormat.KEY_HEIGHT)
        } else {
            0
        }
        return if (width > 0 && height > 0) VoiceAvatarVideoSize(width, height) else null
    }

    private fun releaseCodec() {
        val active = codec ?: return
        codec = null
        pendingStamps.clear()
        val _ = runCatching { active.stop() }
        val _ = runCatching { active.release() }
    }

    private fun recordFailure(why: String) {
        failures++
        if (failures % 50 == 1) {
            Log.w(TAG, "avatar h264 decode error ($why, $failures so far); waiting for keyframe")
        }
    }

    companion object {
        private const val TAG = "PersonaVoice"
        private const val DEFAULT_WIDTH = 512
        private const val DEFAULT_HEIGHT = 512
        private const val INPUT_TIMEOUT_US = 10_000L
        private const val OUTPUT_TIMEOUT_US = 0L
    }
}

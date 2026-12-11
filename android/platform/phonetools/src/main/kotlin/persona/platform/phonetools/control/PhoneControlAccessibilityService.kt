package persona.platform.phonetools.control

import android.accessibilityservice.AccessibilityService
import android.accessibilityservice.AccessibilityServiceInfo
import android.accessibilityservice.GestureDescription
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Path
import android.os.Build
import android.os.Bundle
import android.util.Base64
import android.view.Display
import android.view.accessibility.AccessibilityEvent
import android.view.accessibility.AccessibilityNodeInfo
import android.view.accessibility.AccessibilityWindowInfo
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.suspendCancellableCoroutine
import java.io.ByteArrayOutputStream
import kotlin.coroutines.resume
import kotlin.math.max
import kotlin.math.roundToInt

/**
 * AccessibilityService powering remote UI tree collection, gesture dispatch, text input, and
 * API 30+ JPEG screenshots. Performs zero work when [PhoneControlGateState.isMasterEnabled] is false.
 */
class PhoneControlAccessibilityService : AccessibilityService() {

    override fun onServiceConnected() {
        super.onServiceConnected()
        serviceInfo?.let { info ->
            val needed = AccessibilityServiceInfo.FLAG_INCLUDE_NOT_IMPORTANT_VIEWS or
                AccessibilityServiceInfo.FLAG_RETRIEVE_INTERACTIVE_WINDOWS or
                AccessibilityServiceInfo.FLAG_REPORT_VIEW_IDS
            if ((info.flags and needed) != needed) {
                info.flags = info.flags or needed
                serviceInfo = info
            }
        }
        _instance.value = this
        PrivacySafePauseStore.onAccessibilityServiceConnected(this)
        TaskStatusOverlay.recheckActiveWindow()
    }

    // Screens are read on demand when a call asks. The only event used is a change in the window list, after which the
    // task status overlay checks that Android did not remove its window. Zero work while control is off.
    override fun onAccessibilityEvent(event: AccessibilityEvent?) {
        if (!PhoneControlGateState.isMasterEnabled()) return
        if (event?.eventType == AccessibilityEvent.TYPE_WINDOWS_CHANGED) TaskStatusOverlay.recheckActiveWindow()
    }

    override fun onInterrupt() = Unit

    override fun onUnbind(intent: Intent?): Boolean {
        val _ = _instance.compareAndSet(this, null)
        PrivacySafePauseStore.onAccessibilityServiceDisconnected()
        TaskStatusOverlay.recheckActiveWindow()
        return super.onUnbind(intent)
    }

    override fun onDestroy() {
        val _ = _instance.compareAndSet(this, null)
        PrivacySafePauseStore.onAccessibilityServiceDisconnected()
        super.onDestroy()
    }

    /**
     * Whether one of this app's accessibility overlay windows (the task status overlay) is on the default display's
     * window list, or null when the list cannot be read.
     */
    fun ownOverlayWindowShown(): Boolean? {
        if (!PhoneControlGateState.isMasterEnabled()) return null
        return runCatching {
            windows.any { window ->
                window.type == AccessibilityWindowInfo.TYPE_ACCESSIBILITY_OVERLAY && window.root?.packageName == packageName
            }
        }.getOrNull()
    }

    /** A global action (Back, Home, Recents); refused while the switch is off. */
    fun performControlGlobalAction(action: Int): Boolean {
        if (!PhoneControlGateState.isMasterEnabled()) return false
        return performGlobalAction(action)
    }

    fun windowsOnDisplay(displayId: Int): List<AccessibilityWindowInfo> {
        if (!PhoneControlGateState.isMasterEnabled()) return emptyList()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            return windowsOnAllDisplays[displayId].orEmpty()
        }
        if (displayId != Display.DEFAULT_DISPLAY) return emptyList()
        @Suppress("DEPRECATION")
        return windows.orEmpty()
    }

    suspend fun tap(displayId: Int, x: Float, y: Float, durationMs: Long = 60L): Boolean {
        if (!PhoneControlGateState.isMasterEnabled()) return false
        val path = Path().apply { moveTo(x, y) }
        return dispatchStrokes(displayId, listOf(GestureDescription.StrokeDescription(path, 0L, durationMs.coerceAtLeast(1L))))
    }

    suspend fun doubleTap(displayId: Int, x: Float, y: Float): Boolean {
        if (!PhoneControlGateState.isMasterEnabled()) return false
        val path = Path().apply { moveTo(x, y) }
        val s1 = GestureDescription.StrokeDescription(path, 0L, 45L)
        val s2 = GestureDescription.StrokeDescription(path, 110L, 45L)
        return dispatchStrokes(displayId, listOf(s1, s2))
    }

    suspend fun longPress(displayId: Int, x: Float, y: Float, durationMs: Long = 650L): Boolean {
        if (!PhoneControlGateState.isMasterEnabled()) return false
        val path = Path().apply { moveTo(x, y) }
        return dispatchStrokes(displayId, listOf(GestureDescription.StrokeDescription(path, 0L, durationMs)))
    }

    suspend fun swipe(displayId: Int, x1: Float, y1: Float, x2: Float, y2: Float, durationMs: Long = 320L): Boolean {
        if (!PhoneControlGateState.isMasterEnabled()) return false
        val path = Path().apply {
            moveTo(x1, y1)
            lineTo(x2, y2)
        }
        return dispatchStrokes(
            displayId,
            listOf(GestureDescription.StrokeDescription(path, 0L, durationMs.coerceIn(50L, 2000L))),
        )
    }

    fun setNodeText(node: AccessibilityNodeInfo, text: String, clearFirst: Boolean): Boolean {
        if (!PhoneControlGateState.isMasterEnabled()) return false
        val _ = node.performAction(AccessibilityNodeInfo.ACTION_FOCUS)
        if (clearFirst) {
            val clearArgs = Bundle().apply {
                putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, "")
            }
            val _ = node.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, clearArgs)
        }
        val args = Bundle().apply {
            putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, text)
        }
        return node.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, args)
    }

    private suspend fun dispatchStrokes(
        displayId: Int,
        strokes: List<GestureDescription.StrokeDescription>,
    ): Boolean {
        val overlay = PhoneControlGateState.activeOverlay
        val builder = GestureDescription.Builder()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            val _ = builder.setDisplayId(displayId)
        }
        strokes.forEach { stroke -> val _ = builder.addStroke(stroke) }
        val gesture = builder.build()

        suspend fun send(): Boolean = suspendCancellableCoroutine { cont ->
            val callback = object : GestureResultCallback() {
                override fun onCompleted(gestureDescription: GestureDescription?) {
                    if (cont.isActive) cont.resume(true)
                }

                override fun onCancelled(gestureDescription: GestureDescription?) {
                    if (cont.isActive) cont.resume(false)
                }
            }
            if (!dispatchGesture(gesture, callback, null) && cont.isActive) {
                cont.resume(false)
            }
        }

        return overlay?.passGesturesThrough { send() } ?: send()
    }

    /**
     * API 30+ accessibility screenshot. Automatically hides the floating overlay only for each
     * single capture attempt (never across the 1s throttle backoff), retries once after Android's
     * screenshot interval throttle, scales proportionally, and enforces a 2 MiB JPEG cap.
     */
    suspend fun captureScreenshotJpeg(
        displayId: Int = Display.DEFAULT_DISPLAY,
        maxEdge: Int = ScreenshotEncoder.DEFAULT_MAX_EDGE,
        quality: Int = ScreenshotEncoder.DEFAULT_QUALITY,
    ): ScreenshotCaptureResult {
        if (!PhoneControlGateState.isMasterEnabled()) {
            return ScreenshotCaptureResult(omittedReason = "control_disabled")
        }
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) {
            return ScreenshotCaptureResult(omittedReason = "unsupported_sdk")
        }
        val overlay = PhoneControlGateState.activeOverlay
        return captureScreenshotWithOverlayGuard(
            overlay = overlay,
            throttleRetryDelayMs = SCREENSHOT_THROTTLE_RETRY_DELAY_MS,
            takeOnce = {
                screenshotOnceInvoker?.invoke(this, displayId, maxEdge, quality)
                    ?: screenshotOnce(displayId, maxEdge, quality)
            },
        )
    }

    internal sealed interface ScreenshotAttempt {
        data class Done(val result: ScreenshotCaptureResult) : ScreenshotAttempt
        data object Throttled : ScreenshotAttempt
        data object Failed : ScreenshotAttempt
    }

    private suspend fun screenshotOnce(
        displayId: Int,
        maxEdge: Int,
        quality: Int,
    ): ScreenshotAttempt {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return ScreenshotAttempt.Failed
        return suspendCancellableCoroutine { cont ->
            takeScreenshot(displayId, mainExecutor, object : TakeScreenshotCallback {
                override fun onSuccess(result: ScreenshotResult) {
                    val encoded = runCatching {
                        result.hardwareBuffer.use { buffer ->
                            val hw = Bitmap.wrapHardwareBuffer(buffer, result.colorSpace)
                                ?: return@runCatching ScreenshotCaptureResult(omittedReason = "hardware_buffer_failed")
                            val sw = hw.copy(Bitmap.Config.ARGB_8888, false)
                            hw.recycle()
                            if (sw == null) {
                                return@runCatching ScreenshotCaptureResult(omittedReason = "bitmap_copy_failed")
                            }
                            try {
                                ScreenshotEncoder.encodeJpeg(sw, maxEdge, quality)
                            } finally {
                                sw.recycle()
                            }
                        }
                    }.getOrElse { ScreenshotCaptureResult(omittedReason = "capture_error") }
                    if (cont.isActive) {
                        cont.resume(ScreenshotAttempt.Done(encoded))
                    }
                }

                override fun onFailure(errorCode: Int) {
                    if (!cont.isActive) return
                    val attempt = if (errorCode == ERROR_TAKE_SCREENSHOT_INTERVAL_TIME_SHORT) {
                        ScreenshotAttempt.Throttled
                    } else {
                        ScreenshotAttempt.Failed
                    }
                    cont.resume(attempt)
                }
            })
        }
    }

    companion object {
        private val _instance = MutableStateFlow<PhoneControlAccessibilityService?>(null)
        val instance: StateFlow<PhoneControlAccessibilityService?> = _instance.asStateFlow()

        fun isEnabled(context: Context): Boolean =
            PrivacySafePauseStore.isAccessibilityServiceEnabled(
                context = context,
                component = ComponentName(context, PhoneControlAccessibilityService::class.java),
                liveBound = _instance.value != null,
            )

        internal var disableSelfInvoker: (AccessibilityService) -> Unit = { service ->
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N) {
                service.disableSelf()
            }
        }

        /** Calls official AccessibilityService.disableSelf() when API >= 24 and an instance is live. */
        fun requestDisableSelf(): Boolean {
            val current = _instance.value ?: return false
            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N) return false
            return runCatching {
                disableSelfInvoker(current)
                true
            }.getOrDefault(false)
        }

        internal const val SCREENSHOT_THROTTLE_RETRY_DELAY_MS = 1_050L

        internal var screenshotOnceInvoker: (suspend (PhoneControlAccessibilityService, Int, Int, Int) -> ScreenshotAttempt)? = null

        internal suspend fun captureScreenshotWithOverlayGuard(
            overlay: TaskStatusOverlay?,
            throttleRetryDelayMs: Long = SCREENSHOT_THROTTLE_RETRY_DELAY_MS,
            takeOnce: suspend () -> ScreenshotAttempt,
        ): ScreenshotCaptureResult {
            suspend fun captureOnce(): ScreenshotAttempt =
                if (overlay != null) overlay.hiddenWhile { takeOnce() } else takeOnce()

            val first = captureOnce()
            if (first != ScreenshotAttempt.Throttled) {
                return (first as? ScreenshotAttempt.Done)?.result
                    ?: ScreenshotCaptureResult(omittedReason = "capture_failed")
            }
            delay(throttleRetryDelayMs)
            return (captureOnce() as? ScreenshotAttempt.Done)?.result
                ?: ScreenshotCaptureResult(omittedReason = "capture_throttled")
        }

        internal fun setInstanceForTest(service: PhoneControlAccessibilityService?) {
            _instance.value = service
        }
    }
}

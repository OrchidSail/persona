package persona.platform.phonetools.control

import android.content.Context
import persona.platform.phonetools.R

/** What the task status overlay shows for the running `phone_control` task. */
data class OverlayTaskSummary(
    val taskId: String?,
    val status: String,
    val step: Int,
    val summary: String,
    val paused: Boolean = false,
    val takenOver: Boolean = false,
    val waitingOnPhone: Boolean = false,
    val active: Boolean = true,
) {
    companion object {
        /** No task: the overlay is gone. */
        val Idle = OverlayTaskSummary(taskId = null, status = "idle", step = 0, summary = "", active = false)
    }
}

/** A `waiting_on_phone` request: the task needs the person on the phone (for example a payment or a puzzle check). */
data class AttentionRequest(
    val taskId: String,
    val waitingFor: String,
    val reason: String,
    val app: String? = null,
)

/** The status lines the executor publishes, localized by [fromResources]; the defaults keep JVM tests readable. */
data class OverlayCopy(
    val readingScreen: String = "Reading the screen",
    val paused: String = "Paused on this phone",
    val resumed: String = "Resumed",
    val takenOver: String = "You have control. Tap Hand back when you're done.",
    val handedBack: String = "Control handed back",
    val stopped: String = "Stopped on this phone",
    val connectionLost: String = "Connection lost. Paused.",
    val attentionNeeded: String = "Needs you on this phone",
    val running: String = "Running",
    val waitingForAnswer: String = "Waiting for your reply",
    val done: String = "Done",
    val failed: String = "Failed",
) {
    fun labelFor(status: String): String = when (status) {
        "paused" -> paused
        "waiting_on_phone" -> attentionNeeded
        "waiting_for_answer" -> waitingForAnswer
        "done" -> done
        "failed" -> failed
        "cancelled" -> stopped
        else -> running
    }

    companion object {
        fun fromResources(context: Context): OverlayCopy = OverlayCopy(
            readingScreen = context.getString(R.string.phonetools_overlay_msg_reading),
            paused = context.getString(R.string.phonetools_overlay_msg_paused),
            resumed = context.getString(R.string.phonetools_overlay_msg_resumed),
            takenOver = context.getString(R.string.phonetools_overlay_msg_taken_over),
            handedBack = context.getString(R.string.phonetools_overlay_msg_handed_back),
            stopped = context.getString(R.string.phonetools_overlay_msg_stopped),
            connectionLost = context.getString(R.string.phonetools_overlay_msg_connection_lost),
            attentionNeeded = context.getString(R.string.phonetools_overlay_msg_attention),
            running = context.getString(R.string.phonetools_overlay_status_running),
            waitingForAnswer = context.getString(R.string.phonetools_overlay_status_waiting_for_answer),
            done = context.getString(R.string.phonetools_overlay_status_done),
            failed = context.getString(R.string.phonetools_overlay_status_failed),
        )
    }
}

/** The buttons the expanded overlay offers for a summary, in order. */
internal enum class OverlayButton { Pause, Resume, TakeOver, HandBack, Stop }

/** The tone of the status dot and the capsule border. */
internal enum class OverlayTone { Running, Paused, Attention, Done, Failed }

/** Pure presentation rules of the overlay, shared by the view and its tests. */
internal object OverlayPresentation {
    fun tone(summary: OverlayTaskSummary): OverlayTone = when {
        !summary.active && summary.status == "done" -> OverlayTone.Done
        !summary.active -> OverlayTone.Failed
        summary.waitingOnPhone || summary.takenOver -> OverlayTone.Attention
        summary.paused || summary.status == "paused" -> OverlayTone.Paused
        else -> OverlayTone.Running
    }

    fun buttons(summary: OverlayTaskSummary): List<OverlayButton> = when {
        !summary.active -> emptyList()
        summary.takenOver || summary.waitingOnPhone -> listOf(OverlayButton.HandBack, OverlayButton.Stop)
        summary.paused -> listOf(OverlayButton.Resume, OverlayButton.TakeOver, OverlayButton.Stop)
        else -> listOf(OverlayButton.Pause, OverlayButton.TakeOver, OverlayButton.Stop)
    }

    /** The overlay opens by itself when the person is needed, and stays as the person left it otherwise. */
    fun forcesExpanded(summary: OverlayTaskSummary): Boolean = summary.active && (summary.waitingOnPhone || summary.takenOver)

    fun statusLabel(context: Context, summary: OverlayTaskSummary): String = context.getString(
        when (tone(summary)) {
            OverlayTone.Done -> R.string.phonetools_overlay_status_done
            OverlayTone.Failed -> if (summary.status == "cancelled") R.string.phonetools_overlay_status_stopped else R.string.phonetools_overlay_status_failed
            OverlayTone.Attention -> if (summary.takenOver) R.string.phonetools_overlay_status_taken_over else R.string.phonetools_overlay_status_attention
            OverlayTone.Paused -> R.string.phonetools_overlay_status_paused
            OverlayTone.Running -> if (summary.status == "waiting_for_answer") R.string.phonetools_overlay_status_waiting_for_answer else R.string.phonetools_overlay_status_running
        },
    )

    fun title(context: Context, summary: OverlayTaskSummary): String {
        val label = statusLabel(context, summary)
        return if (summary.step > 0) context.getString(R.string.phonetools_overlay_title_step, label, summary.step) else label
    }
}

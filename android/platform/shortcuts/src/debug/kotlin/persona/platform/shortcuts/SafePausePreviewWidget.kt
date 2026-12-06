package persona.platform.shortcuts

import android.content.Context
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.glance.GlanceId
import androidx.glance.action.actionStartActivity
import androidx.glance.appwidget.GlanceAppWidget
import androidx.glance.appwidget.GlanceAppWidgetManager
import androidx.glance.appwidget.GlanceAppWidgetReceiver
import androidx.glance.appwidget.SizeMode
import androidx.glance.appwidget.provideContent
import persona.core.contracts.api.SafePauseStatus
import java.util.concurrent.ConcurrentHashMap

/**
 * Debug builds only: [SafePauseWidget]'s face in a fixed state, for captures of every state without pausing the
 * phone. [WidgetPreviewActivity] picks the state of each instance before binding it; a tap only reopens the preview.
 */
class SafePausePreviewWidget : GlanceAppWidget() {
    override val sizeMode: SizeMode = SizeMode.Exact

    override suspend fun provideGlance(context: Context, id: GlanceId) {
        val appWidgetId = GlanceAppWidgetManager(context).getAppWidgetId(id)
        val status = states[appWidgetId] ?: SafePauseStatus(phoneControlAccessibilityEnabled = true)
        provideContent {
            val revision by WidgetLook.revision.collectAsState()
            val look = remember(revision) { WidgetLook.current(context) }
            SafePauseWidgetContent(
                context = context,
                look = look,
                presentation = resolveSafePauseWidgetPresentation(status),
                clickAction = actionStartActivity<WidgetPreviewActivity>(),
            )
        }
    }

    internal companion object {
        /** The status each preview instance shows, by app widget id. */
        val states = ConcurrentHashMap<Int, SafePauseStatus>()

        val NORMAL = SafePauseStatus(paused = false, phoneControlAccessibilityEnabled = true)
        val PAUSED = SafePauseStatus(paused = true)
        val OFF = SafePauseStatus(paused = false)
    }
}

class SafePausePreviewWidgetReceiver : GlanceAppWidgetReceiver() {
    override val glanceAppWidget: GlanceAppWidget = SafePausePreviewWidget()
}

package persona.platform.shortcuts

import android.app.PendingIntent
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.graphics.drawable.Icon
import android.os.Build
import android.provider.Settings
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import androidx.annotation.StringRes
import persona.core.contracts.api.SafePauseStatus
import persona.core.contracts.api.SafePauseTapAction

internal enum class SafePauseTileAction {
    Pause,
    /** Persona restores every switch from the pause snapshot by itself. */
    Restore,
    /** Persona cannot write system settings: the user turns accessibility back on in the system settings. */
    RestoreInSettings,
}

internal data class SafePauseTilePresentation(
    val tileState: Int,
    @param:StringRes val subtitleRes: Int,
    val action: SafePauseTileAction,
)

/**
 * Pure state mapping for [SafePauseTileService], the same as the widget's and the settings page's:
 * - Paused -> STATE_ACTIVE ("Paused · Tap to restore") -> Restore (in the system settings without the permission or a recorded pause).
 * - Anything else, Persona's accessibility on or already off -> STATE_INACTIVE ("Tap to pause for banking") -> Pause.
 */
internal fun resolveSafePauseTilePresentation(status: SafePauseStatus): SafePauseTilePresentation =
    when (status.tapAction) {
        SafePauseTapAction.Restore -> SafePauseTilePresentation(
            tileState = Tile.STATE_ACTIVE,
            // A pause that left a switch on says so on the tile itself; the notification says which and what to do.
            subtitleRes = if (status.switchesLeftOn.isEmpty()) R.string.shortcuts_safe_pause_subtitle_paused
            else R.string.shortcuts_safe_pause_subtitle_paused_partial,
            action = if (status.restoreOpensSettings) SafePauseTileAction.RestoreInSettings else SafePauseTileAction.Restore,
        )
        SafePauseTapAction.Pause -> SafePauseTilePresentation(
            tileState = Tile.STATE_INACTIVE,
            subtitleRes = R.string.shortcuts_safe_pause_subtitle_tap_to_pause,
            action = SafePauseTileAction.Pause,
        )
    }

/**
 * Quick Settings tile for Banking Safe Pause.
 * - Tap when not paused: turns off every selected switch (see [persona.core.contracts.api.SafePauseController.pause]).
 * - Tap when paused: puts them back as they were; only without permission to write system settings does it open
 *   Android's accessibility settings for the user.
 */
class SafePauseTileService : TileService() {

    override fun onStartListening() {
        super.onStartListening()
        val status = SurfacesDependencies.of(this).safePause().refresh()
        render(resolveSafePauseTilePresentation(status))
    }

    override fun onClick() {
        super.onClick()
        val controller = SurfacesDependencies.of(this).safePause()
        val current = controller.refresh()
        when (resolveSafePauseTilePresentation(current).action) {
            SafePauseTileAction.Pause -> render(resolveSafePauseTilePresentation(controller.pause()))
            SafePauseTileAction.Restore -> render(resolveSafePauseTilePresentation(controller.restore()))
            SafePauseTileAction.RestoreInSettings -> {
                val clearedStatus = controller.clearPauseState()
                render(resolveSafePauseTilePresentation(clearedStatus))
                val intent = Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                if (Build.VERSION.SDK_INT >= 34) {
                    startActivityAndCollapse(
                        PendingIntent.getActivity(
                            applicationContext,
                            REQUEST_ACCESSIBILITY_SETTINGS,
                            intent,
                            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
                        ),
                    )
                } else {
                    @Suppress("DEPRECATION", "StartActivityAndCollapseDeprecated")
                    startActivityAndCollapse(intent)
                }
            }
        }
    }

    private fun render(presentation: SafePauseTilePresentation) {
        val tile = qsTile ?: return
        val subtitle = getString(presentation.subtitleRes)
        tile.label = getString(R.string.shortcuts_safe_pause_tile_label)
        tile.subtitle = subtitle
        tile.icon = Icon.createWithResource(this, R.drawable.ic_tile_safe_pause)
        tile.state = presentation.tileState
        tile.contentDescription = getString(R.string.shortcuts_safe_pause_description, subtitle)
        tile.updateTile()
    }

    companion object {
        private const val REQUEST_ACCESSIBILITY_SETTINGS = 0x7410

        /** Asks the system to redraw the Safe Pause tile when the shade shows it. */
        fun refresh(context: Context) {
            val _ = runCatching {
                requestListeningState(context, ComponentName(context, SafePauseTileService::class.java))
            }
        }
    }
}

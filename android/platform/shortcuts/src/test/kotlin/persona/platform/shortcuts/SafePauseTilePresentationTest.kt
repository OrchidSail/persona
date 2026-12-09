package persona.platform.shortcuts

import android.service.quicksettings.Tile
import org.junit.Assert.assertEquals
import org.junit.Test
import persona.core.contracts.api.SafePauseStatus

class SafePauseTilePresentationTest {

    @Test
    fun notPausedAlwaysShowsInactiveTapToPauseWhateverPersonasAccessibilityIs() {
        val cases = listOf(
            SafePauseStatus(paused = false, phoneControlAccessibilityEnabled = true, capsuleKeeperAccessibilityEnabled = false),
            SafePauseStatus(paused = false, phoneControlAccessibilityEnabled = false, capsuleKeeperAccessibilityEnabled = true),
            // Persona's accessibility already off (switched off by the system or an update): a tap still pauses.
            SafePauseStatus(paused = false, phoneControlAccessibilityEnabled = false, capsuleKeeperAccessibilityEnabled = false),
            SafePauseStatus(paused = false, canWriteSecureSettings = true),
        )
        for (status in cases) {
            val presentation = resolveSafePauseTilePresentation(status)
            assertEquals(Tile.STATE_INACTIVE, presentation.tileState)
            assertEquals(R.string.shortcuts_safe_pause_subtitle_tap_to_pause, presentation.subtitleRes)
            assertEquals(SafePauseTileAction.Pause, presentation.action)
        }
    }

    @Test
    fun pausedWithPermissionShowsActiveAndRestoresInPlace() {
        for (status in listOf(
            SafePauseStatus(paused = true, pausedAtMillis = 1_732_850_000_000L, canWriteSecureSettings = true, pauseRecorded = true),
            // Paused, then the user turned Persona's accessibility back on by hand: a tap still restores the rest.
            SafePauseStatus(paused = true, phoneControlAccessibilityEnabled = true, canWriteSecureSettings = true, pauseRecorded = true),
        )) {
            val presentation = resolveSafePauseTilePresentation(status)
            assertEquals(Tile.STATE_ACTIVE, presentation.tileState)
            assertEquals(R.string.shortcuts_safe_pause_subtitle_paused, presentation.subtitleRes)
            assertEquals(SafePauseTileAction.Restore, presentation.action)
        }
    }

    @Test
    fun pausedWithoutPermissionRestoresInTheSystemSettings() {
        val presentation = resolveSafePauseTilePresentation(SafePauseStatus(paused = true, canWriteSecureSettings = false))
        assertEquals(Tile.STATE_ACTIVE, presentation.tileState)
        assertEquals(R.string.shortcuts_safe_pause_subtitle_paused, presentation.subtitleRes)
        assertEquals(SafePauseTileAction.RestoreInSettings, presentation.action)
    }

    @Test
    fun aPauseThatLeftASwitchOnSaysSoOnTheTileAndTheWidget() {
        val status = SafePauseStatus(
            paused = true,
            canWriteSecureSettings = false,
            switchesLeftOn = setOf(persona.core.contracts.api.SafePauseSwitch.UsbDebugging),
        )
        assertEquals(R.string.shortcuts_safe_pause_subtitle_paused_partial, resolveSafePauseTilePresentation(status).subtitleRes)
        assertEquals(R.string.shortcuts_safe_pause_subtitle_paused_partial, resolveSafePauseWidgetPresentation(status).subtitleRes)
    }

    @Test
    fun aPauseFromBeforeThePermissionRestoresInTheSystemSettingsEvenWithItNow() {
        // An older version's pause recorded nothing: only the system settings can turn accessibility back on.
        val status = SafePauseStatus(paused = true, canWriteSecureSettings = true, pauseRecorded = false)
        assertEquals(SafePauseTileAction.RestoreInSettings, resolveSafePauseTilePresentation(status).action)
    }
}

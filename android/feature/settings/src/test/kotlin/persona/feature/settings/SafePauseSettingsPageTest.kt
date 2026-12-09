package persona.feature.settings

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.performScrollToNode
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import persona.core.contracts.api.SafePauseController
import persona.core.contracts.api.SafePauseGrantState
import persona.core.contracts.api.SafePauseStatus
import persona.core.contracts.api.SafePauseSwitch
import persona.core.contracts.api.TcpAdbRestoreOutcome
import persona.core.contracts.api.WirelessAdbPauseOutcome
import persona.core.designsystem.PersonaTheme

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class SafePauseSettingsPageTest {
    @get:Rule
    val rule = createComposeRule()

    private class FakeSafePauseController(initial: SafePauseStatus) : SafePauseController {
        private val state = MutableStateFlow(initial)
        override val status: StateFlow<SafePauseStatus> = state
        var pauseCalls = 0
        var restoreCalls = 0
        var refreshCalls = 0
        var devOptionsCalls = 0
        var grantCalls = 0

        override fun refresh(): SafePauseStatus {
            refreshCalls += 1
            return state.value
        }

        override fun pause(): SafePauseStatus {
            pauseCalls += 1
            val next = state.value.copy(
                paused = true,
                pausedAtMillis = 1234L,
                phoneControlAccessibilityEnabled = false,
                capsuleKeeperAccessibilityEnabled = false,
                switchesPaused = if (state.value.canWriteSecureSettings) state.value.pauseSwitches else emptySet(),
                pauseRecorded = state.value.canWriteSecureSettings,
                wirelessAdbOutcome = if (state.value.disableWirelessAdbOnPause) {
                    WirelessAdbPauseOutcome.DisabledViaLoopbackAdb
                } else {
                    WirelessAdbPauseOutcome.NotAttempted
                },
            )
            state.value = next
            return next
        }

        override fun clearPauseState(): SafePauseStatus {
            val next = state.value.copy(
                paused = false,
                pausedAtMillis = 0L,
                switchesPaused = emptySet(),
                pauseRecorded = false,
                wirelessAdbOutcome = WirelessAdbPauseOutcome.NotAttempted,
            )
            state.value = next
            return next
        }

        override fun restore(): SafePauseStatus {
            restoreCalls += 1
            return clearPauseState().copy(tcpAdbRestore = TcpAdbRestoreOutcome.ManualRequired, tcpAdbPort = 5555)
                .also { state.value = it }
        }

        override fun setPauseSwitch(switch: SafePauseSwitch, enabled: Boolean): SafePauseStatus {
            val switches = state.value.pauseSwitches
            val next = state.value.copy(pauseSwitches = if (enabled) switches + switch else switches - switch)
            state.value = next
            return next
        }

        override fun grantWriteSecureSettings() {
            grantCalls += 1
            state.value = state.value.copy(grantState = SafePauseGrantState.AwaitingApproval)
        }

        override fun openDeveloperOptions() {
            devOptionsCalls += 1
        }
    }

    private fun scrollTo(tag: String) {
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag(tag))
    }

    @Test
    fun withoutPermissionThePageOffersTheGrantAndFallsBackToTheSystemSettings() {
        val fake = FakeSafePauseController(
            SafePauseStatus(
                paused = false,
                phoneControlAccessibilityEnabled = true,
                switchesOn = setOf(SafePauseSwitch.UsbDebugging),
            ),
        )
        rule.setContent {
            PersonaTheme {
                SafePauseSettingsPage(controller = fake, onBack = {})
            }
        }

        scrollTo("safe-pause-grant-button")
        rule.onNodeWithTag("safe-pause-grant-button").assertIsDisplayed().performClick()
        assertEquals(1, fake.grantCalls)
        scrollTo("safe-pause-grant-note")
        rule.onNodeWithTag("safe-pause-grant-note").assertIsDisplayed()

        scrollTo("safe-pause-button")
        rule.onNodeWithTag("safe-pause-button").assertIsDisplayed().performClick()
        assertEquals(1, fake.pauseCalls)

        scrollTo("safe-pause-adb-hint")
        rule.onNodeWithTag("safe-pause-adb-hint").assertIsDisplayed()

        scrollTo("safe-pause-dev-options-button")
        rule.onNodeWithTag("safe-pause-dev-options-button").assertIsDisplayed().performClick()
        assertEquals(1, fake.devOptionsCalls)

        scrollTo("safe-pause-restore-button")
        rule.onNodeWithTag("safe-pause-restore-button").assertIsDisplayed().performClick()
        assertEquals(1, fake.restoreCalls)
    }

    @Test
    fun withPermissionATapPausesEvenWhenPersonasAccessibilityIsOffAndRestoresInPlace() {
        val fake = FakeSafePauseController(
            SafePauseStatus(
                paused = false,
                phoneControlAccessibilityEnabled = false,
                capsuleKeeperAccessibilityEnabled = false,
                canWriteSecureSettings = true,
                switchesOn = SafePauseSwitch.entries.toSet(),
            ),
        )
        rule.setContent {
            PersonaTheme {
                SafePauseSettingsPage(controller = fake, onBack = {})
            }
        }

        rule.onNodeWithTag("safe-pause-grant-button").assertDoesNotExist()
        scrollTo("safe-pause-switch-UsbDebugging")
        rule.onNodeWithTag("safe-pause-switch-UsbDebugging").performClick()
        assertFalse(SafePauseSwitch.UsbDebugging in fake.status.value.pauseSwitches)

        scrollTo("safe-pause-button")
        rule.onNodeWithTag("safe-pause-button").assertIsDisplayed().performClick()
        assertEquals(1, fake.pauseCalls)
        assertTrue(fake.status.value.paused)

        scrollTo("safe-pause-paused-notice")
        rule.onNodeWithTag("safe-pause-paused-notice").assertIsDisplayed()
        rule.onNodeWithTag("safe-pause-dev-options-button").assertDoesNotExist()

        scrollTo("safe-pause-restore-button")
        rule.onNodeWithTag("safe-pause-restore-button").assertIsDisplayed().performClick()
        assertEquals(1, fake.restoreCalls)
        scrollTo("safe-pause-tcp-adb-notice")
        rule.onNodeWithTag("safe-pause-tcp-adb-notice").assertIsDisplayed()
    }
}

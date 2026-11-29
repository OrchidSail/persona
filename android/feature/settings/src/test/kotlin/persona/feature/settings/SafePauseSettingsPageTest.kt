package persona.feature.settings

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import persona.core.contracts.api.SafePauseController
import persona.core.contracts.api.SafePauseStatus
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

        override fun refresh(): SafePauseStatus {
            refreshCalls += 1
            return state.value
        }

        override fun pause(): SafePauseStatus {
            pauseCalls += 1
            val next = SafePauseStatus(
                paused = true,
                pausedAtMillis = 1234L,
                phoneControlAccessibilityEnabled = false,
                capsuleKeeperAccessibilityEnabled = false,
            )
            state.value = next
            return next
        }

        override fun clearPauseState(): SafePauseStatus {
            val next = state.value.copy(paused = false, pausedAtMillis = 0L)
            state.value = next
            return next
        }

        override fun resumeAndOpenAccessibilitySettings(): SafePauseStatus {
            restoreCalls += 1
            return clearPauseState()
        }
    }

    @Test
    fun pauseAndRestoreButtonsDriveControllerState() {
        val fake = FakeSafePauseController(
            SafePauseStatus(
                paused = false,
                phoneControlAccessibilityEnabled = true,
                capsuleKeeperAccessibilityEnabled = false,
            ),
        )
        rule.setContent {
            PersonaTheme {
                SafePauseSettingsPage(controller = fake, onBack = {})
            }
        }

        rule.onNodeWithTag("safe-pause-button").assertIsDisplayed().performClick()
        assertEquals(1, fake.pauseCalls)

        rule.onNodeWithTag("safe-pause-restore-button").assertIsDisplayed().performClick()
        assertEquals(1, fake.restoreCalls)
    }
}

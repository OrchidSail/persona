package persona.feature.assistant.settings

import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.OrchestrationPolicy
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.io.File

/**
 * The two-choice orchestration card (Default / Autonomous) with the three prompt slimming switches under it, light and dark,
 * in English, Simplified Chinese and Japanese: Default with switches that toggle, Autonomous with all three on and read-only
 * ("Enabled with Autonomous"), Default with the one-time notice after the hub retired `model_led`, and the Autonomous
 * confirmation.
 * Images go to the `persona.shots` system property, else the module's `build/two-tier-shots`; nothing is committed.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class OrchestrationPolicyShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    @Config(sdk = [35], qualifiers = "en-w400dp-h1200dp-xhdpi")
    @Test fun englishCardsSwitchesAndConfirmation() = shots("en")

    @Config(sdk = [35], qualifiers = "zh-w400dp-h1200dp-xhdpi")
    @Test fun simplifiedChineseCardsSwitchesAndConfirmation() = shots("zh-hans")

    @Config(sdk = [35], qualifiers = "ja-w400dp-h1200dp-xhdpi")
    @Test fun japaneseCardsSwitchesAndConfirmation() = shots("ja")

    private fun shots(locale: String) {
        var dark by mutableStateOf(false)
        var policy by mutableStateOf<OrchestrationPolicy>(OrchestrationPolicy.Guided)
        var confirming by mutableStateOf(false)
        var notice by mutableStateOf<String?>(null)
        // Stored values as a Default hub reports them; Autonomous shows all three on whatever is stored.
        val stored = mapOf(PromptSlimSwitch.RuntimeSlim to false, PromptSlimSwitch.ContextDedup to true, PromptSlimSwitch.WorkerSlim to false)
        rule.setContent {
            val configuration = Configuration(LocalConfiguration.current).apply {
                uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                    if (dark) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
            }
            CompositionLocalProvider(LocalConfiguration provides configuration) {
                PersonaTheme(darkTheme = dark, reduceMotion = true) {
                    Column(
                        Modifier.testTag("two-tier-shot").width(400.dp).background(PersonaTheme.palette.background)
                            .padding(Tokens.Space.m),
                    ) {
                        AssistantOrchestrationPolicyCard(policy, enabled = true, onPick = {}, notice = notice)
                        Spacer(Modifier.height(Tokens.Space.s))
                        val switches = PromptSlimSwitch.entries
                        switches.forEachIndexed { index, switch ->
                            JGroupItem(GroupPosition.of(index, switches.size)) {
                                AssistantPromptSlimRow(switch, stored.getValue(switch), policy == OrchestrationPolicy.Autonomous,
                                    enabled = true, onToggle = {})
                            }
                        }
                    }
                    if (confirming) AssistantAutonomousConfirmDialog(busy = false, onConfirm = {}, onDismiss = {})
                }
            }
        }
        for (d in listOf(false, true)) {
            val appearance = if (d) "dark" else "light"
            dark = d
            for ((name, p, n) in listOf(Triple("default", OrchestrationPolicy.Guided, null),
                Triple("autonomous", OrchestrationPolicy.Autonomous, null),
                Triple("migrated", OrchestrationPolicy.Guided, ModelLedRetiredNotice))) {
                policy = p
                notice = n
                confirming = false
                Snapshot.sendApplyNotifications()
                rule.waitForIdle()
                save(rule.onNodeWithTag("two-tier-shot").captureToImage().asAndroidBitmap(),
                    "android-two-tier-$name-$locale-$appearance")
            }
            policy = OrchestrationPolicy.Guided
            notice = null
            confirming = true
            Snapshot.sendApplyNotifications()
            rule.waitForIdle()
            save(rule.onNode(isDialog()).captureToImage().asAndroidBitmap(),
                "android-two-tier-confirm-$locale-$appearance")
        }
    }

    private fun save(bitmap: Bitmap, name: String) {
        val background = bitmap.getPixel(1, 1)
        var other = 0
        for (y in 0 until bitmap.height step 7) for (x in 0 until bitmap.width step 7) if (bitmap.getPixel(x, y) != background) other++
        assertTrue("$name drew nothing", other > 100)
        val out = File(System.getProperty("persona.shots") ?: "build/two-tier-shots").also { it.mkdirs() }
        File(out, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }
}

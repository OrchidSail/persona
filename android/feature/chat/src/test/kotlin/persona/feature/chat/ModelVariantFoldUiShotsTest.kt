package persona.feature.chat

import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsNotSelected
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.ModelPick
import persona.core.contracts.Session
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AssistantLaunchers
import persona.core.contracts.api.LauncherDefault
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.OrchestratorSpec
import persona.core.designsystem.AppStyle
import persona.core.designsystem.JModelPanel
import persona.core.designsystem.JModelPill
import persona.core.designsystem.ModelPillWidth
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.models.ModelList
import persona.core.domain.models.PanelConfig
import persona.core.domain.models.PanelPrefs
import persona.core.domain.models.PersonaModelPanel
import java.io.File

/**
 * 360dp light/dark Compose UI and screenshot verification for folded thinking-effort model variants:
 * - Model list collapses 4 agy variants into a single `Gemini 4 Neon` row (preserving Orchestrator and non-variant rows).
 * - Setup page header shows clean `Gemini 4 Neon` (no `(XHigh)` suffix) and selects `很高` (not stale `中`).
 * - Picking another thinking effort emits the canonical sibling variant model ID with no conflicting effort.
 * - Composer model pill deduplicates model name and effort label.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w360dp-h760dp-xhdpi")
class ModelVariantFoldUiShotsTest {
    @get:Rule val rule = createComposeRule()

    private val neonEfforts = listOf("low", "medium", "high", "xhigh")

    private val agyCatalog = LauncherModels(
        agent = "agy",
        models = listOf(
            AgentModel("gemini-4-neon-low", "Gemini 4 Neon (Low)", efforts = neonEfforts, defaultEffort = "low"),
            AgentModel("gemini-4-neon-medium", "Gemini 4 Neon (Medium)", efforts = neonEfforts, defaultEffort = "medium"),
            AgentModel("gemini-4-neon-high", "Gemini 4 Neon (High)", efforts = neonEfforts, defaultEffort = "high"),
            AgentModel("gemini-4-neon-xhigh", "Gemini 4 Neon (XHigh)", efforts = neonEfforts, defaultEffort = "xhigh"),
            AgentModel(
                "gemini-pro-orchestrator-neon",
                "Orchestrator (Neon)",
                orchestrator = OrchestratorSpec("gemini-4-neon-high", "gemini-4-hydrogen-high"),
            ),
            AgentModel("gemini-4-solo-high", "Gemini 4 Solo (High)", defaultEffort = "high"),
        ),
    )

    private val claudeCatalog = LauncherModels(
        agent = "claude",
        models = listOf(
            AgentModel("opus", "Opus 5.5", efforts = listOf("low", "medium", "high", "xhigh", "max"), defaultEffort = "high"),
        ),
    )

    private val info = AssistantLaunchers(
        launchers = listOf(
            AgentLauncher("agy", agentType = "agy", displayName = "Antigravity CLI", assistant = true),
            AgentLauncher("claude", agentType = "claude", displayName = "Claude Code", assistant = true),
        ),
        default = LauncherDefault("agy", "gemini-4-neon-medium"),
    )

    private val session = Session(
        machineId = "box",
        sessionId = "main",
        assistant = true,
        agent = "agy",
        launcher = "agy",
        model = "gemini-4-neon-xhigh",
        requestedModel = "gemini-4-neon-xhigh",
        effort = "medium",
        modelPick = ModelPick("agy", "gemini-4-neon-xhigh"),
    )

    private fun saveShot(name: String, bitmap: Bitmap) {
        val dir = File(
            System.getProperty("persona.shots")
                ?: System.getenv("PERSONA_SHOTS")
                ?: "build/model-variant-fold-shots",
        ).also { it.mkdirs() }
        File(dir, "$name.png").outputStream().use {
            assertTrue("Failed writing $name.png", bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
    }

    private fun assertHasInk(label: String, bitmap: Bitmap) {
        val bg = bitmap.getPixel(1, 1)
        var diff = 0
        for (y in 0 until bitmap.height step 6) {
            for (x in 0 until bitmap.width step 6) {
                if (bitmap.getPixel(x, y) != bg) diff++
            }
        }
        assertTrue("$label rendered blank", diff > 80)
    }

    @Test fun modelPanelFoldsVariantsAndSetupSheetSelectsXHighInLightAndDark360dp() {
        var dark by mutableStateOf(false)
        var picked by mutableStateOf<PanelConfig?>(null)
        var prefs by mutableStateOf(PanelPrefs())
        var activeModel by mutableStateOf("gemini-4-neon-xhigh")

        rule.setContent {
            val res = LocalResources.current
            val configuration = Configuration(LocalConfiguration.current).apply {
                uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                    if (dark) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
            }
            val currentSession = session.copy(
                model = activeModel,
                requestedModel = activeModel,
                modelPick = ModelPick("agy", activeModel),
            )
            val chat = PersonaModelPanel.Chat(currentSession, isMain = true, kept = true)
            val setup = PersonaModelPanel.setup(chat, info)
            val panel = PersonaModelPanel.panel(
                setup = setup,
                info = info,
                listFor = { id ->
                    ModelList(read = true, list = if (id == "agy") agyCatalog else claudeCatalog)
                },
                typed = false,
                engine = "agy",
            )
            CompositionLocalProvider(LocalConfiguration provides configuration) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    JModelPanel(
                        providers = panel.providers,
                        state = panel.state,
                        prefs = prefs,
                        onPrefs = { prefs = it },
                        words = panelWords(res),
                        onPick = { config ->
                            picked = config
                            activeModel = config.model
                        },
                        onDismiss = {},
                    )
                }
            }
        }

        // Light mode: folded list verification + screenshot.
        rule.waitForIdle()
        assertEquals(1, rule.onAllNodesWithText("Gemini 4 Neon").fetchSemanticsNodes().size)
        rule.onNodeWithText("Gemini 4 Neon (Low)").assertDoesNotExist()
        rule.onNodeWithText("Gemini 4 Neon (Medium)").assertDoesNotExist()
        rule.onNodeWithText("Gemini 4 Neon (High)").assertDoesNotExist()
        rule.onNodeWithText("Gemini 4 Neon (XHigh)").assertDoesNotExist()
        rule.onNodeWithText("Orchestrator (Neon)").assertExists()
        rule.onNodeWithText("Gemini 4 Solo (High)").assertExists()

        val listLight = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
        assertHasInk("list-light", listLight)
        saveShot("list-light", listLight)

        // Dark mode: folded list screenshot.
        dark = true
        rule.waitForIdle()
        val listDark = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
        assertHasInk("list-dark", listDark)
        saveShot("list-dark", listDark)

        // Open Customize on Gemini 4 Neon (currently running xhigh with stale session effort=medium).
        dark = false
        rule.waitForIdle()
        rule.onAllNodesWithText("Gemini 4 Neon")[0].assertExists()
        rule.onAllNodesWithContentDescription("自定义")[0].performClick()
        rule.waitForIdle()

        // Header has clean base model name (no "(XHigh)" suffix), and XHigh ("很高") is selected instead of "中".
        rule.onNodeWithText("Gemini 4 Neon 的配置").assertExists()
        rule.onNodeWithText("Gemini 4 Neon (XHigh) 的配置").assertDoesNotExist()
        rule.onNodeWithText("思考强度 · 很高").assertExists()
        rule.onNodeWithText("很高").assertIsSelected()
        rule.onNodeWithText("中").assertIsNotSelected()

        val setupLight = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
        assertHasInk("setup-light", setupLight)
        saveShot("setup-light", setupLight)

        dark = true
        rule.waitForIdle()
        val setupDark = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
        assertHasInk("setup-dark", setupDark)
        saveShot("setup-dark", setupDark)

        // Switching to "低" emits canonical sibling model ID with null effort and updates selection cleanly.
        rule.onNodeWithText("低").performClick()
        rule.waitForIdle()
        assertEquals(PanelConfig("agy", "gemini-4-neon-low"), picked)
        assertNull(picked?.effort)
        rule.onNodeWithText("思考强度 · 低").assertExists()
        rule.onNodeWithText("低").assertIsSelected()
        rule.onNodeWithText("很高").assertIsNotSelected()
    }

    @Test fun modelPillDeduplicatesVariantQualifierAndEffortInLightAndDark360dp() {
        var dark by mutableStateOf(false)
        var capturedSpoken = ""

        rule.setContent {
            val res = LocalResources.current
            val configuration = Configuration(LocalConfiguration.current).apply {
                uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                    if (dark) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
            }
            val chat = PersonaModelPanel.Chat(session, isMain = true, kept = true)
            val setup = PersonaModelPanel.setup(chat, info)
            val view = PersonaModelPanel.pill(chat, setup, info, ModelList(read = true, list = agyCatalog))
            val (content, spoken) = pillContent(view, null, false, res, runtime = true)
            capturedSpoken = spoken
            CompositionLocalProvider(LocalConfiguration provides configuration) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    Box(
                        Modifier
                            .fillMaxWidth()
                            .background(PersonaTheme.palette.background)
                            .padding(Tokens.Space.l)
                            .testTag("pill-card"),
                    ) {
                        JModelPill(
                            content = content,
                            spoken = spoken,
                            onClick = {},
                            width = ModelPillWidth.Wide,
                        )
                    }
                }
            }
        }

        rule.waitForIdle()
        assertTrue("Expected Gemini 4 Neon in spoken text: $capturedSpoken", "Gemini 4 Neon" in capturedSpoken)
        assertTrue("Expected 很高 in spoken text: $capturedSpoken", "很高" in capturedSpoken)
        assertFalse("Must not duplicate (XHigh) in spoken text: $capturedSpoken", "(XHigh)" in capturedSpoken)
        assertFalse("Must not show stale 中 in spoken text: $capturedSpoken", "· 中" in capturedSpoken)

        val pillLight = rule.onNodeWithTag("pill-card").captureToImage().asAndroidBitmap()
        assertHasInk("pill-light", pillLight)
        saveShot("pill-light", pillLight)

        dark = true
        rule.waitForIdle()
        val pillDark = rule.onNodeWithTag("pill-card").captureToImage().asAndroidBitmap()
        assertHasInk("pill-dark", pillDark)
        saveShot("pill-dark", pillDark)
    }
}

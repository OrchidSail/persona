package persona.feature.agents

import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.DetectedEngine
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.api.AgentWorkspace
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PanesResponse
import persona.core.designsystem.JAction
import persona.core.designsystem.PersonaTheme
import persona.core.domain.engines.HostAbilities
import persona.core.domain.engines.HostAbilitiesSnapshot
import persona.core.domain.sort.AgentSession
import persona.feature.chat.LocalHostAbilities

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-rUS-w400dp-h800dp-xhdpi")
class HostAbilitiesGatingTest {
    @get:Rule val rule = createComposeRule()
    private val context = ApplicationProvider.getApplicationContext<android.content.Context>()

    @Test fun agentMenuAndSwipeGateCloseActionByHostAbilities() {
        val closeLabel = context.getString(R.string.agents_action_close_agent)
        val herdr = Session("m1", "s1", status = "idle", paneId = "w1:p1", spaceKind = "herdr")
        val orca = Session("m1", "s2", status = "idle", paneId = "orca:p1", spaceKind = "orca")
        val herdrCore = Session("m1", "s3", status = "idle", paneId = "herdr-core:t1", spaceKind = "herdr-core")
        val tern = Session("m1", "s4", status = "idle", paneId = "tern:1", spaceKind = "tern")
        val paseo = Session(
            "m1", "p1", status = "idle", sourceKind = "runtime", spaceKind = "paseo",
            capabilities = SessionCapabilities(read = true, send = true, close = true),
        )

        var currentSession by mutableStateOf(herdr)
        var currentAbilities by mutableStateOf(HostAbilitiesSnapshot.EMPTY)
        var items: List<JAction> = emptyList()

        rule.setContent {
            PersonaTheme {
                CompositionLocalProvider(LocalHostAbilities provides currentAbilities) {
                    items = AgentSessionMenuItems(
                        row = AgentSession(currentSession),
                        pinned = false,
                        muted = false,
                        busy = false,
                        onOpen = {},
                        onPin = {},
                        onMute = {},
                        onRead = {},
                        onRename = {},
                        onStopLoop = {},
                        onHandoff = {},
                        onClose = {},
                    )
                }
            }
        }

        fun labelsFor(session: Session, abilities: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): List<String> {
            rule.runOnIdle {
                currentSession = session
                currentAbilities = abilities
            }
            rule.waitForIdle()
            return items.map { it.label }
        }

        assertTrue(closeLabel in labelsFor(herdr))
        assertTrue(closeLabel in labelsFor(orca))
        assertFalse(closeLabel in labelsFor(herdrCore))
        assertFalse(closeLabel in labelsFor(tern))

        assertNotNull(closeSwipe(AgentSession(orca), busy = false) {})
        assertNull(closeSwipe(AgentSession(herdrCore), busy = false) {})
        assertNull(closeSwipe(AgentSession(tern), busy = false) {})

        val reported = HostAbilitiesSnapshot.EMPTY.remember(
            "m1",
            PanesResponse(
                listOf(
                    PaneHost("herdr", abilities = PaneAbilities(closePane = false)),
                    PaneHost("herdr-core", abilities = PaneAbilities(closePane = true)),
                ),
            ),
        )
        assertFalse(closeLabel in labelsFor(herdr, reported))
        assertTrue(closeLabel in labelsFor(herdrCore, reported))
        assertNull(closeSwipe(AgentSession(herdr), busy = false, hostAbilities = reported) {})
        assertNotNull(closeSwipe(AgentSession(herdrCore), busy = false, hostAbilities = reported) {})

        // Explicit runtime capabilities.close still wins over host fallback.
        assertTrue(closeLabel in labelsFor(paseo, reported))
    }

    @Test fun spaceMenuGatesRenameSpaceByHostAbilities() {
        val renameSpaceLabel = context.getString(R.string.agents_dialog_rename_space)
        val herdr = Session("m1", "s1", paneId = "w1:p1", workspaceId = "w1", spaceId = "w1", spaceName = "app", spaceKind = "herdr")
        val orcaChat = Session("m1", "s2", sourceKind = "runtime", sourceInstanceId = "orca", spaceId = "repo::/app", spaceName = "app", spaceKind = "orca")
        val herdrCore = Session("m1", "s3", paneId = "herdr-core:t1", workspaceId = "hc1", spaceId = "hc1", spaceName = "app", spaceKind = "herdr-core")
        val botmux = Session("m1", "s4", paneId = "botmux:1", workspaceId = "b1", spaceId = "b1", spaceName = "chat", spaceKind = "botmux")

        var currentSession by mutableStateOf(herdr)
        var currentAbilities by mutableStateOf(HostAbilitiesSnapshot.EMPTY)
        var items: List<JAction> = emptyList()

        rule.setContent {
            PersonaTheme {
                CompositionLocalProvider(LocalHostAbilities provides currentAbilities) {
                    items = agentSpaceActions(
                        session = currentSession,
                        pinned = false,
                        muted = false,
                        busy = false,
                        onPin = {},
                        onMute = {},
                        onRename = {},
                    )
                }
            }
        }

        fun labelsFor(session: Session, abilities: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): List<String> {
            rule.runOnIdle {
                currentSession = session
                currentAbilities = abilities
            }
            rule.waitForIdle()
            return items.map { it.label }
        }

        assertTrue(renameSpaceLabel in labelsFor(herdr))
        assertTrue(renameSpaceLabel in labelsFor(orcaChat))
        assertFalse(renameSpaceLabel in labelsFor(herdrCore))
        assertFalse(renameSpaceLabel in labelsFor(botmux))

        val reported = HostAbilitiesSnapshot.EMPTY.remember(
            "m1",
            PanesResponse(
                listOf(
                    PaneHost("orca", abilities = PaneAbilities(rename = false, git = true)),
                    PaneHost("herdr-core", abilities = PaneAbilities(rename = true)),
                ),
            ),
        )
        assertFalse(renameSpaceLabel in labelsFor(orcaChat, reported))
        assertTrue(renameSpaceLabel in labelsFor(herdrCore, reported))
    }

    @Test fun renameNoteAndOrcaWorktreeGateRespectReportedAbilities() {
        val herdrCore = Session("m1", "s1", paneId = "herdr-core:t1", spaceKind = "herdr-core")
        assertNull(renameNote(herdrCore, space = false))
        assertEquals(R.string.agents_dialog_rename_text, renameNote(herdrCore, space = false, canRenameTab = true))

        val machine = Machine("m1", "Mac", online = true, engineHosts = listOf("orca"), engines = listOf(DetectedEngine("orca", "Orca", true)))
        val row = AgentWorkspace(machineId = "m1", source = "orca", sourceId = "w1", title = "feat", cwd = "/work/feat", isMain = false)
        val target = WorktreeTarget.of(row)
        val defaultGate = WorktreeGates.resolve(target, listOf(row), listOf(machine), WorktreeAccess.Full)
        assertTrue(defaultGate.canRename)

        val noRenameGate = WorktreeGates.resolve(
            target,
            listOf(row),
            listOf(machine),
            WorktreeAccess.Full,
            HostAbilities(rename = false, closePane = true, git = true),
        )
        assertFalse(noRenameGate.canRename)
        assertTrue(noRenameGate.canCreate && noRenameGate.canDelete)
    }
}

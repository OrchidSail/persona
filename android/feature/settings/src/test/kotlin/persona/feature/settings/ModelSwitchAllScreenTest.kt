package persona.feature.settings

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.DirectionModelPinPutRequest
import persona.core.contracts.api.DirectionModelPinPutResponse
import persona.core.contracts.api.DirectionModelPinView
import persona.core.contracts.api.DirectionPinHandoffState
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.ModelBinding
import persona.core.contracts.api.ModelBindingSummary
import persona.core.contracts.api.ModelBulkPurposeChange
import persona.core.contracts.api.ModelBulkSkippedItem
import persona.core.contracts.api.ModelBulkTierChange
import persona.core.contracts.api.ModelCatalog
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationDraft
import persona.core.contracts.api.ModelConversationPickOverride
import persona.core.contracts.api.ModelOverridesSummary
import persona.core.contracts.api.ModelProfilesView
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.ModelPurposeDetail
import persona.core.contracts.api.ModelPurposeNotFound
import persona.core.contracts.api.ModelPurposeSave
import persona.core.contracts.api.ModelResetOverridesRequest
import persona.core.contracts.api.ModelResetOverridesResponse
import persona.core.contracts.api.ModelSwitchAllRequest
import persona.core.contracts.api.ModelSwitchAllResponse
import persona.core.contracts.api.ModelSwitchAutoHandoffItem
import persona.core.contracts.api.ModelSwitchBatchItem
import persona.core.contracts.api.ModelSwitchBatchItemState
import persona.core.contracts.api.ModelSwitchBatchState
import persona.core.contracts.api.ModelSwitchBatchStatus
import persona.core.contracts.api.ModelSwitchCapability
import persona.core.contracts.api.ModelSwitchGroupKind
import persona.core.contracts.api.ModelSwitchHealth
import persona.core.contracts.api.ModelSwitchMode
import persona.core.contracts.api.ModelSwitchQuotaWindow
import persona.core.contracts.api.ModelSwitchSource
import persona.core.contracts.api.ModelSwitchSourceGroup
import persona.core.contracts.api.ModelSwitchSourcesResponse
import persona.core.contracts.api.PinnedDirectionSkipped
import persona.core.contracts.api.ProviderModels
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h2400dp-xhdpi")
class ModelSwitchAllScreenTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()
    @Before fun start() = AssistantManagerChoice.choose("example-hub", "assistant", "assistant")
    @After fun reset() = AssistantManagerChoice.reset()

    private val roster = ManagerRoster(
        listOf(HubManager("assistant", "Personal", online = true, isDefault = true)),
        "assistant",
    )

    private val catalog = ModelCatalog(
        purposes = listOf(
            ModelPurpose("assistant", "Main chat", "Everyday uses", effective = ModelBinding(provider = "launcher.codex", model = "gpt-5.4")),
            ModelPurpose("inbox.triage", "Information screening", "Everyday uses", kind = "api", effective = ModelBinding(provider = "api.fast", model = "gpt-5-mini")),
        ),
        providers = listOf(
            ModelProvider(id = "launcher.claude", name = "Claude Code", kind = "launcher", hidden = false),
            ModelProvider(id = "launcher.codex", name = "Codex", kind = "launcher", hidden = false),
            ModelProvider(id = "api.fast", name = "Fast Responses", kind = "api", api = "responses", hidden = false, model = "gpt-5-mini"),
        ),
    )

    private fun sampleSources(pins: List<DirectionModelPinView>) = ModelSwitchSourcesResponse(
        groups = listOf(
            ModelSwitchSourceGroup(
                kind = ModelSwitchGroupKind.Native,
                label = "Local sign-in",
                sources = listOf(
                    ModelSwitchSource(
                        id = "native:claude",
                        group = ModelSwitchGroupKind.Native,
                        providerId = "launcher.claude",
                        label = "Claude Code",
                        defaultModel = "sonnet",
                        capability = ModelSwitchCapability.AllPurposes,
                        health = ModelSwitchHealth(state = "ok"),
                        quotaWindows = listOf(ModelSwitchQuotaWindow(label = "5h", remainingPercent = 82.0)),
                        hasWindowQuota = true,
                        selectable = true,
                        supportsPin = true,
                        currentDefault = true,
                    ),
                    ModelSwitchSource(
                        id = "native:codex",
                        group = ModelSwitchGroupKind.Native,
                        providerId = "launcher.codex",
                        label = "Codex",
                        defaultModel = "gpt-5.4",
                        capability = ModelSwitchCapability.AllPurposes,
                        health = ModelSwitchHealth(state = "ok"),
                        hasWindowQuota = true,
                        selectable = true,
                        supportsPin = true,
                    ),
                    ModelSwitchSource(
                        id = "native:agy",
                        group = ModelSwitchGroupKind.Native,
                        providerId = "launcher.agy",
                        label = "Antigravity",
                        capability = ModelSwitchCapability.AllPurposes,
                        health = ModelSwitchHealth(state = "not_logged_in", kind = "not_logged_in"),
                        selectable = false,
                        disabledReason = "Sign in first",
                        supportsPin = false,
                    ),
                ),
            ),
            ModelSwitchSourceGroup(
                kind = ModelSwitchGroupKind.Managed,
                label = "Managed gateways",
                sources = listOf(
                    ModelSwitchSource(
                        id = "managed:relay",
                        group = ModelSwitchGroupKind.Managed,
                        providerId = "launcher.relay",
                        label = "Team Gateway",
                        capability = ModelSwitchCapability.AllPurposes,
                        health = ModelSwitchHealth(state = "ok"),
                        selectable = true,
                        supportsPin = true,
                    ),
                ),
            ),
            ModelSwitchSourceGroup(
                kind = ModelSwitchGroupKind.Direct,
                label = "Direct API & extensions",
                sources = listOf(
                    ModelSwitchSource(
                        id = "direct:api.fast",
                        group = ModelSwitchGroupKind.Direct,
                        providerId = "api.fast",
                        label = "Fast Responses",
                        api = "responses",
                        defaultModel = "gpt-5-mini",
                        capability = ModelSwitchCapability.BackgroundOnly,
                        health = ModelSwitchHealth(state = "ok"),
                        selectable = true,
                        supportsPin = false,
                    ),
                ),
            ),
        ),
        directionPins = pins,
    )

    @Test fun hidesBulkSectionOnOlderHub404() {
        val api = object : ModelConfiguration {
            override suspend fun catalog() = catalog
            override suspend fun purpose(id: String): ModelPurposeDetail = throw ModelPurposeNotFound(id)
            override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft) = ModelPurposeSave.Conflict
            override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
            override suspend fun modelOverrides(): ModelOverridesSummary? = null
            override suspend fun switchSources(): ModelSwitchSourcesResponse? = null
        }
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    ModelConfigurationPage(api, onBack = {}, onPurpose = { _, _ -> })
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Main chat").assertIsDisplayed()
        rule.onNodeWithTag("model-switch-all-entry").assertDoesNotExist()
        rule.onNodeWithTag("model-reset-overrides-entry").assertDoesNotExist()
    }

    @Test fun compactDirectionPinsCollapsedAddEditUnpinAndV4PreviewUndoFlow() {
        var currentPins = listOf(
            DirectionModelPinView(directionId = "dir-1", name = "Persona Lead", project = "persona", pinned = false),
            DirectionModelPinView(directionId = "dir-2", name = "Infra Lead", project = "infra", pinned = false),
        )
        var appliedSwitch: ModelSwitchAllRequest? = null
        var rollbackCalled = false
        val pick = ModelConversationPickOverride(
            sessionId = "sess-42",
            title = "Refactor thread",
            current = ModelBindingSummary(provider = "launcher.codex", providerName = "Codex", model = "gpt-5.4"),
            role = "supervisor",
            source = "switch",
            otherEngine = true,
        )

        val api = object : ModelConfiguration {
            override suspend fun catalog() = catalog
            override suspend fun purpose(id: String): ModelPurposeDetail = throw ModelPurposeNotFound(id)
            override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft) = ModelPurposeSave.Conflict
            override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
            override suspend fun switchSources() = sampleSources(currentPins)
            override suspend fun modelOverrides() = ModelOverridesSummary(conversationPicks = listOf(pick))
            override suspend fun putDirectionModelPin(
                directionId: String,
                request: DirectionModelPinPutRequest,
            ): DirectionModelPinPutResponse {
                val updated = DirectionModelPinView(
                    directionId = directionId,
                    name = currentPins.first { it.directionId == directionId }.name,
                    project = currentPins.first { it.directionId == directionId }.project,
                    pinned = true,
                    pin = ModelBindingSummary(
                        provider = request.provider,
                        providerName = if (request.provider == "launcher.codex") "Codex" else "Claude Code",
                        model = request.model ?: "default",
                        effort = request.effort,
                    ),
                )
                currentPins = currentPins.map { if (it.directionId == directionId) updated else it }
                return DirectionModelPinPutResponse(direction = updated, handoffState = DirectionPinHandoffState.None)
            }
            override suspend fun deleteDirectionModelPin(directionId: String): DirectionModelPinPutResponse {
                val updated = currentPins.first { it.directionId == directionId }.copy(pinned = false, pin = null)
                currentPins = currentPins.map { if (it.directionId == directionId) updated else it }
                return DirectionModelPinPutResponse(direction = updated, handoffState = DirectionPinHandoffState.None)
            }
            override suspend fun switchAllModels(request: ModelSwitchAllRequest): ModelSwitchAllResponse {
                if (!request.dryRun) appliedSwitch = request
                val pinnedSkips = currentPins.filter { it.pinned }.map {
                    PinnedDirectionSkipped(directionId = it.directionId, name = it.name, pin = it.pin ?: ModelBindingSummary())
                }
                return ModelSwitchAllResponse(
                    mode = request.mode,
                    dryRun = request.dryRun,
                    applied = !request.dryRun,
                    target = ModelBindingSummary(provider = "launcher.claude", providerName = "Claude Code", model = "sonnet"),
                    willCreateProfile = request.mode == ModelSwitchMode.Balanced,
                    activeProfileName = if (request.mode == ModelSwitchMode.Balanced) "Balanced" else "Performance",
                    purposes = listOf(
                        ModelBulkPurposeChange(
                            purposeId = "assistant",
                            name = "Conversation defaults",
                            before = ModelBindingSummary(providerName = "Codex", model = "gpt-5.4"),
                            after = ModelBindingSummary(providerName = "Claude Code", model = "sonnet"),
                        ),
                    ),
                    tiers = listOf(
                        ModelBulkTierChange(
                            tier = "core",
                            before = ModelBindingSummary(providerName = "Codex"),
                            after = ModelBindingSummary(providerName = "Claude Code"),
                            afterCandidates = if (request.mode == ModelSwitchMode.Balanced) {
                                listOf(
                                    ModelBindingSummary(providerName = "Claude Code"),
                                    ModelBindingSummary(providerName = "Codex"),
                                )
                            } else {
                                emptyList()
                            },
                            balanced = request.mode == ModelSwitchMode.Balanced,
                        ),
                    ),
                    skipped = listOf(
                        ModelBulkSkippedItem(
                            purposeId = "inbox.triage",
                            name = "Information screening",
                            code = "incompatible",
                            reason = "Requires an API provider.",
                        ),
                    ),
                    autoHandoffs = listOf(
                        ModelSwitchAutoHandoffItem(
                            sessionId = "main-1",
                            title = "Main chat",
                            role = "main",
                            current = ModelBindingSummary(providerName = "Codex"),
                            target = ModelBindingSummary(providerName = "Claude Code"),
                            otherEngine = true,
                            immediate = request.mode == ModelSwitchMode.Immediate,
                            busy = true,
                        ),
                    ),
                    pinnedDirectionsSkipped = pinnedSkips,
                    conversationPicks = if (request.clearConversationPicks) listOf(pick) else emptyList(),
                    batchId = if (!request.dryRun && request.mode == ModelSwitchMode.Immediate) "swb_9" else null,
                    batch = if (!request.dryRun && request.mode == ModelSwitchMode.Immediate) {
                        ModelSwitchBatchStatus(
                            batchId = "swb_9",
                            mode = ModelSwitchMode.Immediate,
                            state = ModelSwitchBatchState.Partial,
                            total = 1,
                            done = 0,
                            deferredBusy = 1,
                            items = listOf(
                                ModelSwitchBatchItem(
                                    sessionId = "main-1",
                                    title = "Main chat",
                                    role = "main",
                                    state = ModelSwitchBatchItemState.DeferredBusy,
                                ),
                            ),
                        )
                    } else {
                        null
                    },
                    rollbackAvailable = true,
                    rollbackId = if (!request.dryRun) "rb-1" else null,
                )
            }
            override suspend fun rollbackProfileTo(rollbackId: String?): ModelProfilesView {
                rollbackCalled = true
                return ModelProfilesView()
            }
            override suspend fun resetModelOverrides(request: ModelResetOverridesRequest) =
                ModelResetOverridesResponse(dryRun = request.dryRun, applied = !request.dryRun)
        }

        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    ModelConfigurationPage(api, onBack = {}, onPurpose = { _, _ -> })
                }
            }
        }
        rule.waitForIdle()

        // 1. Enter Switch all models: one compact entry line naming the current default, a segmented mode control with
        //    one line for the chosen mode, usable sources by group, the signed-out source folded under "Other 1".
        rule.onNodeWithText("Now: Claude Code · tap to switch").assertIsDisplayed()
        rule.onNodeWithTag("model-switch-all-entry").assertIsDisplayed().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("model-bulk-top-undo-button").assertIsDisplayed().assertIsNotEnabled()
        rule.onNodeWithTag("model-bulk-mode-segmented").assertIsDisplayed()
        rule.onNode(hasText("Smooth") and hasAnyAncestor(hasTestTag("model-bulk-mode-segmented"))).assertIsDisplayed()
        rule.onNode(hasText("Switch now") and hasAnyAncestor(hasTestTag("model-bulk-mode-segmented"))).assertIsDisplayed()
        rule.onNode(hasText("Balanced") and hasAnyAncestor(hasTestTag("model-bulk-mode-segmented"))).assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-mode-desc-smooth").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-group-native").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-group-managed").assertIsDisplayed()
        rule.onNodeWithText("5h 82%", useUnmergedTree = true).assertExists()
        rule.onNodeWithTag("model-bulk-tuning-panel").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-source-details-native:codex").assertDoesNotExist()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("model-bulk-group-direct"))
        rule.onNodeWithTag("model-bulk-group-direct").assertIsDisplayed()
        rule.onNodeWithText("Background text only").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-source-native:agy").assertDoesNotExist()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("model-bulk-sources-others"))
        rule.onNodeWithText("Other 1 · signed out or unavailable").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-sources-others").performClick()
        rule.waitForIdle()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("model-bulk-source-native:agy"))
        rule.onNodeWithText("Not signed in").assertIsDisplayed()

        // 1b. The sticky bar keeps one summary; its notes open on tap.
        rule.onNodeWithTag("model-bulk-sticky-details").assertDoesNotExist()
        rule.onNodeWithTag("model-bulk-sticky-summary").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("model-bulk-sticky-details").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-sticky-summary").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("model-bulk-sticky-details").assertDoesNotExist()

        // 2. Options and direction pins sit folded under "More options", whose line says nothing differs from the defaults.
        rule.onNodeWithTag("model-bulk-opt-sub").assertDoesNotExist()
        rule.onNodeWithTag("model-bulk-dir-pins-section").assertDoesNotExist()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("model-bulk-more-options"))
        rule.onNodeWithText("Default settings").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-more-options").performClick()
        rule.waitForIdle()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("model-bulk-opt-sub"))
        rule.onNodeWithTag("model-bulk-opt-sub").assertIsDisplayed()
        // Compact Direction Pins: 0 pinned => collapsed ("All follow global"), NO unpinned direction rows rendered!
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("model-bulk-dir-pins-section"))
        rule.onNodeWithTag("model-bulk-dir-pins-status").assertIsDisplayed()
        rule.onNodeWithText("All follow global").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-dir-pin-row-dir-1").assertDoesNotExist()
        rule.onNodeWithTag("model-bulk-dir-pin-row-dir-2").assertDoesNotExist()

        // 3. Tap "+ Pin" => sheet opens with unpinned directions, pinnable sources ONLY (Responses filtered out!),
        //    collapsed 1-row model picker, and always-visible Save button.
        rule.onNodeWithTag("model-bulk-dir-pins-add").assertIsDisplayed().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("model-bulk-pin-sheet").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-pin-sheet-dir-dir-1").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-pin-sheet-provider-launcher.codex").assertIsDisplayed().performClick()
        rule.onNodeWithTag("model-bulk-pin-sheet-provider-api.fast").assertDoesNotExist()
        rule.onNodeWithTag("model-bulk-pin-sheet-model-row").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-pin-sheet-model-list").assertDoesNotExist()
        rule.onNodeWithTag("model-bulk-pin-sheet-model-row").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("model-bulk-pin-sheet-model-list").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-pin-sheet-save").assertIsDisplayed().performClick()
        rule.waitForIdle()

        // 4. After saving: ONLY the pinned direction appears as a compact single row; unpinned dir-2 stays hidden!
        rule.onNodeWithTag("model-bulk-pin-sheet").assertDoesNotExist()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("model-bulk-dir-pin-row-dir-1"))
        rule.onNodeWithTag("model-bulk-dir-pin-row-dir-1").assertIsDisplayed()
        rule.onNodeWithText("1 pinned").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-dir-pin-row-dir-2").assertDoesNotExist()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("model-bulk-more-options"))
        rule.onNodeWithText("Default settings · Will skip 1 pinned direction(s)").assertIsDisplayed()

        // 5. Tap "Edit" on pinned row => opens sheet scoped only to dir-1, then cancel closes it cleanly.
        rule.onNodeWithTag("model-bulk-dir-pin-edit-dir-1").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("model-bulk-pin-sheet").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-pin-sheet-dir-dir-2").assertDoesNotExist()
        rule.onNodeWithTag("model-bulk-pin-sheet-cancel").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("model-bulk-pin-sheet").assertDoesNotExist()

        // 6. Switch to Immediate mode, open preview, verify immediate handoff + pinned direction skipped + regular picks.
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("model-bulk-mode-segmented"))
        rule.onNode(hasText("Switch now") and hasAnyAncestor(hasTestTag("model-bulk-mode-segmented"))).performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("model-bulk-mode-desc-immediate").assertIsDisplayed()
        rule.onNodeWithText("Switch now · Skips 1 pinned").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-preview-button").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("model-bulk-handoff-main-1").assertIsDisplayed()
        rule.onNodeWithText("Busy · defers safely").assertIsDisplayed()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("model-bulk-pinned-skip-dir-1"))
        rule.onNodeWithTag("model-bulk-pinned-skip-dir-1").assertIsDisplayed()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("model-bulk-follow-switch"))
        rule.onNodeWithTag("model-bulk-follow-switch").assertIsDisplayed()

        // 7. Confirm switch => stays on page with live batch status + undo banner, then Undo last works!
        rule.onNodeWithTag("model-bulk-apply-button").performClick()
        rule.waitForIdle()
        assertEquals(ModelSwitchMode.Immediate, appliedSwitch?.mode)
        rule.onNodeWithTag("model-bulk-batch-status").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-undo-banner").assertIsDisplayed()
        rule.onNodeWithTag("model-bulk-top-undo-button").performClick()
        rule.waitForIdle()
        assertTrue(rollbackCalled)

        // 8. Unpin dir-1 => returns to 0-pinned collapsed state ("All follow global").
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("model-bulk-dir-pin-unpin-dir-1"))
        rule.onNodeWithTag("model-bulk-dir-pin-unpin-dir-1").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("model-bulk-dir-pin-row-dir-1").assertDoesNotExist()
        rule.onNodeWithText("All follow global").assertIsDisplayed()
    }
}

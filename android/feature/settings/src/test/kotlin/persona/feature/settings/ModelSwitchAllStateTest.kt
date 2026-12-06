package persona.feature.settings

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.DirectionModelPinPutRequest
import persona.core.contracts.api.DirectionModelPinPutResponse
import persona.core.contracts.api.DirectionModelPinView
import persona.core.contracts.api.DirectionPinHandoffState
import persona.core.contracts.api.ModelBindingSummary
import persona.core.contracts.api.ModelBulkPurposeChange
import persona.core.contracts.api.ModelBulkSkippedItem
import persona.core.contracts.api.ModelCatalog
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationDraft
import persona.core.contracts.api.ModelConfigurationUnsupported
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
import persona.core.contracts.api.ModelRoutineOverride
import persona.core.contracts.api.ModelSwitchAllRequest
import persona.core.contracts.api.ModelSwitchAllResponse
import persona.core.contracts.api.ModelSwitchBatchItem
import persona.core.contracts.api.ModelSwitchBatchItemState
import persona.core.contracts.api.ModelSwitchBatchState
import persona.core.contracts.api.ModelSwitchBatchStatus
import persona.core.contracts.api.ModelSwitchCapability
import persona.core.contracts.api.ModelSwitchGroupKind
import persona.core.contracts.api.ModelSwitchHealth
import persona.core.contracts.api.ModelSwitchMode
import persona.core.contracts.api.ModelSwitchRuntimeEntry
import persona.core.contracts.api.ModelSwitchSource
import persona.core.contracts.api.ModelSwitchSourceGroup
import persona.core.contracts.api.ModelSwitchSourcesResponse
import persona.core.contracts.api.ProviderModels

class ModelSwitchAllStateTest {
    private val providers = listOf(
        ModelProvider(id = "launcher.claude", name = "Claude Code", kind = "launcher", hidden = false),
        ModelProvider(id = "launcher.codex", name = "Codex", kind = "launcher", hidden = false),
        ModelProvider(id = "launcher.gw-claude", name = "Gateway Claude", kind = "launcher", hidden = false),
        ModelProvider(id = "api.openai", name = "OpenAI Responses", kind = "api", api = "responses", hidden = false, model = "gpt-5-mini"),
    )

    private val sampleSources = ModelSwitchSourcesResponse(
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
                        defaultModel = "claude-sonnet-4-6",
                        capability = ModelSwitchCapability.AllPurposes,
                        health = ModelSwitchHealth(state = "ok"),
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
                        disabledReason = "Not signed in",
                        supportsPin = false,
                    ),
                ),
            ),
            ModelSwitchSourceGroup(
                kind = ModelSwitchGroupKind.Managed,
                label = "Managed gateways",
                sources = listOf(
                    ModelSwitchSource(
                        id = "managed:gw",
                        group = ModelSwitchGroupKind.Managed,
                        providerId = "launcher.gw-claude",
                        label = "Acme Gateway",
                        capability = ModelSwitchCapability.AllPurposes,
                        health = ModelSwitchHealth(state = "ok"),
                        entries = listOf(
                            ModelSwitchRuntimeEntry(
                                providerId = "launcher.gw-claude",
                                runtime = "claude",
                                label = "Claude Code",
                                defaultModel = "claude-opus-4-6",
                                capability = ModelSwitchCapability.AllPurposes,
                                selectable = true,
                                supportsPin = true,
                            ),
                            ModelSwitchRuntimeEntry(
                                providerId = "launcher.gw-responses",
                                api = "responses",
                                label = "Responses API",
                                capability = ModelSwitchCapability.BackgroundOnly,
                                selectable = true,
                                supportsPin = false,
                            ),
                        ),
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
                        id = "direct:api.openai",
                        group = ModelSwitchGroupKind.Direct,
                        providerId = "api.openai",
                        label = "OpenAI Responses",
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
        activeProfileId = "perf",
        activeProfileName = "Performance",
        directionPins = listOf(
            DirectionModelPinView(directionId = "dir-1", name = "Persona Lead", project = "persona", pinned = false),
            DirectionModelPinView(directionId = "dir-2", name = "Infra Lead", project = "infra", pinned = false),
        ),
    )

    private val sampleOverrides = ModelOverridesSummary(
        conversationPicks = listOf(
            ModelConversationPickOverride(
                sessionId = "sess-1",
                title = "Backend work",
                current = ModelBindingSummary(provider = "launcher.codex", providerName = "Codex", model = "gpt-5.4"),
            ),
        ),
        routineOverrides = listOf(
            ModelRoutineOverride(
                taskId = "task-1",
                title = "Daily digest",
                current = ModelBindingSummary(provider = "launcher.claude", providerName = "Claude Code", model = "haiku"),
            ),
        ),
    )

    private fun fakeApi(
        onOverrides: suspend () -> ModelOverridesSummary? = { sampleOverrides },
        onSources: suspend () -> ModelSwitchSourcesResponse? = { sampleSources },
        onSwitchAll: suspend (ModelSwitchAllRequest) -> ModelSwitchAllResponse = { req ->
            ModelSwitchAllResponse(
                mode = req.mode,
                dryRun = req.dryRun,
                applied = !req.dryRun,
                target = ModelBindingSummary(provider = req.provider, providerName = "Claude Code", model = req.model, effort = req.effort),
                purposes = listOf(ModelBulkPurposeChange(purposeId = "assistant", name = "Main chat")),
                skipped = listOf(ModelBulkSkippedItem(purposeId = "inbox.triage", name = "Screening", code = "incompatible", reason = "API only")),
                conversationPicks = if (req.clearConversationPicks) sampleOverrides.conversationPicks else emptyList(),
                routineOverrides = if (req.clearRoutineOverrides) sampleOverrides.routineOverrides else emptyList(),
                rollbackAvailable = true,
                rollbackId = if (!req.dryRun) "rb-1" else null,
            )
        },
        onBatch: suspend (String) -> ModelSwitchBatchStatus = { id ->
            ModelSwitchBatchStatus(batchId = id, mode = ModelSwitchMode.Immediate, state = ModelSwitchBatchState.Completed, total = 1, done = 1)
        },
        onPutPin: suspend (String, DirectionModelPinPutRequest) -> DirectionModelPinPutResponse = { id, req ->
            DirectionModelPinPutResponse(
                direction = DirectionModelPinView(
                    directionId = id,
                    name = "Persona Lead",
                    pinned = true,
                    pin = ModelBindingSummary(provider = req.provider, providerName = "Claude Code", model = req.model, effort = req.effort),
                ),
                handoffState = DirectionPinHandoffState.None,
            )
        },
        onDeletePin: suspend (String) -> DirectionModelPinPutResponse = { id ->
            DirectionModelPinPutResponse(
                direction = DirectionModelPinView(directionId = id, name = "Persona Lead", pinned = false),
                handoffState = DirectionPinHandoffState.None,
            )
        },
        onRollback: suspend (String?) -> ModelProfilesView = { ModelProfilesView() },
        onReset: suspend (ModelResetOverridesRequest) -> ModelResetOverridesResponse = { req ->
            ModelResetOverridesResponse(
                dryRun = req.dryRun,
                applied = !req.dryRun,
                conversationPicks = if (req.clearConversationPicks) sampleOverrides.conversationPicks else emptyList(),
                routineOverrides = if (req.clearRoutineOverrides) sampleOverrides.routineOverrides else emptyList(),
            )
        },
        onProviderModels: suspend (String) -> ProviderModels? = {
            ProviderModels(models = listOf(AgentModel(id = "sonnet", name = "Claude Sonnet")))
        },
    ) = object : ModelConfiguration {
        override suspend fun catalog() = ModelCatalog(providers = providers)
        override suspend fun purpose(id: String): ModelPurposeDetail = throw ModelPurposeNotFound(id)
        override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft) = ModelPurposeSave.Conflict
        override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?) = onProviderModels(provider)
        override suspend fun switchSources() = onSources()
        override suspend fun switchBatch(batchId: String) = onBatch(batchId)
        override suspend fun putDirectionModelPin(directionId: String, request: DirectionModelPinPutRequest) = onPutPin(directionId, request)
        override suspend fun deleteDirectionModelPin(directionId: String) = onDeletePin(directionId)
        override suspend fun rollbackProfileTo(rollbackId: String?) = onRollback(rollbackId)
        override suspend fun modelOverrides() = onOverrides()
        override suspend fun switchAllModels(request: ModelSwitchAllRequest) = onSwitchAll(request)
        override suspend fun resetModelOverrides(request: ModelResetOverridesRequest) = onReset(request)
    }

    @Test fun hidesGracefullyWhenHubReturns404ForBothEndpoints() = runBlocking {
        val model = ModelSwitchAllModel(fakeApi(onOverrides = { null }, onSources = { null }))
        model.loadAll()
        assertEquals(false, model.state.value.supported)
    }

    @Test fun smoothImmediateBalancedFlowsBatchPollingAndUndoWork() = runBlocking {
        val requests = mutableListOf<ModelSwitchAllRequest>()
        var rolledBackId: String? = "unset"
        val model = ModelSwitchAllModel(
            fakeApi(
                onSwitchAll = { req ->
                    requests += req
                    ModelSwitchAllResponse(
                        mode = req.mode,
                        dryRun = req.dryRun,
                        applied = !req.dryRun,
                        target = ModelBindingSummary(provider = req.provider.ifBlank { req.sources.firstOrNull()?.provider }, providerName = "Claude Code", model = req.model),
                        purposes = listOf(ModelBulkPurposeChange(purposeId = "assistant", name = "Main chat")),
                        conversationPicks = if (req.clearConversationPicks) sampleOverrides.conversationPicks else emptyList(),
                        batchId = if (!req.dryRun && req.mode == ModelSwitchMode.Immediate) "swb_1" else null,
                        batch = if (!req.dryRun && req.mode == ModelSwitchMode.Immediate) {
                            ModelSwitchBatchStatus(
                                batchId = "swb_1",
                                mode = ModelSwitchMode.Immediate,
                                state = ModelSwitchBatchState.Running,
                                total = 2,
                                done = 1,
                                deferredBusy = 0,
                                items = listOf(
                                    ModelSwitchBatchItem(sessionId = "m1", title = "Main", role = "main", state = ModelSwitchBatchItemState.HandedOff),
                                    ModelSwitchBatchItem(sessionId = "s2", title = "Lead", role = "supervisor", state = ModelSwitchBatchItemState.Running),
                                ),
                            )
                        } else {
                            null
                        },
                        rollbackAvailable = true,
                        rollbackId = if (!req.dryRun) "rb-77" else null,
                    )
                },
                onBatch = { id ->
                    ModelSwitchBatchStatus(
                        batchId = id,
                        mode = ModelSwitchMode.Immediate,
                        state = ModelSwitchBatchState.Partial,
                        total = 2,
                        done = 1,
                        deferredBusy = 1,
                        items = listOf(
                            ModelSwitchBatchItem(sessionId = "m1", title = "Main", role = "main", state = ModelSwitchBatchItemState.HandedOff),
                            ModelSwitchBatchItem(sessionId = "s2", title = "Lead", role = "supervisor", state = ModelSwitchBatchItemState.DeferredBusy),
                        ),
                    )
                },
                onRollback = { id ->
                    rolledBackId = id
                    ModelProfilesView()
                },
            ),
        )
        model.loadAll()
        assertEquals(true, model.state.value.supported)
        val sources = requireNotNull(model.state.value.sourcesData)
        model.syncDefaults(sources, hasActiveProfile = true)
        assertEquals("native:claude", model.state.value.selectedSourceId)

        // Unselectable (not logged in) source is rejected.
        model.selectSource("native:agy", selectable = false)
        assertEquals("native:claude", model.state.value.selectedSourceId)

        // Balanced mode requires 2-3 sources and sends sources array.
        model.selectMode(ModelSwitchMode.Balanced)
        assertEquals(listOf("native:claude", "native:codex"), model.state.value.balancedSourceIds)
        assertTrue(model.canPreview(sources))
        model.toggleBalancedSource("native:codex", selectable = true)
        assertFalse(model.canPreview(sources))
        model.toggleBalancedSource("native:codex", selectable = true)
        assertTrue(model.canPreview(sources))
        val balPreview = model.previewSwitch(sources)
        assertNotNull(balPreview)
        assertEquals(ModelSwitchMode.Balanced, requests.last().mode)
        assertEquals(2, requests.last().sources.size)

        // Immediate mode preview, apply, batch poll (deferred_busy), and undo.
        model.selectMode(ModelSwitchMode.Immediate)
        assertNull(model.state.value.preview)
        model.selectModel("sonnet")
        model.selectEffort("high")
        assertNotNull(model.previewSwitch(sources))
        val applied = model.applySwitch(sources) { "Claude Code · sonnet" }
        assertNotNull(applied)
        assertEquals("swb_1", model.state.value.activeBatch?.batchId)
        assertEquals("rb-77", model.state.value.lastUndo?.rollbackId)

        model.pollActiveBatch()
        assertEquals(ModelSwitchBatchState.Partial, model.state.value.activeBatch?.state)
        assertEquals(1, model.state.value.activeBatch?.deferredBusy)

        assertTrue(model.undoLastSwitch())
        assertEquals("rb-77", rolledBackId)
        assertNull(model.state.value.lastUndo)
        assertNull(model.state.value.activeBatch)
    }

    @Test fun directionPinSheetFiltersBackgroundOnlyAndSupportsAddEditUnpin() = runBlocking {
        val pinnable = pinnableSourceOptions(sampleSources)
        assertEquals(listOf("launcher.claude", "launcher.codex", "launcher.gw-claude"), pinnable.map(PinnableSourceOption::providerId))
        assertFalse(pinnable.any { it.providerId == "api.openai" || it.providerId == "launcher.gw-responses" || it.providerId == "launcher.agy" })

        var pinnedDir: DirectionModelPinView = sampleSources.directionPins.first()
        var currentSources = sampleSources
        var lastPut: Pair<String, DirectionModelPinPutRequest>? = null
        var lastDeleted: String? = null

        val model = ModelSwitchAllModel(
            fakeApi(
                onSources = { currentSources },
                onPutPin = { id, req ->
                    lastPut = id to req
                    pinnedDir = DirectionModelPinView(
                        directionId = id,
                        name = "Persona Lead",
                        project = "persona",
                        pinned = true,
                        pin = ModelBindingSummary(provider = req.provider, providerName = "Codex", model = req.model, effort = req.effort),
                    )
                    currentSources = currentSources.copy(
                        directionPins = listOf(pinnedDir, sampleSources.directionPins[1]),
                    )
                    DirectionModelPinPutResponse(direction = pinnedDir, handoffState = DirectionPinHandoffState.DeferredBusy)
                },
                onDeletePin = { id ->
                    lastDeleted = id
                    val cleared = pinnedDir.copy(pinned = false, pin = null)
                    currentSources = currentSources.copy(
                        directionPins = listOf(cleared, sampleSources.directionPins[1]),
                    )
                    DirectionModelPinPutResponse(direction = cleared, handoffState = DirectionPinHandoffState.None)
                },
            ),
        )
        model.loadAll()
        val initialSources = requireNotNull(model.state.value.sourcesData)

        // Open add sheet -> picks first unpinned direction and first pinnable source.
        model.openAddDirectionPinSheet(initialSources)
        val addSheet = requireNotNull(model.state.value.pinSheet)
        assertFalse(addSheet.isEdit)
        assertEquals("dir-1", addSheet.directionId)
        assertEquals("launcher.claude", addSheet.providerId)

        model.selectPinSheetProvider("launcher.codex")
        model.selectPinSheetModel("gpt-5.4")
        model.selectPinSheetEffort("high")
        val saved = model.saveDirectionPin()
        assertNotNull(saved)
        assertEquals(DirectionPinHandoffState.DeferredBusy, saved?.handoffState)
        assertEquals("dir-1", lastPut?.first)
        assertEquals("launcher.codex", lastPut?.second?.provider)
        assertEquals("gpt-5.4", lastPut?.second?.model)
        assertEquals("high", lastPut?.second?.effort)
        assertNull(model.state.value.pinSheet)
        assertTrue(model.state.value.sourcesData?.directionPins?.first()?.pinned == true)

        // Open edit sheet -> pre-fills existing pin.
        model.openEditDirectionPinSheet(pinnedDir, requireNotNull(model.state.value.sourcesData))
        val editSheet = requireNotNull(model.state.value.pinSheet)
        assertTrue(editSheet.isEdit)
        assertEquals("dir-1", editSheet.directionId)
        assertEquals("launcher.codex", editSheet.providerId)
        assertEquals("gpt-5.4", editSheet.modelId)
        assertEquals("high", editSheet.effort)
        model.closeDirectionPinSheet()
        assertNull(model.state.value.pinSheet)

        // Clear pin -> returns to follow global.
        val unpinned = model.clearDirectionPin("dir-1")
        assertNotNull(unpinned)
        assertEquals("dir-1", lastDeleted)
        assertFalse(model.state.value.sourcesData?.directionPins?.first()?.pinned == true)
    }

    @Test fun resetOverridesPreviewAndApplyFlowAnd404Handling() = runBlocking {
        val resetReqs = mutableListOf<ModelResetOverridesRequest>()
        val model = ModelSwitchAllModel(
            fakeApi(
                onReset = { req ->
                    resetReqs += req
                    ModelResetOverridesResponse(
                        dryRun = req.dryRun,
                        applied = !req.dryRun,
                        conversationPicks = if (req.clearConversationPicks) sampleOverrides.conversationPicks else emptyList(),
                        routineOverrides = if (req.clearRoutineOverrides) sampleOverrides.routineOverrides else emptyList(),
                    )
                },
            ),
        )
        model.loadResetPreview()
        assertNotNull(model.state.value.resetPreview)
        assertTrue(model.state.value.resetPicks)
        assertTrue(model.state.value.resetRoutines)

        model.setResetRoutines(false)
        val applied = model.applyResetOverrides()
        assertNotNull(applied)
        assertTrue(applied!!.applied)
        assertEquals(1, applied.conversationPicks.size)
        assertEquals(0, applied.routineOverrides.size)
        assertEquals(2, resetReqs.size)

        val legacyModel = ModelSwitchAllModel(
            fakeApi(onSwitchAll = { throw ModelConfigurationUnsupported() }),
        )
        legacyModel.syncDefaults(sampleSources, hasActiveProfile = false)
        assertNull(legacyModel.previewSwitch(sampleSources))
        assertEquals(false, legacyModel.state.value.supported)
    }
}

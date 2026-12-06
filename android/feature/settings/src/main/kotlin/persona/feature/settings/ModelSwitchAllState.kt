package persona.feature.settings

import android.content.res.Resources
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.api.DirectionModelPinPutRequest
import persona.core.contracts.api.DirectionModelPinPutResponse
import persona.core.contracts.api.DirectionModelPinView
import persona.core.contracts.api.ModelBindingSummary
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationUnsupported
import persona.core.contracts.api.ModelOverridesSummary
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelResetOverridesRequest
import persona.core.contracts.api.ModelResetOverridesResponse
import persona.core.contracts.api.ModelSwitchAllRequest
import persona.core.contracts.api.ModelSwitchAllResponse
import persona.core.contracts.api.ModelSwitchBatchState
import persona.core.contracts.api.ModelSwitchBatchStatus
import persona.core.contracts.api.ModelSwitchCapability
import persona.core.contracts.api.ModelSwitchGroupKind
import persona.core.contracts.api.ModelSwitchHealth
import persona.core.contracts.api.ModelSwitchMode
import persona.core.contracts.api.ModelSwitchModelOption
import persona.core.contracts.api.ModelSwitchRuntimeEntry
import persona.core.contracts.api.ModelSwitchSource
import persona.core.contracts.api.ModelSwitchSourceGroup
import persona.core.contracts.api.ModelSwitchSourcesResponse
import persona.core.contracts.api.ModelSwitchTarget
import persona.core.designsystem.UiText
import persona.core.designsystem.failureReasonText

internal data class ModelBulkOption(
    val id: String,
    val label: String,
)

internal data class PinnableSourceOption(
    val providerId: String,
    val label: String,
    val defaultModel: String? = null,
    val models: List<ModelSwitchModelOption> = emptyList(),
    val isApi: Boolean = false,
)

internal data class LastBulkSwitchUndo(
    val rollbackId: String?,
    val summary: String,
)

internal data class DirectionPinSheetState(
    val isEdit: Boolean,
    val directionId: String,
    val directionName: String,
    val providerId: String,
    val modelId: String = "",
    val customModelMode: Boolean = false,
    val customModelText: String = "",
    val effort: String = "",
    val listedModelsProvider: String = "",
    val listedModels: List<ModelBulkOption> = emptyList(),
    val loadingModels: Boolean = false,
    val saving: Boolean = false,
    val error: UiText? = null,
) {
    val effectiveModelInput: String
        get() = if (customModelMode) customModelText.trim() else modelId.trim()
}

internal data class ModelSwitchAllUiState(
    val supported: Boolean? = null,
    val loadingOverrides: Boolean = false,
    val sourcesData: ModelSwitchSourcesResponse? = null,
    val overrides: ModelOverridesSummary = ModelOverridesSummary(),
    val mode: String = ModelSwitchMode.Smooth,
    val selectedSourceId: String = "",
    val balancedSourceIds: List<String> = emptyList(),
    val selectedEntryBySource: Map<String, String> = emptyMap(),
    val modelId: String = "",
    val customModelMode: Boolean = false,
    val customModelText: String = "",
    val effort: String = "",
    val includeSubPurposes: Boolean = true,
    val includeTiers: Boolean = true,
    val includeTiersTouched: Boolean = false,
    val followDefaults: Boolean = true,
    val clearRoutineOverrides: Boolean = false,
    val listedModelsProvider: String = "",
    val listedModels: List<ModelBulkOption> = emptyList(),
    val loadingModels: Boolean = false,
    val previewBusy: Boolean = false,
    val applyBusy: Boolean = false,
    val preview: ModelSwitchAllResponse? = null,
    val error: UiText? = null,
    val lastUndo: LastBulkSwitchUndo? = null,
    val undoBusy: Boolean = false,
    val undoError: UiText? = null,
    val activeBatch: ModelSwitchBatchStatus? = null,
    val pinSheet: DirectionPinSheetState? = null,
    val unpinningDirectionId: String? = null,
    val resetBusy: Boolean = false,
    val resetPreview: ModelResetOverridesResponse? = null,
    val resetPicks: Boolean = true,
    val resetRoutines: Boolean = true,
    val resetError: UiText? = null,
) {
    val effectiveModelInput: String
        get() = if (customModelMode) customModelText.trim() else modelId.trim()
}

private val NATIVE_LAUNCHER_NAMES = setOf("claude", "codex", "agy", "pi", "omp", "traex")

internal fun selectableBulkProviders(providers: List<ModelProvider>): List<ModelProvider> =
    providers.filter { !it.hidden && it.kind != "plugin" && it.source != "desktop" }

internal fun fallbackSwitchSources(
    providers: List<ModelProvider>,
    nativeLabel: String,
    managedLabel: String,
    directLabel: String,
): ModelSwitchSourcesResponse {
    val native = mutableListOf<ModelSwitchSource>()
    val managed = mutableListOf<ModelSwitchSource>()
    val direct = mutableListOf<ModelSwitchSource>()
    for (p in selectableBulkProviders(providers)) {
        val launcherName = if (p.id.startsWith("launcher.")) p.id.removePrefix("launcher.") else ""
        when {
            p.kind == "api" -> {
                val isMessages = p.api.isNullOrBlank() || p.api.equals("messages", ignoreCase = true)
                direct += ModelSwitchSource(
                    id = "direct:${p.id}",
                    group = ModelSwitchGroupKind.Direct,
                    providerId = p.id,
                    label = p.displayName,
                    api = p.api,
                    defaultModel = p.model,
                    capability = if (isMessages) ModelSwitchCapability.AllPurposes else ModelSwitchCapability.BackgroundOnly,
                    health = ModelSwitchHealth(),
                    hasWindowQuota = false,
                    selectable = true,
                    supportsPin = isMessages,
                )
            }
            launcherName.isNotEmpty() && p.source != "persona" && launcherName in NATIVE_LAUNCHER_NAMES -> {
                native += ModelSwitchSource(
                    id = "native:$launcherName",
                    group = ModelSwitchGroupKind.Native,
                    providerId = p.id,
                    label = p.displayName,
                    runtime = p.agent ?: launcherName,
                    defaultModel = p.model,
                    capability = ModelSwitchCapability.AllPurposes,
                    health = ModelSwitchHealth(),
                    hasWindowQuota = false,
                    selectable = true,
                    supportsPin = true,
                )
            }
            else -> {
                managed += ModelSwitchSource(
                    id = "managed:${launcherName.ifEmpty { p.id }}",
                    group = ModelSwitchGroupKind.Managed,
                    providerId = p.id,
                    label = p.displayName,
                    runtime = p.agent,
                    defaultModel = p.model,
                    capability = ModelSwitchCapability.AllPurposes,
                    health = ModelSwitchHealth(),
                    hasWindowQuota = false,
                    selectable = true,
                    supportsPin = true,
                )
            }
        }
    }
    return ModelSwitchSourcesResponse(
        groups = listOf(
            ModelSwitchSourceGroup(kind = ModelSwitchGroupKind.Native, label = nativeLabel, sources = native),
            ModelSwitchSourceGroup(kind = ModelSwitchGroupKind.Managed, label = managedLabel, sources = managed),
            ModelSwitchSourceGroup(kind = ModelSwitchGroupKind.Direct, label = directLabel, sources = direct),
        ),
        directionPins = emptyList(),
    )
}

internal fun ModelSwitchSourcesResponse.allSources(): List<ModelSwitchSource> =
    groups.flatMap(ModelSwitchSourceGroup::sources)

internal fun entryForSource(
    source: ModelSwitchSource,
    selectedEntryBySource: Map<String, String>,
): ModelSwitchRuntimeEntry? {
    if (source.entries.isEmpty()) return null
    val chosen = selectedEntryBySource[source.id]
    if (!chosen.isNullOrBlank()) {
        source.entries.firstOrNull { it.providerId == chosen }?.let { return it }
    }
    return source.entries.firstOrNull { it.providerId == source.providerId } ?: source.entries.first()
}

internal fun effectiveProviderFor(
    source: ModelSwitchSource,
    selectedEntryBySource: Map<String, String>,
): String = entryForSource(source, selectedEntryBySource)?.providerId?.takeIf(String::isNotBlank) ?: source.providerId

internal fun effectiveDefaultModelFor(
    source: ModelSwitchSource,
    selectedEntryBySource: Map<String, String>,
): String? = entryForSource(source, selectedEntryBySource)?.defaultModel?.takeIf(String::isNotBlank)
    ?: source.defaultModel?.takeIf(String::isNotBlank)

/**
 * Sources eligible to pin a resident direction lead (both lead chat and its coding agents).
 * Explicitly filters out unselectable sources and background-text-only APIs (Responses / Chat).
 */
internal fun pinnableSourceOptions(sources: ModelSwitchSourcesResponse): List<PinnableSourceOption> {
    val out = mutableListOf<PinnableSourceOption>()
    val seen = HashSet<String>()
    for (src in sources.allSources()) {
        if (!src.selectable) continue
        if (src.entries.isNotEmpty()) {
            for (entry in src.entries) {
                if (!entry.selectable || !entry.supportsPin ||
                    entry.capability == ModelSwitchCapability.BackgroundOnly ||
                    !seen.add(entry.providerId)
                ) {
                    continue
                }
                val label = if (src.entries.size > 1) "${src.label} · ${entry.label}" else src.label
                out += PinnableSourceOption(
                    providerId = entry.providerId,
                    label = label,
                    defaultModel = entry.defaultModel,
                    models = entry.models,
                    isApi = !entry.api.isNullOrBlank(),
                )
            }
            continue
        }
        if (!src.supportsPin ||
            src.capability == ModelSwitchCapability.BackgroundOnly ||
            !seen.add(src.providerId)
        ) {
            continue
        }
        out += PinnableSourceOption(
            providerId = src.providerId,
            label = src.label,
            defaultModel = src.defaultModel,
            models = src.models,
            isApi = !src.api.isNullOrBlank(),
        )
    }
    return out
}

internal fun formatBulkBinding(res: Resources, binding: ModelBindingSummary): String {
    val parts = listOfNotNull(
        binding.providerName?.takeIf(String::isNotBlank) ?: binding.provider?.takeIf(String::isNotBlank),
        binding.model?.takeIf(String::isNotBlank),
        binding.effort?.takeIf(String::isNotBlank)?.let { res.getString(R.string.settings_src_model_effort_summary, it) },
    )
    return if (parts.isEmpty()) res.getString(R.string.settings_model_bulk_model_default) else parts.joinToString(" · ")
}

internal fun formatResetClock(iso: String?, zone: ZoneId = ZoneId.systemDefault()): String {
    val raw = iso?.trim()?.takeIf(String::isNotEmpty) ?: return ""
    return try {
        DateTimeFormatter.ofPattern("HH:mm").withZone(zone).format(Instant.parse(raw))
    } catch (_: Throwable) {
        ""
    }
}

internal class ModelSwitchAllModel(private val api: ModelConfiguration) {
    private val mutable = MutableStateFlow(ModelSwitchAllUiState())
    val state = mutable.asStateFlow()

    suspend fun loadOverrides() = loadAll()

    suspend fun loadAll() {
        mutable.update { it.copy(loadingOverrides = true) }
        try {
            val (ov, src) = coroutineScope {
                val ovJob = async {
                    try {
                        api.modelOverrides()
                    } catch (cancel: CancellationException) {
                        throw cancel
                    } catch (_: ModelConfigurationUnsupported) {
                        null
                    }
                }
                val srcJob = async {
                    try {
                        api.switchSources()
                    } catch (cancel: CancellationException) {
                        throw cancel
                    } catch (_: ModelConfigurationUnsupported) {
                        null
                    } catch (_: Throwable) {
                        null
                    }
                }
                ovJob.await() to srcJob.await()
            }
            if (ov == null && src == null) {
                mutable.update { it.copy(supported = false, loadingOverrides = false) }
            } else {
                mutable.update { cur ->
                    cur.copy(
                        supported = true,
                        overrides = ov ?: cur.overrides,
                        sourcesData = src ?: cur.sourcesData,
                        loadingOverrides = false,
                    )
                }
            }
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (_: ModelConfigurationUnsupported) {
            mutable.update { it.copy(supported = false, loadingOverrides = false) }
        } catch (_: Throwable) {
            mutable.update { it.copy(loadingOverrides = false) }
        }
    }

    fun effectiveSources(
        providers: List<ModelProvider>,
        nativeLabel: String,
        managedLabel: String,
        directLabel: String,
    ): ModelSwitchSourcesResponse =
        mutable.value.sourcesData ?: fallbackSwitchSources(providers, nativeLabel, managedLabel, directLabel)

    fun syncDefaults(
        sources: ModelSwitchSourcesResponse,
        hasActiveProfile: Boolean,
    ) {
        val selectable = sources.allSources().filter(ModelSwitchSource::selectable)
        val validIds = selectable.map(ModelSwitchSource::id).toSet()
        mutable.update { cur ->
            val nextSourceId = when {
                selectable.isEmpty() -> ""
                cur.selectedSourceId in validIds -> cur.selectedSourceId
                else -> (selectable.firstOrNull(ModelSwitchSource::currentDefault) ?: selectable.first()).id
            }
            val keptBalanced = cur.balancedSourceIds.filter { it in validIds }
            val nextBalanced = when {
                keptBalanced.isNotEmpty() -> keptBalanced
                sources.balancedSources.size >= 2 -> {
                    val matched = selectable.filter { it.providerId in sources.balancedSources }.take(3).map(ModelSwitchSource::id)
                    if (matched.size >= 2) matched else selectable.take(2).map(ModelSwitchSource::id)
                }
                else -> selectable.take(2).map(ModelSwitchSource::id)
            }
            val nextTiers = if (cur.includeTiersTouched) cur.includeTiers else hasActiveProfile
            val sourceChanged = nextSourceId != cur.selectedSourceId
            if (!sourceChanged && nextBalanced == cur.balancedSourceIds && nextTiers == cur.includeTiers) {
                cur
            } else {
                cur.copy(
                    selectedSourceId = nextSourceId,
                    balancedSourceIds = nextBalanced,
                    includeTiers = nextTiers,
                    modelId = if (sourceChanged) "" else cur.modelId,
                    customModelMode = if (sourceChanged) false else cur.customModelMode,
                    customModelText = if (sourceChanged) "" else cur.customModelText,
                    effort = if (sourceChanged) "" else cur.effort,
                )
            }
        }
    }

    suspend fun loadModelsForSource(
        source: ModelSwitchSource?,
        entry: ModelSwitchRuntimeEntry?,
        providerObj: ModelProvider?,
    ) {
        if (source == null || !source.selectable) return
        val providerId = entry?.providerId?.takeIf(String::isNotBlank) ?: source.providerId
        if (providerId.isBlank()) return
        val staticList = (entry?.models?.takeIf { it.isNotEmpty() } ?: source.models).map { m ->
            ModelBulkOption(m.id, m.name.takeIf { it.isNotBlank() && it != m.id }?.let { "$it (${m.id})" } ?: m.id)
        }
        val defaultFallback = (entry?.defaultModel ?: source.defaultModel ?: providerObj?.model)
            ?.trim()?.takeIf(String::isNotBlank)
            ?.let { listOf(ModelBulkOption(it, it)) }.orEmpty()
        val fallback = staticList.ifEmpty { defaultFallback }
        val isApiOnly = providerObj?.kind == "api" || !entry?.api.isNullOrBlank() || !source.api.isNullOrBlank()
        if (isApiOnly) {
            mutable.update { it.copy(listedModelsProvider = providerId, listedModels = fallback, loadingModels = false) }
            return
        }
        mutable.update { it.copy(listedModelsProvider = providerId, listedModels = fallback, loadingModels = true) }
        try {
            val loaded = api.providerModels(providerId)
            val options = loaded?.models.orEmpty().map { m ->
                ModelBulkOption(m.id, m.name.takeIf { it.isNotBlank() && it != m.id }?.let { "$it (${m.id})" } ?: m.id)
            }.ifEmpty { fallback }
            mutable.update { cur ->
                if (cur.listedModelsProvider != providerId) cur
                else cur.copy(listedModelsProvider = providerId, listedModels = options, loadingModels = false)
            }
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (_: Throwable) {
            mutable.update { cur ->
                if (cur.listedModelsProvider != providerId) cur
                else cur.copy(listedModelsProvider = providerId, listedModels = fallback, loadingModels = false)
            }
        }
    }

    fun selectMode(mode: String) = mutable.update {
        if (it.mode == mode) it
        else it.copy(mode = mode, preview = null, error = null)
    }

    fun selectSource(sourceId: String, selectable: Boolean = true) {
        if (!selectable) return
        mutable.update {
            if (it.selectedSourceId == sourceId) it
            else it.copy(
                selectedSourceId = sourceId,
                modelId = "",
                customModelMode = false,
                customModelText = "",
                effort = "",
                preview = null,
                error = null,
            )
        }
    }

    fun selectSourceEntry(sourceId: String, entryProviderId: String, selectSourceAlso: Boolean) = mutable.update { cur ->
        val nextMap = cur.selectedEntryBySource + (sourceId to entryProviderId)
        val switchedProvider = cur.selectedEntryBySource[sourceId] != entryProviderId || (selectSourceAlso && cur.selectedSourceId != sourceId)
        cur.copy(
            selectedEntryBySource = nextMap,
            selectedSourceId = if (selectSourceAlso) sourceId else cur.selectedSourceId,
            modelId = if (switchedProvider) "" else cur.modelId,
            customModelMode = if (switchedProvider) false else cur.customModelMode,
            customModelText = if (switchedProvider) "" else cur.customModelText,
            effort = if (switchedProvider) "" else cur.effort,
            preview = null,
            error = null,
        )
    }

    fun toggleBalancedSource(sourceId: String, selectable: Boolean = true) {
        if (!selectable) return
        mutable.update { cur ->
            val next = if (sourceId in cur.balancedSourceIds) {
                cur.balancedSourceIds.filterNot { it == sourceId }
            } else if (cur.balancedSourceIds.size >= 3) {
                cur.balancedSourceIds
            } else {
                cur.balancedSourceIds + sourceId
            }
            cur.copy(balancedSourceIds = next, preview = null, error = null)
        }
    }

    fun selectModel(id: String) = mutable.update {
        it.copy(modelId = id, customModelMode = false, preview = null, error = null)
    }

    fun enableCustomModel() = mutable.update {
        it.copy(customModelMode = true, preview = null, error = null)
    }

    fun setCustomModelText(value: String) = mutable.update {
        it.copy(customModelText = value, preview = null, error = null)
    }

    fun selectEffort(effort: String) = mutable.update {
        it.copy(effort = effort, preview = null, error = null)
    }

    fun setIncludeSubPurposes(enabled: Boolean) = mutable.update {
        it.copy(includeSubPurposes = enabled, preview = null, error = null)
    }

    fun setIncludeTiers(enabled: Boolean) = mutable.update {
        it.copy(includeTiers = enabled, includeTiersTouched = true, preview = null, error = null)
    }

    fun setFollowDefaults(enabled: Boolean) = mutable.update { it.copy(followDefaults = enabled) }

    fun setClearRoutineOverrides(enabled: Boolean) = mutable.update {
        it.copy(clearRoutineOverrides = enabled, preview = null, error = null)
    }

    fun clearPreview() = mutable.update { it.copy(preview = null, error = null) }

    fun canPreview(sources: ModelSwitchSourcesResponse): Boolean {
        val cur = mutable.value
        val all = sources.allSources()
        return if (cur.mode == ModelSwitchMode.Balanced) {
            val validCount = cur.balancedSourceIds.count { id -> all.any { it.id == id && it.selectable } }
            validCount in 2..3
        } else {
            val src = all.firstOrNull { it.id == cur.selectedSourceId }
            src != null && src.selectable && effectiveProviderFor(src, cur.selectedEntryBySource).isNotBlank()
        }
    }

    private fun buildRequest(dryRun: Boolean, sources: ModelSwitchSourcesResponse): ModelSwitchAllRequest {
        val cur = mutable.value
        val all = sources.allSources()
        if (cur.mode == ModelSwitchMode.Balanced) {
            val targets = cur.balancedSourceIds.mapNotNull { id ->
                all.firstOrNull { it.id == id && it.selectable }
            }.map { src ->
                ModelSwitchTarget(
                    provider = effectiveProviderFor(src, cur.selectedEntryBySource),
                    model = effectiveDefaultModelFor(src, cur.selectedEntryBySource),
                )
            }
            return ModelSwitchAllRequest(
                mode = ModelSwitchMode.Balanced,
                sources = targets,
                includeSubPurposes = cur.includeSubPurposes,
                includeTiers = true,
                clearConversationPicks = dryRun || cur.followDefaults,
                clearRoutineOverrides = cur.clearRoutineOverrides,
                dryRun = dryRun,
            )
        }
        val selected = all.firstOrNull { it.id == cur.selectedSourceId }
        val activeProvider = selected?.let { effectiveProviderFor(it, cur.selectedEntryBySource) }.orEmpty()
        return ModelSwitchAllRequest(
            mode = cur.mode,
            provider = activeProvider,
            model = cur.effectiveModelInput.ifBlank { null },
            effort = cur.effort.ifBlank { null },
            includeSubPurposes = cur.includeSubPurposes,
            includeTiers = cur.includeTiers,
            clearConversationPicks = dryRun || cur.followDefaults,
            clearRoutineOverrides = cur.clearRoutineOverrides,
            dryRun = dryRun,
        )
    }

    suspend fun previewSwitch(sources: ModelSwitchSourcesResponse): ModelSwitchAllResponse? {
        val cur = mutable.value
        if (!canPreview(sources) || cur.previewBusy || cur.applyBusy) return null
        mutable.update { it.copy(previewBusy = true, error = null) }
        return try {
            val res = api.switchAllModels(buildRequest(dryRun = true, sources = sources))
            mutable.update { it.copy(preview = res, previewBusy = false, error = null, followDefaults = true) }
            res
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (_: ModelConfigurationUnsupported) {
            mutable.update { it.copy(supported = false, previewBusy = false, preview = null) }
            null
        } catch (failure: Throwable) {
            mutable.update { it.copy(previewBusy = false, error = failureReasonText(failure)) }
            null
        }
    }

    suspend fun applySwitch(
        sources: ModelSwitchSourcesResponse,
        summaryFormatter: (ModelSwitchAllResponse) -> String,
    ): ModelSwitchAllResponse? {
        val cur = mutable.value
        if (!canPreview(sources) || cur.applyBusy) return null
        mutable.update { it.copy(applyBusy = true, error = null, undoError = null) }
        return try {
            val res = api.switchAllModels(buildRequest(dryRun = false, sources = sources))
            val undo = if (res.rollbackAvailable) {
                LastBulkSwitchUndo(rollbackId = res.rollbackId, summary = summaryFormatter(res))
            } else {
                cur.lastUndo
            }
            mutable.update {
                it.copy(
                    applyBusy = false,
                    preview = null,
                    error = null,
                    activeBatch = res.batch,
                    lastUndo = undo,
                )
            }
            loadAll()
            res
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (_: ModelConfigurationUnsupported) {
            mutable.update { it.copy(supported = false, applyBusy = false, preview = null) }
            null
        } catch (failure: Throwable) {
            mutable.update { it.copy(applyBusy = false, error = failureReasonText(failure)) }
            null
        }
    }

    suspend fun pollActiveBatch() {
        val batch = mutable.value.activeBatch ?: return
        if (batch.state != ModelSwitchBatchState.Running || batch.batchId.isBlank()) return
        try {
            val next = api.switchBatch(batch.batchId)
            mutable.update { cur ->
                if (cur.activeBatch?.batchId == batch.batchId) cur.copy(activeBatch = next) else cur
            }
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (_: Throwable) {
            // Keep last known batch status on transient network hiccup.
        }
    }

    suspend fun undoLastSwitch(fallbackRollbackId: String? = null): Boolean {
        val cur = mutable.value
        if (cur.undoBusy) return false
        val targetId = cur.lastUndo?.rollbackId ?: fallbackRollbackId
        mutable.update { it.copy(undoBusy = true, undoError = null) }
        return try {
            api.rollbackProfileTo(targetId)
            mutable.update { it.copy(undoBusy = false, lastUndo = null, activeBatch = null, undoError = null, preview = null) }
            loadAll()
            true
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (failure: Throwable) {
            mutable.update { it.copy(undoBusy = false, undoError = failureReasonText(failure)) }
            false
        }
    }

    // ---- Compact Direction Director Pinned Model Editor ----

    fun openAddDirectionPinSheet(sources: ModelSwitchSourcesResponse) {
        val unpinned = sources.directionPins.filterNot(DirectionModelPinView::pinned)
        val firstDir = unpinned.firstOrNull() ?: return
        val options = pinnableSourceOptions(sources)
        val firstOpt = options.firstOrNull()
        mutable.update {
            it.copy(
                pinSheet = DirectionPinSheetState(
                    isEdit = false,
                    directionId = firstDir.directionId,
                    directionName = firstDir.name,
                    providerId = firstOpt?.providerId.orEmpty(),
                ),
            )
        }
    }

    fun openEditDirectionPinSheet(dir: DirectionModelPinView, sources: ModelSwitchSourcesResponse) {
        val options = pinnableSourceOptions(sources)
        val existingProvider = dir.pin?.provider?.takeIf(String::isNotBlank)
        val providerId = existingProvider?.takeIf { id -> options.any { it.providerId == id } }
            ?: existingProvider
            ?: options.firstOrNull()?.providerId.orEmpty()
        mutable.update {
            it.copy(
                pinSheet = DirectionPinSheetState(
                    isEdit = true,
                    directionId = dir.directionId,
                    directionName = dir.name,
                    providerId = providerId,
                    modelId = dir.pin?.model.orEmpty(),
                    effort = dir.pin?.effort.orEmpty(),
                ),
            )
        }
    }

    fun closeDirectionPinSheet() = mutable.update { it.copy(pinSheet = null) }

    fun selectPinSheetDirection(directionId: String, directionName: String) = mutable.update { cur ->
        val sheet = cur.pinSheet ?: return@update cur
        cur.copy(pinSheet = sheet.copy(directionId = directionId, directionName = directionName, error = null))
    }

    fun selectPinSheetProvider(providerId: String) = mutable.update { cur ->
        val sheet = cur.pinSheet ?: return@update cur
        if (sheet.providerId == providerId) cur
        else cur.copy(
            pinSheet = sheet.copy(
                providerId = providerId,
                modelId = "",
                customModelMode = false,
                customModelText = "",
                effort = "",
                error = null,
            ),
        )
    }

    fun selectPinSheetModel(modelId: String) = mutable.update { cur ->
        val sheet = cur.pinSheet ?: return@update cur
        cur.copy(pinSheet = sheet.copy(modelId = modelId, customModelMode = false, error = null))
    }

    fun enablePinSheetCustomModel() = mutable.update { cur ->
        val sheet = cur.pinSheet ?: return@update cur
        cur.copy(pinSheet = sheet.copy(customModelMode = true, error = null))
    }

    fun setPinSheetCustomModelText(value: String) = mutable.update { cur ->
        val sheet = cur.pinSheet ?: return@update cur
        cur.copy(pinSheet = sheet.copy(customModelText = value, error = null))
    }

    fun selectPinSheetEffort(effort: String) = mutable.update { cur ->
        val sheet = cur.pinSheet ?: return@update cur
        cur.copy(pinSheet = sheet.copy(effort = effort, error = null))
    }

    suspend fun loadModelsForPinSheet(option: PinnableSourceOption?) {
        if (option == null || option.providerId.isBlank()) return
        val providerId = option.providerId
        val staticOptions = option.models.map { m ->
            ModelBulkOption(m.id, m.name.takeIf { it.isNotBlank() && it != m.id }?.let { "$it (${m.id})" } ?: m.id)
        }
        val defaultFallback = option.defaultModel?.trim()?.takeIf(String::isNotBlank)
            ?.let { listOf(ModelBulkOption(it, it)) }.orEmpty()
        val fallback = staticOptions.ifEmpty { defaultFallback }
        if (option.isApi) {
            mutable.update { cur ->
                val sheet = cur.pinSheet ?: return@update cur
                if (sheet.providerId != providerId) cur
                else cur.copy(pinSheet = sheet.copy(listedModelsProvider = providerId, listedModels = fallback, loadingModels = false))
            }
            return
        }
        mutable.update { cur ->
            val sheet = cur.pinSheet ?: return@update cur
            if (sheet.providerId != providerId) cur
            else cur.copy(pinSheet = sheet.copy(listedModelsProvider = providerId, listedModels = fallback, loadingModels = true))
        }
        try {
            val loaded = api.providerModels(providerId)
            val options = loaded?.models.orEmpty().map { m ->
                ModelBulkOption(m.id, m.name.takeIf { it.isNotBlank() && it != m.id }?.let { "$it (${m.id})" } ?: m.id)
            }.ifEmpty { fallback }
            mutable.update { cur ->
                val sheet = cur.pinSheet ?: return@update cur
                if (sheet.providerId != providerId) cur
                else cur.copy(pinSheet = sheet.copy(listedModelsProvider = providerId, listedModels = options, loadingModels = false))
            }
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (_: Throwable) {
            mutable.update { cur ->
                val sheet = cur.pinSheet ?: return@update cur
                if (sheet.providerId != providerId) cur
                else cur.copy(pinSheet = sheet.copy(listedModelsProvider = providerId, listedModels = fallback, loadingModels = false))
            }
        }
    }

    suspend fun saveDirectionPin(): DirectionModelPinPutResponse? {
        val sheet = mutable.value.pinSheet ?: return null
        if (sheet.directionId.isBlank() || sheet.providerId.isBlank() || sheet.saving) return null
        mutable.update { cur ->
            cur.copy(pinSheet = cur.pinSheet?.copy(saving = true, error = null))
        }
        return try {
            val res = api.putDirectionModelPin(
                sheet.directionId,
                DirectionModelPinPutRequest(
                    provider = sheet.providerId,
                    model = sheet.effectiveModelInput.ifBlank { null },
                    effort = sheet.effort.ifBlank { null },
                ),
            )
            mutable.update { it.copy(pinSheet = null, preview = null) }
            loadAll()
            res
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (failure: Throwable) {
            mutable.update { cur ->
                cur.copy(pinSheet = cur.pinSheet?.copy(saving = false, error = failureReasonText(failure)))
            }
            null
        }
    }

    suspend fun clearDirectionPin(directionId: String): DirectionModelPinPutResponse? {
        if (directionId.isBlank() || mutable.value.unpinningDirectionId != null) return null
        mutable.update { it.copy(unpinningDirectionId = directionId, error = null) }
        return try {
            val res = api.deleteDirectionModelPin(directionId)
            mutable.update { it.copy(unpinningDirectionId = null, preview = null) }
            loadAll()
            res
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (failure: Throwable) {
            mutable.update { it.copy(unpinningDirectionId = null, error = failureReasonText(failure)) }
            null
        }
    }

    // ---- Reset Overrides ----

    suspend fun loadResetPreview() {
        mutable.update { it.copy(resetBusy = true, resetError = null) }
        try {
            val res = api.resetModelOverrides(
                ModelResetOverridesRequest(clearConversationPicks = true, clearRoutineOverrides = true, dryRun = true),
            )
            mutable.update {
                it.copy(
                    resetBusy = false,
                    resetPreview = res,
                    resetPicks = res.conversationPicks.isNotEmpty(),
                    resetRoutines = res.routineOverrides.isNotEmpty(),
                    resetError = null,
                )
            }
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (_: ModelConfigurationUnsupported) {
            mutable.update { it.copy(supported = false, resetBusy = false, resetPreview = null) }
        } catch (failure: Throwable) {
            mutable.update { it.copy(resetBusy = false, resetError = failureReasonText(failure)) }
        }
    }

    fun setResetPicks(enabled: Boolean) = mutable.update { it.copy(resetPicks = enabled) }
    fun setResetRoutines(enabled: Boolean) = mutable.update { it.copy(resetRoutines = enabled) }

    suspend fun applyResetOverrides(): ModelResetOverridesResponse? {
        val cur = mutable.value
        if (cur.resetBusy) return null
        mutable.update { it.copy(resetBusy = true, resetError = null) }
        return try {
            val res = api.resetModelOverrides(
                ModelResetOverridesRequest(
                    clearConversationPicks = cur.resetPicks,
                    clearRoutineOverrides = cur.resetRoutines,
                    dryRun = false,
                ),
            )
            mutable.update { it.copy(resetBusy = false, resetPreview = null, resetError = null) }
            loadAll()
            res
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (_: ModelConfigurationUnsupported) {
            mutable.update { it.copy(supported = false, resetBusy = false, resetPreview = null) }
            null
        } catch (failure: Throwable) {
            mutable.update { it.copy(resetBusy = false, resetError = failureReasonText(failure)) }
            null
        }
    }
}

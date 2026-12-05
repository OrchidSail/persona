package persona.feature.settings

import android.content.res.Resources
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.api.ModelBindingSummary
import persona.core.contracts.api.ModelBulkConversationChange
import persona.core.contracts.api.ModelBulkConversationsReport
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationUnsupported
import persona.core.contracts.api.ModelOverridesSummary
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelResetOverridesRequest
import persona.core.contracts.api.ModelResetOverridesResponse
import persona.core.contracts.api.ModelSwitchAllRequest
import persona.core.contracts.api.ModelSwitchAllResponse
import persona.core.designsystem.UiText
import persona.core.designsystem.failureReasonText

internal data class ModelBulkOption(
    val id: String,
    val label: String,
)

internal data class ModelSwitchAllUiState(
    val supported: Boolean? = null,
    val loadingOverrides: Boolean = false,
    val overrides: ModelOverridesSummary = ModelOverridesSummary(),
    val providerId: String = "",
    val modelId: String = "",
    val customModelMode: Boolean = false,
    val customModelText: String = "",
    val effort: String = "",
    val includeSubPurposes: Boolean = true,
    val includeTiers: Boolean = true,
    val includeTiersTouched: Boolean = false,
    val clearConversationPicks: Boolean = false,
    val clearRoutineOverrides: Boolean = false,
    val listedModelsProvider: String = "",
    val listedModels: List<ModelBulkOption> = emptyList(),
    val loadingModels: Boolean = false,
    val previewBusy: Boolean = false,
    val applyBusy: Boolean = false,
    val preview: ModelSwitchAllResponse? = null,
    val error: UiText? = null,
    val resetBusy: Boolean = false,
    val resetPreview: ModelResetOverridesResponse? = null,
    val resetPicks: Boolean = true,
    val resetRoutines: Boolean = true,
    val resetError: UiText? = null,
    /**
     * The master switch for the main and resident supervisor conversations. Off by default: switching a live
     * conversation can hand it over to a new launcher, a heavier step the person turns on themselves.
     */
    val switchConversations: Boolean = false,
    /** Conversations unticked in the preview, by [persona.core.contracts.api.ModelBulkConversationRef.key]. */
    val excludedConversations: Set<String> = emptySet(),
    /** The conversation switch an apply started, as it stands: each conversation's outcome and reason. */
    val conversationResult: ModelBulkConversationsReport? = null,
    val resultBusy: Boolean = false,
    val resultError: UiText? = null,
) {
    val effectiveModelInput: String
        get() = if (customModelMode) customModelText.trim() else modelId.trim()

    fun conversationIncluded(c: ModelBulkConversationChange): Boolean =
        c.selectable && c.ref.key !in excludedConversations

    /** The conversations the switch would move: one already on the target is not counted. */
    val switchableConversationCount: Int
        get() = if (preview?.conversationsSupported == true) preview.conversations.count { it.selectable } else 0

    /** The preview lists a conversation the switch could move: only then is the master switch offered. */
    val conversationSwitchOffered: Boolean
        get() = switchableConversationCount > 0

    val selectedConversationCount: Int
        get() = if (switchConversations) preview?.conversations.orEmpty().count(::conversationIncluded) else 0

    /** What a confirm would change: configuration, overrides and the ticked conversations. */
    val previewChangeCount: Int
        get() = (preview?.totalChangeCount ?: 0) + selectedConversationCount
}

/** next with each conversation's role and title from prev, and the batch it restores kept across polls. */
internal fun mergeConversationReport(prev: ModelBulkConversationsReport, next: ModelBulkConversationsReport): ModelBulkConversationsReport {
    val known = prev.conversations.associateBy { it.ref.key }
    return next.copy(
        restoreOf = next.restoreOf ?: prev.restoreOf,
        conversations = next.conversations.map { c ->
            val was = known[c.ref.key] ?: return@map c
            c.copy(role = c.role.ifBlank { was.role }, title = c.title.ifBlank { was.title })
        },
    )
}

internal fun selectableBulkProviders(providers: List<ModelProvider>): List<ModelProvider> =
    providers.filter { !it.hidden && it.kind != "plugin" }

internal fun formatBulkBinding(res: Resources, binding: ModelBindingSummary): String {
    val parts = listOfNotNull(
        binding.providerName?.takeIf(String::isNotBlank) ?: binding.provider?.takeIf(String::isNotBlank),
        binding.model?.takeIf(String::isNotBlank),
        binding.effort?.takeIf(String::isNotBlank)?.let { res.getString(R.string.settings_src_model_effort_summary, it) },
    )
    return if (parts.isEmpty()) res.getString(R.string.settings_model_bulk_model_default) else parts.joinToString(" · ")
}

internal class ModelSwitchAllModel(private val api: ModelConfiguration) {
    private val mutable = MutableStateFlow(ModelSwitchAllUiState())
    val state = mutable.asStateFlow()

    suspend fun loadOverrides() {
        mutable.update { it.copy(loadingOverrides = true) }
        try {
            val res = api.modelOverrides()
            if (res == null) {
                mutable.update { it.copy(supported = false, loadingOverrides = false) }
            } else {
                mutable.update { it.copy(supported = true, overrides = res, loadingOverrides = false) }
            }
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (_: ModelConfigurationUnsupported) {
            mutable.update { it.copy(supported = false, loadingOverrides = false) }
        } catch (_: Throwable) {
            mutable.update { it.copy(loadingOverrides = false) }
        }
    }

    fun syncDefaults(providers: List<ModelProvider>, hasActiveProfile: Boolean) {
        val selectable = selectableBulkProviders(providers)
        mutable.update { cur ->
            val nextProvider = if (cur.providerId.isNotBlank() && selectable.any { it.id == cur.providerId }) {
                cur.providerId
            } else {
                selectable.firstOrNull()?.id.orEmpty()
            }
            val nextTiers = if (cur.includeTiersTouched) cur.includeTiers else hasActiveProfile
            if (nextProvider == cur.providerId && nextTiers == cur.includeTiers) cur
            else cur.copy(
                providerId = nextProvider,
                includeTiers = nextTiers,
                modelId = if (nextProvider != cur.providerId) "" else cur.modelId,
                customModelMode = if (nextProvider != cur.providerId) false else cur.customModelMode,
                customModelText = if (nextProvider != cur.providerId) "" else cur.customModelText,
                effort = if (nextProvider != cur.providerId) "" else cur.effort,
            )
        }
    }

    suspend fun loadModelsForProvider(provider: ModelProvider?) {
        if (provider == null) return
        val fallback = provider.model?.trim()?.takeIf(String::isNotBlank)?.let { listOf(ModelBulkOption(it, it)) }.orEmpty()
        mutable.update { it.copy(listedModelsProvider = provider.id, listedModels = fallback, loadingModels = true) }
        try {
            val loaded = api.providerModels(provider.id)
            val options = loaded?.models.orEmpty().map { m ->
                ModelBulkOption(m.id, m.name.takeIf { it.isNotBlank() && it != m.id }?.let { "$it (${m.id})" } ?: m.id)
            }.ifEmpty { fallback }
            mutable.update { cur ->
                if (cur.providerId != provider.id) cur
                else cur.copy(listedModelsProvider = provider.id, listedModels = options, loadingModels = false)
            }
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (_: Throwable) {
            mutable.update { cur ->
                if (cur.providerId != provider.id) cur
                else cur.copy(listedModelsProvider = provider.id, listedModels = fallback, loadingModels = false)
            }
        }
    }

    fun selectProvider(id: String) = mutable.update {
        if (it.providerId == id) it
        else it.copy(providerId = id, modelId = "", customModelMode = false, customModelText = "", effort = "", preview = null, error = null)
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

    fun setClearConversationPicks(enabled: Boolean) = mutable.update {
        it.copy(clearConversationPicks = enabled, preview = null, error = null)
    }

    fun setClearRoutineOverrides(enabled: Boolean) = mutable.update {
        it.copy(clearRoutineOverrides = enabled, preview = null, error = null)
    }

    fun clearPreview() = mutable.update { it.copy(preview = null, error = null) }

    fun setConversationIncluded(c: ModelBulkConversationChange, included: Boolean) = mutable.update {
        it.copy(excludedConversations = if (included) it.excludedConversations - c.ref.key else it.excludedConversations + c.ref.key)
    }

    fun setSwitchConversations(enabled: Boolean) = mutable.update { it.copy(switchConversations = enabled) }

    fun dismissConversationResult() = mutable.update { it.copy(conversationResult = null, resultError = null) }

    private fun buildRequest(dryRun: Boolean): ModelSwitchAllRequest {
        val cur = mutable.value
        // Only a hub whose preview listed conversations is told about them: an older one rejects unknown fields.
        val conversations = !dryRun && cur.preview?.conversationsSupported == true && cur.switchConversations
        return ModelSwitchAllRequest(
            provider = cur.providerId,
            model = cur.effectiveModelInput.ifBlank { null },
            effort = cur.effort.ifBlank { null },
            includeSubPurposes = cur.includeSubPurposes,
            includeTiers = cur.includeTiers,
            clearConversationPicks = cur.clearConversationPicks,
            clearRoutineOverrides = cur.clearRoutineOverrides,
            dryRun = dryRun,
            includeConversations = conversations,
            excludeConversations = if (conversations) {
                cur.preview?.conversations.orEmpty().filter { it.ref.key in cur.excludedConversations }.map { it.ref }
            } else {
                emptyList()
            },
        )
    }

    suspend fun previewSwitch(): ModelSwitchAllResponse? {
        val cur = mutable.value
        if (cur.providerId.isBlank() || cur.previewBusy || cur.applyBusy) return null
        mutable.update { it.copy(previewBusy = true, error = null) }
        return try {
            val res = api.switchAllModels(buildRequest(dryRun = true))
            mutable.update { it.copy(preview = res, previewBusy = false, error = null, excludedConversations = emptySet(), switchConversations = false) }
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

    suspend fun applySwitch(): ModelSwitchAllResponse? {
        val cur = mutable.value
        if (cur.providerId.isBlank() || cur.applyBusy) return null
        mutable.update { it.copy(applyBusy = true, error = null) }
        return try {
            val res = api.switchAllModels(buildRequest(dryRun = false))
            val started = res.conversationBatchId?.takeIf(String::isNotBlank)?.let { batch ->
                ModelBulkConversationsReport(
                    batchId = batch,
                    settled = res.conversationsSettled,
                    conversations = res.conversations.filter { it.outcome != ModelBulkConversationChange.OUTCOME_UNCHANGED },
                )
            }
            mutable.update {
                it.copy(applyBusy = false, preview = null, error = null, conversationResult = started, resultError = null)
            }
            loadOverrides()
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

    /** Polls the started (or restoring) batch for where its conversations stand. */
    suspend fun refreshConversationResult() {
        val cur = mutable.value.conversationResult ?: return
        val batch = cur.batchId?.takeIf(String::isNotBlank) ?: return
        if (mutable.value.resultBusy) return
        mutable.update { it.copy(resultBusy = true, resultError = null) }
        try {
            val next = api.bulkConversationBatch(batch)
            mutable.update { it.copy(resultBusy = false, conversationResult = mergeConversationReport(cur, next)) }
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (failure: Throwable) {
            mutable.update { it.copy(resultBusy = false, resultError = failureReasonText(failure)) }
        }
    }

    /** Switches the batch's conversations back to what they ran before it; true once the restore started. */
    suspend fun restoreConversations(): Boolean {
        val cur = mutable.value.conversationResult ?: return false
        val batch = cur.batchId?.takeIf(String::isNotBlank) ?: return false
        if (mutable.value.resultBusy || cur.restoreOf != null) return false
        mutable.update { it.copy(resultBusy = true, resultError = null) }
        return try {
            val next = api.restoreBulkConversations(batch)
            mutable.update { it.copy(resultBusy = false, conversationResult = mergeConversationReport(cur, next)) }
            true
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (failure: Throwable) {
            mutable.update { it.copy(resultBusy = false, resultError = failureReasonText(failure)) }
            false
        }
    }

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
            loadOverrides()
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

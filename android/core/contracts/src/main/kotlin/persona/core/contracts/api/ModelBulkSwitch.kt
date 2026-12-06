@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts.api

import kotlinx.serialization.KeepGeneratedSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import persona.core.contracts.WireSerializer

object ModelSwitchMode {
    const val Smooth: String = "smooth"
    const val Immediate: String = "immediate"
    const val Balanced: String = "balanced"
}

object ModelSwitchGroupKind {
    const val Native: String = "native"
    const val Managed: String = "managed"
    const val Direct: String = "direct"
}

object ModelSwitchCapability {
    const val AllPurposes: String = "all_purposes"
    const val BackgroundOnly: String = "background_only"
    const val Conversation: String = "conversation"
}

object ModelSwitchBatchState {
    const val Running: String = "running"
    const val Completed: String = "completed"
    const val Partial: String = "partial"
    const val Failed: String = "failed"
}

object ModelSwitchBatchItemState {
    const val Pending: String = "pending"
    const val Running: String = "running"
    const val HandedOff: String = "handed_off"
    const val DeferredBusy: String = "deferred_busy"
    const val Failed: String = "failed"
    const val Skipped: String = "skipped"
}

object DirectionPinHandoffState {
    const val None: String = "none"
    const val Started: String = "started"
    const val DeferredBusy: String = "deferred_busy"
}

@KeepGeneratedSerializer
@Serializable(with = ModelBindingSummarySerializer::class)
data class ModelBindingSummary(
    @SerialName("provider") val provider: String? = null,
    @SerialName("provider_name") val providerName: String? = null,
    @SerialName("model") val model: String? = null,
    @SerialName("effort") val effort: String? = null,
)

@KeepGeneratedSerializer
@Serializable(with = ModelSwitchModelOptionSerializer::class)
data class ModelSwitchModelOption(
    @SerialName("id") val id: String = "",
    @SerialName("name") val name: String = "",
)

@KeepGeneratedSerializer
@Serializable(with = ModelSwitchQuotaWindowSerializer::class)
data class ModelSwitchQuotaWindow(
    @SerialName("label") val label: String = "",
    @SerialName("window_minutes") val windowMinutes: Int = 0,
    @SerialName("used_percent") val usedPercent: Double = 0.0,
    @SerialName("remaining_percent") val remainingPercent: Double = 0.0,
    @SerialName("resets_at") val resetsAt: String? = null,
    @SerialName("model") val model: String? = null,
)

@KeepGeneratedSerializer
@Serializable(with = ModelSwitchHealthSerializer::class)
data class ModelSwitchHealth(
    @SerialName("state") val state: String? = null,
    @SerialName("kind") val kind: String? = null,
    @SerialName("error") val error: String? = null,
    @SerialName("checked_at") val checkedAt: String? = null,
    @SerialName("resets_at") val resetsAt: String? = null,
    @SerialName("stale") val stale: Boolean = false,
)

@KeepGeneratedSerializer
@Serializable(with = ModelSwitchMachineEntrySerializer::class)
data class ModelSwitchMachineEntry(
    @SerialName("machine_id") val machineId: String = "",
    @SerialName("machine_name") val machineName: String = "",
    @SerialName("online") val online: Boolean = false,
    @SerialName("health") val health: ModelSwitchHealth = ModelSwitchHealth(),
)

@KeepGeneratedSerializer
@Serializable(with = ModelSwitchExtensionSyncSerializer::class)
data class ModelSwitchExtensionSync(
    @SerialName("extension_id") val extensionId: String? = null,
    @SerialName("mode") val mode: String? = null,
    @SerialName("health_state") val healthState: String? = null,
    @SerialName("degraded_reason") val degradedReason: String? = null,
    @SerialName("last_synced_at") val lastSyncedAt: String? = null,
)

@KeepGeneratedSerializer
@Serializable(with = ModelSwitchRuntimeEntrySerializer::class)
data class ModelSwitchRuntimeEntry(
    @SerialName("provider_id") val providerId: String = "",
    @SerialName("runtime") val runtime: String? = null,
    @SerialName("api") val api: String? = null,
    @SerialName("label") val label: String = "",
    @SerialName("default_model") val defaultModel: String? = null,
    @SerialName("models") val models: List<ModelSwitchModelOption> = emptyList(),
    @SerialName("capability") val capability: String = ModelSwitchCapability.AllPurposes,
    @SerialName("health") val health: ModelSwitchHealth = ModelSwitchHealth(),
    @SerialName("selectable") val selectable: Boolean = true,
    @SerialName("disabled_reason") val disabledReason: String? = null,
    @SerialName("supports_pin") val supportsPin: Boolean = false,
)

@KeepGeneratedSerializer
@Serializable(with = ModelSwitchSourceSerializer::class)
data class ModelSwitchSource(
    @SerialName("id") val id: String = "",
    @SerialName("group") val group: String = "",
    @SerialName("provider_id") val providerId: String = "",
    @SerialName("channel_name") val channelName: String? = null,
    @SerialName("label") val label: String = "",
    @SerialName("subtitle") val subtitle: String? = null,
    @SerialName("runtime") val runtime: String? = null,
    @SerialName("api") val api: String? = null,
    @SerialName("default_model") val defaultModel: String? = null,
    @SerialName("models") val models: List<ModelSwitchModelOption> = emptyList(),
    @SerialName("capability") val capability: String = ModelSwitchCapability.AllPurposes,
    @SerialName("health") val health: ModelSwitchHealth = ModelSwitchHealth(),
    @SerialName("quota_windows") val quotaWindows: List<ModelSwitchQuotaWindow> = emptyList(),
    @SerialName("quota_stale") val quotaStale: Boolean = false,
    @SerialName("has_window_quota") val hasWindowQuota: Boolean = false,
    @SerialName("machines") val machines: List<ModelSwitchMachineEntry> = emptyList(),
    @SerialName("extension_sync") val extensionSync: ModelSwitchExtensionSync? = null,
    @SerialName("entries") val entries: List<ModelSwitchRuntimeEntry> = emptyList(),
    @SerialName("selectable") val selectable: Boolean = true,
    @SerialName("disabled_reason") val disabledReason: String? = null,
    @SerialName("supports_pin") val supportsPin: Boolean = false,
    @SerialName("current_default") val currentDefault: Boolean = false,
)

@KeepGeneratedSerializer
@Serializable(with = ModelSwitchSourceGroupSerializer::class)
data class ModelSwitchSourceGroup(
    @SerialName("kind") val kind: String = "",
    @SerialName("label") val label: String = "",
    @SerialName("hint") val hint: String = "",
    @SerialName("sources") val sources: List<ModelSwitchSource> = emptyList(),
)

@KeepGeneratedSerializer
@Serializable(with = DirectionModelPinViewSerializer::class)
data class DirectionModelPinView(
    @SerialName("direction_id") val directionId: String = "",
    @SerialName("machine_id") val machineId: String? = null,
    @SerialName("name") val name: String = "",
    @SerialName("project") val project: String? = null,
    @SerialName("pinned") val pinned: Boolean = false,
    @SerialName("pin") val pin: ModelBindingSummary? = null,
    @SerialName("current") val current: ModelBindingSummary = ModelBindingSummary(),
    @SerialName("updated_at") val updatedAt: String? = null,
)

@KeepGeneratedSerializer
@Serializable(with = ModelSwitchSourcesResponseSerializer::class)
data class ModelSwitchSourcesResponse(
    @SerialName("groups") val groups: List<ModelSwitchSourceGroup> = emptyList(),
    @SerialName("active_profile_id") val activeProfileId: String? = null,
    @SerialName("active_profile_name") val activeProfileName: String? = null,
    @SerialName("balanced_active") val balancedActive: Boolean = false,
    @SerialName("balanced_sources") val balancedSources: List<String> = emptyList(),
    @SerialName("direction_pins") val directionPins: List<DirectionModelPinView> = emptyList(),
)

@KeepGeneratedSerializer
@Serializable(with = DirectionModelPinsResponseSerializer::class)
data class DirectionModelPinsResponse(
    @SerialName("directions") val directions: List<DirectionModelPinView> = emptyList(),
)

data class DirectionModelPinPutRequest(
    val provider: String,
    val model: String? = null,
    val effort: String? = null,
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("provider", provider.trim())
        model?.trim()?.takeIf(String::isNotEmpty)?.let { put("model", it) }
        effort?.trim()?.takeIf(String::isNotEmpty)?.let { put("effort", it) }
    }
}

@KeepGeneratedSerializer
@Serializable(with = DirectionModelPinPutResponseSerializer::class)
data class DirectionModelPinPutResponse(
    @SerialName("direction") val direction: DirectionModelPinView = DirectionModelPinView(),
    @SerialName("handoff_state") val handoffState: String? = null,
    @SerialName("operation_id") val operationId: String? = null,
)

data class DirectionModelPinUpdate(
    val directionId: String,
    val clear: Boolean = false,
    val provider: String? = null,
    val model: String? = null,
    val effort: String? = null,
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("direction_id", directionId.trim())
        if (clear) put("clear", true)
        provider?.trim()?.takeIf(String::isNotEmpty)?.let { put("provider", it) }
        model?.trim()?.takeIf(String::isNotEmpty)?.let { put("model", it) }
        effort?.trim()?.takeIf(String::isNotEmpty)?.let { put("effort", it) }
    }
}

@KeepGeneratedSerializer
@Serializable(with = PinnedDirectionSkippedSerializer::class)
data class PinnedDirectionSkipped(
    @SerialName("direction_id") val directionId: String = "",
    @SerialName("name") val name: String = "",
    @SerialName("pin") val pin: ModelBindingSummary = ModelBindingSummary(),
)

data class ModelSwitchTarget(
    val provider: String,
    val model: String? = null,
    val effort: String? = null,
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("provider", provider.trim())
        model?.trim()?.takeIf(String::isNotEmpty)?.let { put("model", it) }
        effort?.trim()?.takeIf(String::isNotEmpty)?.let { put("effort", it) }
    }
}

data class ModelSwitchAllRequest(
    val provider: String = "",
    val model: String? = null,
    val effort: String? = null,
    val includeSubPurposes: Boolean = true,
    val includeTiers: Boolean = true,
    val clearConversationPicks: Boolean = false,
    val clearRoutineOverrides: Boolean = false,
    val dryRun: Boolean = true,
    val mode: String? = null,
    val sources: List<ModelSwitchTarget> = emptyList(),
    val directionPinUpdates: List<DirectionModelPinUpdate> = emptyList(),
) {
    fun toJson(): JsonObject = buildJsonObject {
        mode?.trim()?.takeIf(String::isNotEmpty)?.let { put("mode", it) }
        provider.trim().takeIf(String::isNotEmpty)?.let { put("provider", it) }
        model?.trim()?.takeIf(String::isNotEmpty)?.let { put("model", it) }
        effort?.trim()?.takeIf(String::isNotEmpty)?.let { put("effort", it) }
        if (sources.isNotEmpty()) {
            put("sources", JsonArray(sources.map(ModelSwitchTarget::toJson)))
        }
        put("include_sub_purposes", includeSubPurposes)
        put("include_tiers", includeTiers)
        put("clear_conversation_picks", clearConversationPicks)
        put("clear_routine_overrides", clearRoutineOverrides)
        put("dry_run", dryRun)
        if (directionPinUpdates.isNotEmpty()) {
            put("direction_pin_updates", JsonArray(directionPinUpdates.map(DirectionModelPinUpdate::toJson)))
        }
    }
}

@KeepGeneratedSerializer
@Serializable(with = ModelBulkPurposeChangeSerializer::class)
data class ModelBulkPurposeChange(
    @SerialName("purpose_id") val purposeId: String = "",
    @SerialName("name") val name: String = "",
    @SerialName("sub_purpose") val subPurpose: Boolean = false,
    @SerialName("before") val before: ModelBindingSummary = ModelBindingSummary(),
    @SerialName("after") val after: ModelBindingSummary = ModelBindingSummary(),
)

@KeepGeneratedSerializer
@Serializable(with = ModelBulkTierChangeSerializer::class)
data class ModelBulkTierChange(
    @SerialName("tier") val tier: String = "",
    @SerialName("before") val before: ModelBindingSummary = ModelBindingSummary(),
    @SerialName("after") val after: ModelBindingSummary = ModelBindingSummary(),
    @SerialName("after_candidates") val afterCandidates: List<ModelBindingSummary> = emptyList(),
    @SerialName("candidate_policy") val candidatePolicy: String? = null,
    @SerialName("balanced") val balanced: Boolean = false,
)

@KeepGeneratedSerializer
@Serializable(with = ModelBulkSkippedItemSerializer::class)
data class ModelBulkSkippedItem(
    @SerialName("purpose_id") val purposeId: String? = null,
    @SerialName("tier") val tier: String? = null,
    @SerialName("name") val name: String = "",
    @SerialName("sub_purpose") val subPurpose: Boolean = false,
    @SerialName("code") val code: String = "",
    @SerialName("reason") val reason: String = "",
)

@KeepGeneratedSerializer
@Serializable(with = ModelConversationPickOverrideSerializer::class)
data class ModelConversationPickOverride(
    @SerialName("session_id") val sessionId: String = "",
    @SerialName("machine_id") val machineId: String? = null,
    @SerialName("title") val title: String = "",
    @SerialName("current") val current: ModelBindingSummary = ModelBindingSummary(),
    @SerialName("logical") val logical: Boolean = false,
    /** "main", "supervisor", "background", or null for any other conversation. */
    @SerialName("role") val role: String? = null,
    /** How it came to have its own model: app, start, tier, switch, chat, last_good; null when not recorded. */
    @SerialName("source") val source: String? = null,
    /** RFC 3339; null for a pick saved before the hub recorded it. */
    @SerialName("picked_at") val pickedAt: String? = null,
    /** Following the defaults moves it to another launcher of the same kind of agent at its next turn. */
    @SerialName("launcher_change") val launcherChange: Boolean = false,
    /** The defaults run another kind of agent: its next message hands it off there, with no model of its own. */
    @SerialName("other_engine") val otherEngine: Boolean = false,
)

@KeepGeneratedSerializer
@Serializable(with = ModelSwitchAutoHandoffItemSerializer::class)
data class ModelSwitchAutoHandoffItem(
    @SerialName("session_id") val sessionId: String = "",
    @SerialName("machine_id") val machineId: String? = null,
    @SerialName("title") val title: String = "",
    @SerialName("role") val role: String? = null,
    @SerialName("current") val current: ModelBindingSummary = ModelBindingSummary(),
    @SerialName("target") val target: ModelBindingSummary = ModelBindingSummary(),
    @SerialName("other_engine") val otherEngine: Boolean = false,
    @SerialName("had_lock") val hadLock: Boolean = false,
    @SerialName("immediate") val immediate: Boolean = false,
    @SerialName("busy") val busy: Boolean = false,
)

@KeepGeneratedSerializer
@Serializable(with = ModelRoutineOverrideSerializer::class)
data class ModelRoutineOverride(
    @SerialName("task_id") val taskId: String = "",
    @SerialName("title") val title: String = "",
    @SerialName("current") val current: ModelBindingSummary = ModelBindingSummary(),
)

@KeepGeneratedSerializer
@Serializable(with = ModelOverridesSummarySerializer::class)
data class ModelOverridesSummary(
    @SerialName("conversation_picks") val conversationPicks: List<ModelConversationPickOverride> = emptyList(),
    @SerialName("routine_overrides") val routineOverrides: List<ModelRoutineOverride> = emptyList(),
) {
    val totalCount: Int get() = conversationPicks.size + routineOverrides.size
}

@KeepGeneratedSerializer
@Serializable(with = ModelSwitchBatchItemSerializer::class)
data class ModelSwitchBatchItem(
    @SerialName("session_id") val sessionId: String = "",
    @SerialName("machine_id") val machineId: String? = null,
    @SerialName("title") val title: String = "",
    @SerialName("role") val role: String? = null,
    @SerialName("state") val state: String = ModelSwitchBatchItemState.Pending,
    @SerialName("operation_id") val operationId: String? = null,
    @SerialName("error") val error: String? = null,
    @SerialName("fallback") val fallback: String? = null,
    @SerialName("updated_at") val updatedAt: String? = null,
)

@KeepGeneratedSerializer
@Serializable(with = ModelSwitchBatchStatusSerializer::class)
data class ModelSwitchBatchStatus(
    @SerialName("batch_id") val batchId: String = "",
    @SerialName("mode") val mode: String = "",
    @SerialName("state") val state: String = "",
    @SerialName("target") val target: ModelBindingSummary = ModelBindingSummary(),
    @SerialName("total") val total: Int = 0,
    @SerialName("done") val done: Int = 0,
    @SerialName("deferred_busy") val deferredBusy: Int = 0,
    @SerialName("failed") val failed: Int = 0,
    @SerialName("items") val items: List<ModelSwitchBatchItem> = emptyList(),
    @SerialName("created_at") val createdAt: String? = null,
    @SerialName("updated_at") val updatedAt: String? = null,
    @SerialName("completed_at") val completedAt: String? = null,
)

@KeepGeneratedSerializer
@Serializable(with = ModelSwitchAllResponseSerializer::class)
data class ModelSwitchAllResponse(
    @SerialName("mode") val mode: String? = null,
    @SerialName("dry_run") val dryRun: Boolean = true,
    @SerialName("applied") val applied: Boolean = false,
    @SerialName("target") val target: ModelBindingSummary = ModelBindingSummary(),
    @SerialName("targets") val targets: List<ModelBindingSummary> = emptyList(),
    @SerialName("active_profile_id") val activeProfileId: String? = null,
    @SerialName("active_profile_name") val activeProfileName: String? = null,
    @SerialName("will_create_profile") val willCreateProfile: Boolean = false,
    @SerialName("created_profile_id") val createdProfileId: String? = null,
    @SerialName("purposes") val purposes: List<ModelBulkPurposeChange> = emptyList(),
    @SerialName("tiers") val tiers: List<ModelBulkTierChange> = emptyList(),
    @SerialName("skipped") val skipped: List<ModelBulkSkippedItem> = emptyList(),
    @SerialName("conversation_picks") val conversationPicks: List<ModelConversationPickOverride> = emptyList(),
    @SerialName("auto_handoffs") val autoHandoffs: List<ModelSwitchAutoHandoffItem> = emptyList(),
    @SerialName("pinned_directions_skipped") val pinnedDirectionsSkipped: List<PinnedDirectionSkipped> = emptyList(),
    @SerialName("routine_overrides") val routineOverrides: List<ModelRoutineOverride> = emptyList(),
    @SerialName("batch_id") val batchId: String? = null,
    @SerialName("batch") val batch: ModelSwitchBatchStatus? = null,
    @SerialName("rollback_available") val rollbackAvailable: Boolean = false,
    @SerialName("rollback_id") val rollbackId: String? = null,
) {
    val totalChangeCount: Int
        get() = purposes.size +
            tiers.size +
            (if (willCreateProfile) 1 else 0) +
            conversationPicks.size +
            routineOverrides.size +
            (if (mode == ModelSwitchMode.Immediate) autoHandoffs.size else 0)
}

data class ModelResetOverridesRequest(
    val clearConversationPicks: Boolean = true,
    val clearRoutineOverrides: Boolean = true,
    val dryRun: Boolean = true,
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("clear_conversation_picks", clearConversationPicks)
        put("clear_routine_overrides", clearRoutineOverrides)
        put("dry_run", dryRun)
    }
}

@KeepGeneratedSerializer
@Serializable(with = ModelResetOverridesResponseSerializer::class)
data class ModelResetOverridesResponse(
    @SerialName("dry_run") val dryRun: Boolean = true,
    @SerialName("applied") val applied: Boolean = false,
    @SerialName("conversation_picks") val conversationPicks: List<ModelConversationPickOverride> = emptyList(),
    @SerialName("routine_overrides") val routineOverrides: List<ModelRoutineOverride> = emptyList(),
)

object ModelBindingSummarySerializer : WireSerializer<ModelBindingSummary>(ModelBindingSummary.generatedSerializer())
object ModelSwitchModelOptionSerializer : WireSerializer<ModelSwitchModelOption>(ModelSwitchModelOption.generatedSerializer())
object ModelSwitchQuotaWindowSerializer : WireSerializer<ModelSwitchQuotaWindow>(ModelSwitchQuotaWindow.generatedSerializer())
object ModelSwitchHealthSerializer : WireSerializer<ModelSwitchHealth>(ModelSwitchHealth.generatedSerializer())
object ModelSwitchMachineEntrySerializer : WireSerializer<ModelSwitchMachineEntry>(ModelSwitchMachineEntry.generatedSerializer())
object ModelSwitchExtensionSyncSerializer : WireSerializer<ModelSwitchExtensionSync>(ModelSwitchExtensionSync.generatedSerializer())
object ModelSwitchRuntimeEntrySerializer : WireSerializer<ModelSwitchRuntimeEntry>(ModelSwitchRuntimeEntry.generatedSerializer())
object ModelSwitchSourceSerializer : WireSerializer<ModelSwitchSource>(ModelSwitchSource.generatedSerializer())
object ModelSwitchSourceGroupSerializer : WireSerializer<ModelSwitchSourceGroup>(ModelSwitchSourceGroup.generatedSerializer())
object DirectionModelPinViewSerializer : WireSerializer<DirectionModelPinView>(DirectionModelPinView.generatedSerializer())
object ModelSwitchSourcesResponseSerializer : WireSerializer<ModelSwitchSourcesResponse>(ModelSwitchSourcesResponse.generatedSerializer())
object DirectionModelPinsResponseSerializer : WireSerializer<DirectionModelPinsResponse>(DirectionModelPinsResponse.generatedSerializer())
object DirectionModelPinPutResponseSerializer : WireSerializer<DirectionModelPinPutResponse>(DirectionModelPinPutResponse.generatedSerializer())
object PinnedDirectionSkippedSerializer : WireSerializer<PinnedDirectionSkipped>(PinnedDirectionSkipped.generatedSerializer())
object ModelBulkPurposeChangeSerializer : WireSerializer<ModelBulkPurposeChange>(ModelBulkPurposeChange.generatedSerializer())
object ModelBulkTierChangeSerializer : WireSerializer<ModelBulkTierChange>(ModelBulkTierChange.generatedSerializer())
object ModelBulkSkippedItemSerializer : WireSerializer<ModelBulkSkippedItem>(ModelBulkSkippedItem.generatedSerializer())
object ModelConversationPickOverrideSerializer : WireSerializer<ModelConversationPickOverride>(ModelConversationPickOverride.generatedSerializer())
object ModelSwitchAutoHandoffItemSerializer : WireSerializer<ModelSwitchAutoHandoffItem>(ModelSwitchAutoHandoffItem.generatedSerializer())
object ModelRoutineOverrideSerializer : WireSerializer<ModelRoutineOverride>(ModelRoutineOverride.generatedSerializer())
object ModelOverridesSummarySerializer : WireSerializer<ModelOverridesSummary>(ModelOverridesSummary.generatedSerializer())
object ModelSwitchBatchItemSerializer : WireSerializer<ModelSwitchBatchItem>(ModelSwitchBatchItem.generatedSerializer())
object ModelSwitchBatchStatusSerializer : WireSerializer<ModelSwitchBatchStatus>(ModelSwitchBatchStatus.generatedSerializer())
object ModelSwitchAllResponseSerializer : WireSerializer<ModelSwitchAllResponse>(ModelSwitchAllResponse.generatedSerializer())
object ModelResetOverridesResponseSerializer : WireSerializer<ModelResetOverridesResponse>(ModelResetOverridesResponse.generatedSerializer())

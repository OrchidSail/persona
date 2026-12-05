@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts.api

import kotlinx.serialization.KeepGeneratedSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.addJsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import persona.core.contracts.WireSerializer

@KeepGeneratedSerializer
@Serializable(with = ModelBindingSummarySerializer::class)
data class ModelBindingSummary(
    @SerialName("provider") val provider: String? = null,
    @SerialName("provider_name") val providerName: String? = null,
    @SerialName("model") val model: String? = null,
    @SerialName("effort") val effort: String? = null,
)

data class ModelSwitchAllRequest(
    val provider: String,
    val model: String? = null,
    val effort: String? = null,
    val includeSubPurposes: Boolean = true,
    val includeTiers: Boolean = true,
    val clearConversationPicks: Boolean = false,
    val clearRoutineOverrides: Boolean = false,
    val dryRun: Boolean = true,
    /**
     * Also switch the main and resident supervisor conversations. Send it only to a hub whose preview said
     * [ModelSwitchAllResponse.conversationsSupported]: an older hub rejects unknown fields.
     */
    val includeConversations: Boolean = false,
    /** Conversations the person unticked in the preview; listed, not switched. */
    val excludeConversations: List<ModelBulkConversationRef> = emptyList(),
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("provider", provider)
        model?.trim()?.takeIf(String::isNotEmpty)?.let { put("model", it) }
        effort?.trim()?.takeIf(String::isNotEmpty)?.let { put("effort", it) }
        put("include_sub_purposes", includeSubPurposes)
        put("include_tiers", includeTiers)
        put("clear_conversation_picks", clearConversationPicks)
        put("clear_routine_overrides", clearRoutineOverrides)
        put("dry_run", dryRun)
        if (includeConversations) put("include_conversations", true)
        if (excludeConversations.isNotEmpty()) {
            putJsonArray("exclude_conversations") {
                excludeConversations.forEach { ref ->
                    addJsonObject {
                        put("machine_id", ref.machineId)
                        put("session_id", ref.sessionId)
                    }
                }
            }
        }
    }
}

/** One conversation by its machine and session. */
@KeepGeneratedSerializer
@Serializable(with = ModelBulkConversationRefSerializer::class)
data class ModelBulkConversationRef(
    @SerialName("machine_id") val machineId: String = "",
    @SerialName("session_id") val sessionId: String = "",
) {
    val key: String get() = "$machineId\u0000$sessionId"
}

/**
 * The main conversation or a resident direction's supervisor in a bulk switch: what it runs on, what it would run
 * on, how it switches ([level]: live, resume or handoff) and where it stands ([outcome], with [reason] when refused).
 */
@KeepGeneratedSerializer
@Serializable(with = ModelBulkConversationChangeSerializer::class)
data class ModelBulkConversationChange(
    @SerialName("machine_id") val machineId: String = "",
    @SerialName("session_id") val sessionId: String = "",
    @SerialName("role") val role: String = "",
    @SerialName("title") val title: String = "",
    @SerialName("before") val before: ModelBindingSummary = ModelBindingSummary(),
    @SerialName("after") val after: ModelBindingSummary = ModelBindingSummary(),
    @SerialName("launcher_change") val launcherChange: Boolean = false,
    @SerialName("level") val level: String? = null,
    @SerialName("outcome") val outcome: String = "",
    @SerialName("phase") val phase: String? = null,
    @SerialName("reason") val reason: String? = null,
) {
    val ref: ModelBulkConversationRef get() = ModelBulkConversationRef(machineId, sessionId)
    val isMain: Boolean get() = role == ROLE_MAIN

    /** The preview would switch it, so the person may untick it. */
    val selectable: Boolean get() = outcome == OUTCOME_READY || outcome == OUTCOME_QUEUED || outcome == OUTCOME_EXCLUDED
    val failed: Boolean get() = outcome == OUTCOME_REFUSED || outcome == OUTCOME_SKIPPED

    companion object {
        const val ROLE_MAIN = "main"
        const val ROLE_SUPERVISOR = "supervisor"
        const val OUTCOME_READY = "ready"
        const val OUTCOME_QUEUED = "queued"
        const val OUTCOME_SWITCHING = "switching"
        const val OUTCOME_SWITCHED = "switched"
        const val OUTCOME_REFUSED = "refused"
        const val OUTCOME_UNCHANGED = "unchanged"
        const val OUTCOME_EXCLUDED = "excluded"
        const val OUTCOME_SKIPPED = "skipped"
        const val LEVEL_LIVE = "live"
        const val LEVEL_RESUME = "resume"
        const val LEVEL_HANDOFF = "handoff"
    }
}

/** A conversation switch batch of a bulk switch: its status, or the restore that switches it back. */
@KeepGeneratedSerializer
@Serializable(with = ModelBulkConversationsReportSerializer::class)
data class ModelBulkConversationsReport(
    @SerialName("batch_id") val batchId: String? = null,
    @SerialName("restore_of") val restoreOf: String? = null,
    @SerialName("settled") val settled: Boolean = false,
    @SerialName("conversations") val conversations: List<ModelBulkConversationChange> = emptyList(),
)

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
@Serializable(with = ModelSwitchAllResponseSerializer::class)
data class ModelSwitchAllResponse(
    @SerialName("dry_run") val dryRun: Boolean = true,
    @SerialName("applied") val applied: Boolean = false,
    @SerialName("target") val target: ModelBindingSummary = ModelBindingSummary(),
    @SerialName("active_profile_id") val activeProfileId: String? = null,
    @SerialName("active_profile_name") val activeProfileName: String? = null,
    @SerialName("purposes") val purposes: List<ModelBulkPurposeChange> = emptyList(),
    @SerialName("tiers") val tiers: List<ModelBulkTierChange> = emptyList(),
    @SerialName("skipped") val skipped: List<ModelBulkSkippedItem> = emptyList(),
    @SerialName("conversation_picks") val conversationPicks: List<ModelConversationPickOverride> = emptyList(),
    @SerialName("routine_overrides") val routineOverrides: List<ModelRoutineOverride> = emptyList(),
    @SerialName("rollback_available") val rollbackAvailable: Boolean = false,
    @SerialName("rollback_id") val rollbackId: String? = null,
    /** False from an older hub, which neither lists nor switches conversations. */
    @SerialName("conversations_supported") val conversationsSupported: Boolean = false,
    @SerialName("conversations") val conversations: List<ModelBulkConversationChange> = emptyList(),
    @SerialName("active_agents") val activeAgents: Int = 0,
    @SerialName("conversation_batch_id") val conversationBatchId: String? = null,
    @SerialName("conversations_settled") val conversationsSettled: Boolean = false,
) {
    val totalChangeCount: Int
        get() = purposes.size + tiers.size + conversationPicks.size + routineOverrides.size

    val selectableConversations: List<ModelBulkConversationChange>
        get() = conversations.filter { it.selectable }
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
object ModelBulkPurposeChangeSerializer : WireSerializer<ModelBulkPurposeChange>(ModelBulkPurposeChange.generatedSerializer())
object ModelBulkTierChangeSerializer : WireSerializer<ModelBulkTierChange>(ModelBulkTierChange.generatedSerializer())
object ModelBulkSkippedItemSerializer : WireSerializer<ModelBulkSkippedItem>(ModelBulkSkippedItem.generatedSerializer())
object ModelConversationPickOverrideSerializer : WireSerializer<ModelConversationPickOverride>(ModelConversationPickOverride.generatedSerializer())
object ModelRoutineOverrideSerializer : WireSerializer<ModelRoutineOverride>(ModelRoutineOverride.generatedSerializer())
object ModelOverridesSummarySerializer : WireSerializer<ModelOverridesSummary>(ModelOverridesSummary.generatedSerializer())
object ModelSwitchAllResponseSerializer : WireSerializer<ModelSwitchAllResponse>(ModelSwitchAllResponse.generatedSerializer())
object ModelBulkConversationRefSerializer : WireSerializer<ModelBulkConversationRef>(ModelBulkConversationRef.generatedSerializer())
object ModelBulkConversationChangeSerializer : WireSerializer<ModelBulkConversationChange>(ModelBulkConversationChange.generatedSerializer())
object ModelBulkConversationsReportSerializer : WireSerializer<ModelBulkConversationsReport>(ModelBulkConversationsReport.generatedSerializer())
object ModelResetOverridesResponseSerializer : WireSerializer<ModelResetOverridesResponse>(ModelResetOverridesResponse.generatedSerializer())

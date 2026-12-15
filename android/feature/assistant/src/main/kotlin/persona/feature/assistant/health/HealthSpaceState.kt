package persona.feature.assistant.health

import persona.core.contracts.Session
import persona.core.contracts.api.HealthDeviceWorkout
import persona.core.contracts.api.HealthIntakeDraft
import persona.core.contracts.api.HealthIntakeEntry
import persona.core.contracts.api.HealthIntakeKind
import persona.core.contracts.api.HealthIntakeSnapshot
import persona.core.contracts.api.HealthItemId
import persona.core.contracts.api.HealthItemKind
import persona.core.contracts.api.HealthItemsState
import persona.core.contracts.api.HealthMemoryEntry
import persona.core.contracts.api.HealthReport
import persona.core.contracts.api.HealthTrendsSnapshot

/** Scope identity for all remote Health requests: switching either hub or assistant manager resets all remote state. */
data class HealthSpaceScope(
    val hubId: String = "",
    val managerId: String? = null,
)

/** One toggleable + reorderable row inside the Health items editor dialog. */
data class HealthItemsEditorRow(
    val id: HealthItemId,
    val enabled: Boolean,
)

/** Undo payload fenced to the [scopeGeneration] that recorded it so cross-manager/cross-hub undos never fire. */
data class HealthIntakeUndoAction(
    val scopeGeneration: Long,
    val entry: HealthIntakeEntry,
)

/** Retry payload preserving the caller UUID and fenced to [scopeGeneration]. */
data class HealthIntakeRetryAction(
    val scopeGeneration: Long,
    val draft: HealthIntakeDraft,
)

enum class HealthFeedbackTone { Success, Info, Error }

enum class HealthFeedbackKind {
    WATER_LOGGED,
    PROTEIN_LOGGED,
    INTAKE_UNDONE,
    INTAKE_LOG_FAILED,
    INTAKE_UNDO_FAILED,
    REPORT_DELETED,
    REPORT_UPLOAD_FAILED,
    REPORT_TOO_LARGE,
    WORKOUT_SUBMITTED,
    WORKOUT_SUBMIT_FAILED,
    WORKOUT_TOO_SHORT,
    MEMORY_DELETED,
    MEMORY_DELETE_FAILED,
}

data class HealthFeedback(
    val tone: HealthFeedbackTone,
    val kind: HealthFeedbackKind,
    val amount: Double? = null,
    val detail: String? = null,
    val undo: HealthIntakeUndoAction? = null,
    val retry: HealthIntakeRetryAction? = null,
)

/** Immutable state snapshot rendered by the Android Health space UI. */
data class HealthSpaceState(
    val scope: HealthSpaceScope = HealthSpaceScope(),
    val scopeGeneration: Long = 0L,
    val offline: Boolean = false,
    val machineId: String? = null,
    val chats: List<Session>? = null,

    val itemsFeatureEnabled: Boolean = false,
    val strengthFeatureEnabled: Boolean = false,
    val itemsSupported: Boolean = true,
    val itemsLoading: Boolean = false,
    val itemsState: HealthItemsState? = null,
    val itemsError: String? = null,

    val intakeFeatureEnabled: Boolean = false,
    val intakeSupported: Boolean = true,
    val intakeLoading: Boolean = false,
    val intake: HealthIntakeSnapshot? = null,
    val intakeError: String? = null,
    val intakeBusy: Boolean = false,

    val reportsSupported: Boolean = true,
    val reportsOutdated: Boolean = false,
    val reportsLoading: Boolean = false,
    val reports: List<HealthReport>? = null,
    val reportsError: String? = null,
    val uploadingReport: Boolean = false,
    val openReport: HealthReport? = null,
    val openReportRecord: String? = null,
    val openReportLoading: Boolean = false,
    val openReportError: String? = null,
    val deletingReport: Boolean = false,

    val submittingWorkoutId: String? = null,
    val submittedWorkoutIds: Set<String> = emptySet(),

    val trendsLoading: Boolean = false,
    val trendsDays: Int = 7,
    val trends: HealthTrendsSnapshot? = null,

    val memorySupported: Boolean = true,
    val memoryLoading: Boolean = false,
    val memory: List<HealthMemoryEntry>? = null,
    val memoryError: String? = null,
    val openMemory: HealthMemoryEntry? = null,
    val deletingMemory: Boolean = false,

    val editingItems: Boolean = false,
    val editorRows: List<HealthItemsEditorRow> = emptyList(),
    val editorBase: HealthItemsState? = null,
    val editorSaving: Boolean = false,
    val editorConflict: Boolean = false,
    val editorError: String? = null,

    val customIntakeKind: HealthIntakeKind? = null,
    val feedback: HealthFeedback? = null,
) {
    /** Kinds editable and renderable on Android. Hidden/unknown server IDs are preserved automatically on save. */
    val supportedItemKinds: Set<HealthItemKind>
        get() = buildSet {
            add(HealthItemKind.WATER)
            add(HealthItemKind.PROTEIN)
            add(HealthItemKind.TRENDS)
            if (strengthFeatureEnabled) add(HealthItemKind.STRENGTH)
        }

    /** True when the server lacks Health intake/items routes or features so the UI can show a gentle upgrade hint. */
    val degraded: Boolean
        get() = !offline && (!itemsSupported || !intakeSupported || (!intakeFeatureEnabled && !itemsFeatureEnabled))

    /** Recent device workouts from Health Connect, if available. */
    val deviceWorkouts: List<HealthDeviceWorkout>
        get() = trends?.workouts.orEmpty()
}

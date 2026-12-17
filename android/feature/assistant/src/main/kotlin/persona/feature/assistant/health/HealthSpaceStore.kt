package persona.feature.assistant.health

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import persona.core.contracts.api.HEALTH_INTAKE_FEATURE
import persona.core.contracts.api.HEALTH_ITEMS_FEATURE
import persona.core.contracts.api.HEALTH_STRENGTH_FEATURE
import persona.core.contracts.api.HealthApi
import persona.core.contracts.api.HealthDeviceWorkout
import persona.core.contracts.api.HealthDomain
import persona.core.contracts.api.HealthIntakeDraft
import persona.core.contracts.api.HealthIntakeKind
import persona.core.contracts.api.HealthItemId
import persona.core.contracts.api.HealthItemsStaleException
import persona.core.contracts.api.HealthItemsState
import persona.core.contracts.api.HealthMemoryEntry
import persona.core.contracts.api.HealthNodeOutdatedException
import persona.core.contracts.api.HealthReport
import persona.core.contracts.api.HealthRouteUnsupportedException
import persona.core.contracts.api.HealthTrendsSource
import java.time.Instant
import java.util.UUID
import java.util.concurrent.atomic.AtomicLong

/**
 * Stateful store for the Android Health space (`#4052`), enforcing strict hub/manager fencing
 * (aligned with Web `HealthManagerFence.test.tsx`), optimistic intake writes with idempotent retries,
 * 409 revision-conflict recovery on Health items, graceful old-hub degradation, and on-device trends.
 */
class HealthSpaceStore(
    private val scope: CoroutineScope,
    private val trendsSource: HealthTrendsSource? = null,
    private val uuidGenerator: () -> String = { UUID.randomUUID().toString() },
    private val nowIso: () -> String = { Instant.now().toString() },
) {
    private val _state = MutableStateFlow(HealthSpaceState())
    val state: StateFlow<HealthSpaceState> = _state.asStateFlow()

    private var boundApi: HealthApi? = null
    private var rawApi: HealthApi? = null
    private var activeFeatures: Set<String> = emptySet()

    private var loadJob: Job? = null
    private var intakeWriteJob: Job? = null
    private var itemsSaveJob: Job? = null
    private var reportDetailJob: Job? = null
    private var reportUploadJob: Job? = null
    private var workoutJob: Job? = null
    private var memoryDeleteJob: Job? = null
    private var trendsJob: Job? = null

    /**
     * What one cup of water adds to the optimistic total until the hub has answered a cup write: the hub owns the
     * cup size (`cup_ml` in its Health settings) and reports it as the logged entry's amount, as Web
     * `useHealthIntake` learns it. Reset with the scope, since another hub or default manager has its own setting.
     */
    private var waterCupMl: Double = DEFAULT_WATER_CUP_ML

    /** Every remote (and on-device trends) read is fenced here; see [HealthReadFence]. */
    private val reads = HealthReadFence()

    /**
     * One read in flight. It lands only while it is the newest read of its [kind], in the scope it started in and,
     * for a computer's reads, while the Health list still names that [machineId].
     */
    private inner class Ticket(val kind: HealthRead, val generation: Long, val machineId: String? = null) {
        val token = reads.begin(kind)

        fun lands(state: HealthSpaceState = _state.value): Boolean =
            state.scopeGeneration == generation && reads.isLatest(kind, token) &&
                (machineId == null || state.machineId == machineId)
    }

    /**
     * Binds or switches the active hub and default manager scope (`HealthManagerFence.test.tsx`).
     * The Health space always belongs to the hub's default manager: switching hubs or changing the hub's
     * default manager immediately increments [HealthSpaceState.scopeGeneration], cancels every in-flight
     * remote request, and clears all remote state so zero data crosses boundaries.
     */
    fun bindScope(
        hubId: String,
        defaultManagerId: String,
        api: HealthApi?,
        features: Set<String>,
        offline: Boolean,
    ) {
        val normalizedDefault = defaultManagerId.trim()
        val targetScope = HealthSpaceScope(hubId = hubId, defaultManagerId = normalizedDefault)
        val current = _state.value
        val scopeChanged = current.scope != targetScope || rawApi !== api
        val featuresChanged = activeFeatures != features
        val cameOnline = current.offline && !offline

        rawApi = api
        activeFeatures = features
        val intakeEnabled = HEALTH_INTAKE_FEATURE in features
        val itemsEnabled = HEALTH_ITEMS_FEATURE in features
        val strengthEnabled = HEALTH_STRENGTH_FEATURE in features

        if (scopeChanged) {
            cancelRemoteJobs()
            reads.supersedeAll()
            boundApi = api
            waterCupMl = DEFAULT_WATER_CUP_ML
            val nextGen = current.scopeGeneration + 1L
            _state.value = HealthSpaceState(
                scope = targetScope,
                scopeGeneration = nextGen,
                offline = offline,
                itemsFeatureEnabled = itemsEnabled,
                strengthFeatureEnabled = strengthEnabled,
                intakeFeatureEnabled = intakeEnabled,
                trendsDays = current.trendsDays,
                trends = current.trends,
                trendsLoading = current.trendsLoading,
            )
            if (trendsSource != null && current.trends == null && !current.trendsLoading) {
                refreshTrends(current.trendsDays)
            }
            if (!offline && boundApi != null) {
                refreshRemote()
            }
            return
        }

        // A section the hub switched off stays empty: a read of it still in flight must not fill it again.
        if (!itemsEnabled) reads.supersede(HealthRead.ITEMS)
        if (!intakeEnabled) reads.supersede(HealthRead.INTAKE)
        _state.update {
            it.copy(
                offline = offline,
                itemsFeatureEnabled = itemsEnabled,
                strengthFeatureEnabled = strengthEnabled,
                intakeFeatureEnabled = intakeEnabled,
                itemsState = if (itemsEnabled) it.itemsState else null,
                itemsError = if (itemsEnabled) it.itemsError else null,
                editingItems = if (itemsEnabled) it.editingItems else false,
                intake = if (intakeEnabled) it.intake else null,
                intakeError = if (intakeEnabled) it.intakeError else null,
            )
        }
        if ((featuresChanged || cameOnline) && !offline && boundApi != null) {
            refreshRemote()
        }
    }

    /** Refreshes all remote sections (for current scope) and on-device trends. */
    fun refreshAll() {
        refreshRemote()
        refreshTrends(_state.value.trendsDays)
    }

    /** Refreshes remote Health sections for the currently bound scope. */
    fun refreshRemote() {
        val api = boundApi ?: return
        val snapshot = _state.value
        if (snapshot.offline) return
        val generation = snapshot.scopeGeneration
        loadJob?.cancel()
        loadJob = scope.launch {
            launch { loadConversationsAndReports(api, generation) }
            if (snapshot.itemsFeatureEnabled) launch { loadItems(api, generation) }
            if (snapshot.intakeFeatureEnabled) launch { loadIntake(api, generation) }
            launch { loadMemory(api, generation) }
        }
    }

    /** Reacts to a live `health_intake` WebSocket invalidation without clobbering an active write. */
    fun onIntakeInvalidated() {
        val api = boundApi ?: return
        val snapshot = _state.value
        if (snapshot.offline || !snapshot.intakeFeatureEnabled || snapshot.intakeBusy) return
        val generation = snapshot.scopeGeneration
        scope.launch { loadIntake(api, generation) }
    }

    /** Reacts to a live `health_items` WebSocket invalidation while preserving any open editor draft base. */
    fun onItemsInvalidated() {
        val api = boundApi ?: return
        val snapshot = _state.value
        if (snapshot.offline || !snapshot.itemsFeatureEnabled) return
        val generation = snapshot.scopeGeneration
        scope.launch { loadItems(api, generation) }
    }

    /** Reads on-device Health Connect trends and recent workouts (works offline). */
    fun refreshTrends(days: Int = _state.value.trendsDays) {
        val source = trendsSource ?: return
        val bounded = if (days == 30) 30 else 7
        trendsJob?.cancel()
        _state.update { it.copy(trendsLoading = true, trendsDays = bounded) }
        val token = reads.begin(HealthRead.TRENDS)
        trendsJob = scope.launch {
            val result = try {
                source.read(bounded)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                null
            }
            if (!reads.isLatest(HealthRead.TRENDS, token)) return@launch
            _state.update { current ->
                if (!reads.isLatest(HealthRead.TRENDS, token)) return@update current
                current.copy(
                    trendsLoading = false,
                    trends = result ?: current.trends,
                )
            }
        }
    }

    fun openCustomIntake(kind: HealthIntakeKind) {
        _state.update { it.copy(customIntakeKind = kind) }
    }

    fun dismissCustomIntake() {
        _state.update { it.copy(customIntakeKind = null) }
    }

    fun dismissFeedback() {
        _state.update { it.copy(feedback = null) }
    }

    /** Quick-logs one configured cup of water (`amount = null` lets the hub apply its cup size). */
    fun logWaterCup() {
        val draft = HealthIntakeDraft(
            id = uuidGenerator(),
            kind = HealthIntakeKind.WATER,
            amount = null,
            at = nowIso(),
        )
        submitIntake(draft, optimisticDelta = waterCupMl)
    }

    /** Logs a custom validated water or protein entry, stripping NUL bytes and rejecting notes over 4,096 UTF-8 bytes locally. */
    fun logCustomIntake(kind: HealthIntakeKind, amount: Double, note: String = "") {
        val cleanNote = HealthDomain.sanitizeIntakeNote(note)
        if (!HealthDomain.isValidIntakeNote(cleanNote)) {
            _state.update {
                it.copy(
                    customIntakeKind = null,
                    feedback = HealthFeedback(
                        tone = HealthFeedbackTone.Error,
                        kind = HealthFeedbackKind.INTAKE_NOTE_TOO_LONG,
                    ),
                )
            }
            return
        }
        val draft = HealthIntakeDraft(
            id = uuidGenerator(),
            kind = kind,
            amount = amount,
            at = nowIso(),
            note = cleanNote,
        )
        _state.update { it.copy(customIntakeKind = null) }
        submitIntake(draft, optimisticDelta = amount)
    }

    /** Retries a failed intake write using the exact same caller UUID, fenced by scope generation. */
    fun retryIntake(action: HealthIntakeRetryAction) {
        if (action.scopeGeneration != _state.value.scopeGeneration) return
        submitIntake(action.draft, optimisticDelta = action.draft.amount ?: waterCupMl)
    }

    private fun submitIntake(draft: HealthIntakeDraft, optimisticDelta: Double) {
        val api = boundApi ?: return
        val before = _state.value
        if (before.offline) return
        val generation = before.scopeGeneration
        val previousSnapshot = before.intake

        // Optimistic immediate local update (principle 7: fast, local-first feedback)
        _state.update { current ->
            if (current.scopeGeneration != generation) return@update current
            val updatedIntake = current.intake?.let { snap ->
                when (draft.kind) {
                    HealthIntakeKind.WATER -> snap.copy(water = snap.water.copy(today = snap.water.today + optimisticDelta))
                    HealthIntakeKind.PROTEIN -> snap.copy(protein = snap.protein.copy(today = snap.protein.today + optimisticDelta))
                    HealthIntakeKind.UNKNOWN -> snap
                }
            }
            current.copy(intake = updatedIntake, intakeBusy = true, intakeLoading = false, feedback = null)
        }
        reads.supersede(HealthRead.INTAKE)

        intakeWriteJob?.cancel()
        intakeWriteJob = scope.launch {
            try {
                val result = api.logIntake(draft)
                if (!isCurrentGeneration(generation)) return@launch
                val entry = result.entry
                if (draft.kind == HealthIntakeKind.WATER && draft.amount == null && entry != null &&
                    entry.deletedAt == null && entry.amount > 0.0
                ) {
                    waterCupMl = entry.amount
                }
                reads.supersede(HealthRead.INTAKE)
                _state.update { current ->
                    if (current.scopeGeneration != generation) return@update current
                    val reconciled = current.intake?.copy(
                        water = current.intake.water.copy(today = result.today.water),
                        protein = current.intake.protein.copy(today = result.today.protein),
                        zone = result.zone,
                    )
                    val fb = when {
                        entry == null || entry.deletedAt != null -> HealthFeedback(
                            tone = HealthFeedbackTone.Info,
                            kind = HealthFeedbackKind.INTAKE_UNDONE,
                        )
                        entry.kind == HealthIntakeKind.WATER -> HealthFeedback(
                            tone = HealthFeedbackTone.Success,
                            kind = HealthFeedbackKind.WATER_LOGGED,
                            amount = entry.amount,
                            undo = HealthIntakeUndoAction(generation, entry),
                        )
                        else -> HealthFeedback(
                            tone = HealthFeedbackTone.Success,
                            kind = HealthFeedbackKind.PROTEIN_LOGGED,
                            amount = entry.amount,
                            undo = HealthIntakeUndoAction(generation, entry),
                        )
                    }
                    current.copy(intake = reconciled, intakeBusy = false, intakeLoading = false, feedback = fb)
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (unsupported: HealthRouteUnsupportedException) {
                if (!isCurrentGeneration(generation)) return@launch
                _state.update { current ->
                    if (current.scopeGeneration != generation) return@update current
                    current.copy(intake = previousSnapshot, intakeBusy = false, intakeSupported = false)
                }
            } catch (error: Exception) {
                if (!isCurrentGeneration(generation)) return@launch
                _state.update { current ->
                    if (current.scopeGeneration != generation) return@update current
                    current.copy(
                        intake = previousSnapshot,
                        intakeBusy = false,
                        feedback = HealthFeedback(
                            tone = HealthFeedbackTone.Error,
                            kind = HealthFeedbackKind.INTAKE_LOG_FAILED,
                            detail = error.message.orEmpty(),
                            retry = HealthIntakeRetryAction(generation, draft),
                        ),
                    )
                }
            }
        }
    }

    /** Undoes a previously logged entry if still in the same hub/manager scope generation. */
    fun undoIntake(action: HealthIntakeUndoAction) {
        val api = boundApi ?: return
        val current = _state.value
        if (current.offline || action.scopeGeneration != current.scopeGeneration) return
        val generation = current.scopeGeneration
        _state.update { it.copy(intakeBusy = true) }
        intakeWriteJob?.cancel()
        intakeWriteJob = scope.launch {
            try {
                val result = api.undoIntake(action.entry.id)
                if (!isCurrentGeneration(generation)) return@launch
                reads.supersede(HealthRead.INTAKE)
                _state.update { state ->
                    if (state.scopeGeneration != generation) return@update state
                    val reconciled = state.intake?.copy(
                        water = state.intake.water.copy(today = result.today.water),
                        protein = state.intake.protein.copy(today = result.today.protein),
                        zone = result.zone,
                    )
                    state.copy(
                        intake = reconciled,
                        intakeBusy = false,
                        intakeLoading = false,
                        feedback = HealthFeedback(
                            tone = HealthFeedbackTone.Info,
                            kind = HealthFeedbackKind.INTAKE_UNDONE,
                        ),
                    )
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (!isCurrentGeneration(generation)) return@launch
                _state.update { state ->
                    if (state.scopeGeneration != generation) return@update state
                    state.copy(
                        intakeBusy = false,
                        feedback = HealthFeedback(
                            tone = HealthFeedbackTone.Error,
                            kind = HealthFeedbackKind.INTAKE_UNDO_FAILED,
                            detail = error.message.orEmpty(),
                            undo = action,
                        ),
                    )
                }
            }
        }
    }

    fun openItemsEditor() {
        val current = _state.value
        val base = current.itemsState ?: return
        _state.update {
            it.copy(
                editingItems = true,
                editorBase = base,
                editorRows = buildEditorRows(base, it.supportedItemKinds),
                editorSaving = false,
                editorConflict = false,
                editorError = null,
            )
        }
    }

    fun dismissItemsEditor() {
        _state.update {
            it.copy(
                editingItems = false,
                editorSaving = false,
                editorConflict = false,
                editorError = null,
            )
        }
    }

    fun toggleEditorRow(index: Int, enabled: Boolean) {
        _state.update { current ->
            if (index !in current.editorRows.indices) return@update current
            val next = current.editorRows.toMutableList()
            next[index] = next[index].copy(enabled = enabled)
            current.copy(editorRows = next, editorError = null)
        }
    }

    fun moveEditorRow(index: Int, delta: Int) {
        _state.update { current ->
            val target = index + delta
            if (index !in current.editorRows.indices || target !in current.editorRows.indices) return@update current
            val next = current.editorRows.toMutableList()
            val moved = next.removeAt(index)
            next.add(target, moved)
            current.copy(editorRows = next, editorError = null)
        }
    }

    fun saveItemsEditor() {
        val api = boundApi ?: return
        val current = _state.value
        val base = current.editorBase ?: current.itemsState ?: return
        if (current.offline || current.editorSaving) return
        val generation = current.scopeGeneration
        val selectedShown = current.editorRows.filter { it.enabled }.map { it.id }
        val merged = HealthDomain.mergeItems(
            stored = base.items,
            shown = selectedShown,
            supportedKinds = current.supportedItemKinds,
        )
        _state.update { it.copy(editorSaving = true, editorConflict = false, editorError = null) }
        itemsSaveJob?.cancel()
        itemsSaveJob = scope.launch {
            try {
                val saved = api.saveItems(merged, base.revision)
                if (!isCurrentGeneration(generation)) return@launch
                reads.supersede(HealthRead.ITEMS)
                _state.update { state ->
                    if (state.scopeGeneration != generation) return@update state
                    state.copy(
                        itemsState = saved,
                        itemsLoading = false,
                        itemsError = null,
                        editingItems = false,
                        editorBase = saved,
                        editorSaving = false,
                        editorConflict = false,
                        editorError = null,
                    )
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (stale: HealthItemsStaleException) {
                if (!isCurrentGeneration(generation)) return@launch
                reads.supersede(HealthRead.ITEMS)
                _state.update { state ->
                    if (state.scopeGeneration != generation) return@update state
                    state.copy(
                        itemsState = stale.current,
                        itemsLoading = false,
                        editorBase = stale.current,
                        editorRows = buildEditorRows(stale.current, state.supportedItemKinds),
                        editorSaving = false,
                        editorConflict = true,
                        editorError = null,
                    )
                }
            } catch (unsupported: HealthRouteUnsupportedException) {
                if (!isCurrentGeneration(generation)) return@launch
                _state.update { state ->
                    if (state.scopeGeneration != generation) return@update state
                    state.copy(itemsSupported = false, editingItems = false, editorSaving = false)
                }
            } catch (error: Exception) {
                if (!isCurrentGeneration(generation)) return@launch
                _state.update { state ->
                    if (state.scopeGeneration != generation) return@update state
                    state.copy(editorSaving = false, editorError = error.message.orEmpty())
                }
            }
        }
    }

    fun openReport(report: HealthReport) {
        val api = boundApi
        val machineId = _state.value.machineId
        val generation = _state.value.scopeGeneration
        reportDetailJob?.cancel()
        val recordPath = report.recordPath
        if (recordPath.isNullOrBlank() || api == null || machineId.isNullOrBlank()) {
            _state.update {
                it.copy(
                    openReport = report,
                    openReportRecord = "",
                    openReportLoading = false,
                    openReportError = null,
                    deletingReport = false,
                )
            }
            return
        }
        _state.update {
            it.copy(
                openReport = report,
                openReportRecord = null,
                openReportLoading = true,
                openReportError = null,
                deletingReport = false,
            )
        }
        val ticket = Ticket(HealthRead.REPORT_RECORD, generation, machineId)
        reportDetailJob = scope.launch {
            try {
                val text = api.reportRecord(machineId, recordPath)
                if (!ticket.lands()) return@launch
                _state.update { state ->
                    if (!ticket.lands(state) || state.openReport?.name != report.name) return@update state
                    state.copy(openReportRecord = text, openReportLoading = false, openReportError = null)
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (!ticket.lands()) return@launch
                _state.update { state ->
                    if (!ticket.lands(state) || state.openReport?.name != report.name) return@update state
                    state.copy(openReportLoading = false, openReportError = error.message.orEmpty())
                }
            }
        }
    }

    fun dismissReport() {
        reportDetailJob?.cancel()
        reads.supersede(HealthRead.REPORT_RECORD)
        _state.update {
            it.copy(openReport = null, openReportRecord = null, openReportLoading = false, openReportError = null, deletingReport = false)
        }
    }

    fun deleteOpenReport() {
        val api = boundApi ?: return
        val current = _state.value
        val report = current.openReport ?: return
        val machineId = current.machineId ?: return
        if (current.offline || current.deletingReport) return
        val generation = current.scopeGeneration
        _state.update { it.copy(deletingReport = true) }
        reportDetailJob?.cancel()
        reportDetailJob = scope.launch {
            try {
                api.deleteReport(machineId, report.name)
                if (!isCurrentGeneration(generation) || _state.value.machineId != machineId) return@launch
                // A list read that started before the delete would bring the report back.
                reads.supersede(HealthRead.REPORTS, HealthRead.REPORT_RECORD)
                _state.update { state ->
                    if (state.scopeGeneration != generation || state.machineId != machineId) return@update state
                    state.copy(
                        openReport = null,
                        openReportRecord = null,
                        deletingReport = false,
                        reportsLoading = false,
                        reports = state.reports?.filterNot { it.name == report.name },
                        feedback = HealthFeedback(
                            tone = HealthFeedbackTone.Success,
                            kind = HealthFeedbackKind.REPORT_DELETED,
                            detail = report.title,
                        ),
                    )
                }
                loadReports(api, machineId, generation)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (!isCurrentGeneration(generation) || _state.value.machineId != machineId) return@launch
                _state.update { state ->
                    if (state.scopeGeneration != generation || state.machineId != machineId) return@update state
                    state.copy(deletingReport = false, openReportError = error.message.orEmpty())
                }
            }
        }
    }

    fun reportFileTooLarge(expectedGeneration: Long? = null) {
        if (expectedGeneration != null && !isCurrentGeneration(expectedGeneration)) return
        _state.update {
            it.copy(
                feedback = HealthFeedback(
                    tone = HealthFeedbackTone.Error,
                    kind = HealthFeedbackKind.REPORT_TOO_LARGE,
                ),
            )
        }
    }

    fun reportFileReadFailed(expectedGeneration: Long? = null) {
        if (expectedGeneration != null && !isCurrentGeneration(expectedGeneration)) return
        _state.update {
            it.copy(
                feedback = HealthFeedback(
                    tone = HealthFeedbackTone.Error,
                    kind = HealthFeedbackKind.REPORT_READ_FAILED,
                ),
            )
        }
    }

    fun uploadReport(
        fileName: String,
        bytes: ByteArray,
        contentType: String,
        buildPrompt: (String) -> String,
        onUploadedPrompt: (String) -> Unit,
        expectedGeneration: Long? = null,
    ) {
        if (expectedGeneration != null && !isCurrentGeneration(expectedGeneration)) return
        val api = boundApi ?: return
        val current = _state.value
        val machineId = current.machineId ?: return
        if (current.offline || current.uploadingReport) return
        if (bytes.isEmpty()) {
            reportFileReadFailed(expectedGeneration)
            return
        }
        if (bytes.size.toLong() > HealthDomain.MAX_REPORT_UPLOAD_BYTES) {
            reportFileTooLarge(expectedGeneration)
            return
        }
        val generation = current.scopeGeneration
        _state.update { it.copy(uploadingReport = true, feedback = null) }
        reportUploadJob?.cancel()
        reportUploadJob = scope.launch {
            try {
                val uploaded = api.uploadReport(machineId, fileName, bytes, contentType)
                // The Health list moved to another computer meanwhile: the old one's file is no prompt for the new one.
                if (!isCurrentGeneration(generation) || _state.value.machineId != machineId) return@launch
                reads.supersede(HealthRead.REPORTS)
                _state.update { state ->
                    if (state.scopeGeneration != generation || state.machineId != machineId) return@update state
                    state.copy(uploadingReport = false)
                }
                loadReports(api, machineId, generation)
                onUploadedPrompt(buildPrompt(persona.core.domain.ComposerMessage.quotePath(uploaded.path)))
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (outdated: HealthNodeOutdatedException) {
                if (!isCurrentGeneration(generation) || _state.value.machineId != machineId) return@launch
                _state.update { state ->
                    if (state.scopeGeneration != generation || state.machineId != machineId) return@update state
                    state.copy(uploadingReport = false, reportsOutdated = true)
                }
            } catch (error: Exception) {
                if (!isCurrentGeneration(generation) || _state.value.machineId != machineId) return@launch
                _state.update { state ->
                    if (state.scopeGeneration != generation || state.machineId != machineId) return@update state
                    state.copy(
                        uploadingReport = false,
                        feedback = HealthFeedback(
                            tone = HealthFeedbackTone.Error,
                            kind = HealthFeedbackKind.REPORT_UPLOAD_FAILED,
                            detail = error.message.orEmpty(),
                        ),
                    )
                }
            }
        }
    }

    fun submitWorkout(workout: HealthDeviceWorkout) {
        val api = boundApi ?: return
        val source = trendsSource ?: return
        val current = _state.value
        if (current.offline || current.submittingWorkoutId != null) return
        val generation = current.scopeGeneration
        _state.update { it.copy(submittingWorkoutId = workout.id, feedback = null) }
        workoutJob?.cancel()
        workoutJob = scope.launch {
            try {
                val payload = source.buildWorkoutUpload(workout)
                if (!isCurrentGeneration(generation)) return@launch
                if (payload == null) {
                    _state.update { state ->
                        if (state.scopeGeneration != generation) return@update state
                        state.copy(
                            submittingWorkoutId = null,
                            feedback = HealthFeedback(
                                tone = HealthFeedbackTone.Info,
                                kind = HealthFeedbackKind.WORKOUT_TOO_SHORT,
                            ),
                        )
                    }
                    return@launch
                }
                api.submitWorkoutReport(payload)
                if (!isCurrentGeneration(generation)) return@launch
                _state.update { state ->
                    if (state.scopeGeneration != generation) return@update state
                    state.copy(
                        submittingWorkoutId = null,
                        submittedWorkoutIds = state.submittedWorkoutIds + workout.id,
                        feedback = HealthFeedback(
                            tone = HealthFeedbackTone.Success,
                            kind = HealthFeedbackKind.WORKOUT_SUBMITTED,
                        ),
                    )
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (!isCurrentGeneration(generation)) return@launch
                _state.update { state ->
                    if (state.scopeGeneration != generation) return@update state
                    state.copy(
                        submittingWorkoutId = null,
                        feedback = HealthFeedback(
                            tone = HealthFeedbackTone.Error,
                            kind = HealthFeedbackKind.WORKOUT_SUBMIT_FAILED,
                            detail = error.message.orEmpty(),
                        ),
                    )
                }
            }
        }
    }

    fun openMemory(entry: HealthMemoryEntry) {
        _state.update { it.copy(openMemory = entry, deletingMemory = false) }
    }

    fun dismissMemory() {
        _state.update { it.copy(openMemory = null, deletingMemory = false) }
    }

    fun deleteOpenMemory() {
        val api = boundApi ?: return
        val current = _state.value
        val entry = current.openMemory ?: return
        if (current.offline || current.deletingMemory) return
        val generation = current.scopeGeneration
        _state.update { it.copy(deletingMemory = true) }
        memoryDeleteJob?.cancel()
        memoryDeleteJob = scope.launch {
            try {
                api.deleteMemory(entry.name)
                if (!isCurrentGeneration(generation)) return@launch
                // A list read that started before the delete would bring the entry back.
                reads.supersede(HealthRead.MEMORY)
                _state.update { state ->
                    if (state.scopeGeneration != generation) return@update state
                    state.copy(
                        openMemory = null,
                        deletingMemory = false,
                        memoryLoading = false,
                        memory = state.memory?.filterNot { it.name == entry.name },
                        feedback = HealthFeedback(
                            tone = HealthFeedbackTone.Success,
                            kind = HealthFeedbackKind.MEMORY_DELETED,
                            detail = entry.title,
                        ),
                    )
                }
                loadMemory(api, generation)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (!isCurrentGeneration(generation)) return@launch
                _state.update { state ->
                    if (state.scopeGeneration != generation) return@update state
                    state.copy(
                        deletingMemory = false,
                        feedback = HealthFeedback(
                            tone = HealthFeedbackTone.Error,
                            kind = HealthFeedbackKind.MEMORY_DELETE_FAILED,
                            detail = error.message.orEmpty(),
                        ),
                    )
                }
            }
        }
    }

    fun clear() {
        cancelRemoteJobs()
        trendsJob?.cancel()
        trendsJob = null
    }

    private fun cancelRemoteJobs() {
        loadJob?.cancel()
        loadJob = null
        intakeWriteJob?.cancel()
        intakeWriteJob = null
        itemsSaveJob?.cancel()
        itemsSaveJob = null
        reportDetailJob?.cancel()
        reportDetailJob = null
        reportUploadJob?.cancel()
        reportUploadJob = null
        workoutJob?.cancel()
        workoutJob = null
        memoryDeleteJob?.cancel()
        memoryDeleteJob = null
    }

    private fun isCurrentGeneration(generation: Long): Boolean =
        _state.value.scopeGeneration == generation

    /**
     * Loads the Health list and then the reports on the computer that list names. The machine comes only from the
     * default manager's Health list (`machine_id`, docs/assistant/managers.md "The assistant page"), never from the
     * shown manager: a list without one, or a hub without the list, leaves the reports unavailable. A transient
     * failure reuses a machine an earlier list of this same scope named (the state is reset on every scope change).
     */
    private suspend fun loadConversationsAndReports(api: HealthApi, generation: Long) {
        val ticket = Ticket(HealthRead.CONVERSATIONS, generation)
        try {
            val result = api.spaceConversations()
            if (!ticket.lands()) return
            val mid = result.machineId?.takeIf(String::isNotBlank)
            val previous = _state.value.machineId
            if (previous != null && previous != mid) leaveComputer()
            _state.update { state ->
                if (!ticket.lands(state)) return@update state
                if (mid == null) {
                    state.copy(
                        machineId = null,
                        chats = result.conversations,
                        reports = null,
                        reportsLoading = false,
                        reportsError = null,
                        reportsMachineMissing = true,
                    )
                } else {
                    state.copy(machineId = mid, chats = result.conversations, reportsMachineMissing = false)
                }
            }
            if (mid != null) {
                loadReports(api, mid, generation)
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: HealthRouteUnsupportedException) {
            if (!ticket.lands()) return
            val known = _state.value.machineId
            if (!known.isNullOrBlank()) {
                loadReports(api, known, generation)
            } else {
                markReportsMachineMissing(generation)
            }
        } catch (error: Exception) {
            if (!ticket.lands()) return
            val known = _state.value.machineId
            if (!known.isNullOrBlank()) {
                loadReports(api, known, generation)
            } else {
                _state.update { state ->
                    if (!ticket.lands(state)) return@update state
                    state.copy(reportsLoading = false, reportsError = error.message.orEmpty())
                }
            }
        }
    }

    /**
     * The default manager's Health conversations moved to another computer (or no longer name one): like a scope
     * change, nothing read from or bound for the old computer stays visible, actionable or able to land.
     */
    private fun leaveComputer() {
        reportDetailJob?.cancel()
        reportDetailJob = null
        reportUploadJob?.cancel()
        reportUploadJob = null
        reads.supersede(HealthRead.REPORTS, HealthRead.REPORT_RECORD)
        _state.update {
            it.copy(
                machineId = null,
                reportsSupported = true,
                reportsOutdated = false,
                reportsLoading = false,
                reports = null,
                reportsError = null,
                uploadingReport = false,
                openReport = null,
                openReportRecord = null,
                openReportLoading = false,
                openReportError = null,
                deletingReport = false,
            )
        }
    }

    private fun markReportsMachineMissing(generation: Long) {
        _state.update { state ->
            if (state.scopeGeneration != generation) return@update state
            state.copy(reports = null, reportsLoading = false, reportsError = null, reportsMachineMissing = true)
        }
    }

    /** Only the newest read for the computer currently named by the Health list lands (deletes and uploads reload). */
    private suspend fun loadReports(api: HealthApi, machineId: String, generation: Long) {
        val ticket = Ticket(HealthRead.REPORTS, generation, machineId)
        _state.update { state ->
            if (!ticket.lands(state)) return@update state
            state.copy(reportsLoading = true, reportsError = null, reportsOutdated = false)
        }
        try {
            val list = api.reports(machineId)
            if (!ticket.lands()) return
            _state.update { state ->
                if (!ticket.lands(state)) return@update state
                state.copy(reportsSupported = true, reportsOutdated = false, reportsLoading = false, reports = list, reportsError = null)
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: HealthNodeOutdatedException) {
            if (!ticket.lands()) return
            _state.update { state ->
                if (!ticket.lands(state)) return@update state
                state.copy(reportsOutdated = true, reportsLoading = false, reports = emptyList(), reportsError = null)
            }
        } catch (_: HealthRouteUnsupportedException) {
            if (!ticket.lands()) return
            _state.update { state ->
                if (!ticket.lands(state)) return@update state
                state.copy(reportsSupported = false, reportsLoading = false, reports = emptyList(), reportsError = null)
            }
        } catch (error: Exception) {
            if (!ticket.lands()) return
            _state.update { state ->
                if (!ticket.lands(state)) return@update state
                state.copy(reportsLoading = false, reportsError = error.message.orEmpty())
            }
        }
    }

    private suspend fun loadItems(api: HealthApi, generation: Long) {
        val ticket = Ticket(HealthRead.ITEMS, generation)
        _state.update { state ->
            if (state.scopeGeneration != generation) return@update state
            state.copy(itemsLoading = true, itemsError = null)
        }
        try {
            val items = api.items()
            if (!ticket.lands()) return
            _state.update { state ->
                if (!ticket.lands(state)) return@update state
                state.copy(itemsSupported = true, itemsLoading = false, itemsState = items, itemsError = null)
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: HealthRouteUnsupportedException) {
            if (!ticket.lands()) return
            _state.update { state ->
                if (!ticket.lands(state)) return@update state
                state.copy(itemsSupported = false, itemsLoading = false, itemsState = null, itemsError = null)
            }
        } catch (error: Exception) {
            if (!ticket.lands()) return
            _state.update { state ->
                if (!ticket.lands(state)) return@update state
                state.copy(itemsLoading = false, itemsError = error.message.orEmpty())
            }
        }
    }

    private suspend fun loadIntake(api: HealthApi, generation: Long) {
        val ticket = Ticket(HealthRead.INTAKE, generation)
        _state.update { state ->
            if (state.scopeGeneration != generation) return@update state
            state.copy(intakeLoading = true, intakeError = null)
        }
        try {
            val snapshot = api.intake(days = 7)
            if (!ticket.lands()) return
            _state.update { state ->
                if (!ticket.lands(state)) return@update state
                // A record being written keeps its optimistic total; the write's own answer reconciles it.
                if (state.intakeBusy) return@update state.copy(intakeSupported = true, intakeLoading = false)
                state.copy(intakeSupported = true, intakeLoading = false, intake = snapshot, intakeError = null)
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: HealthRouteUnsupportedException) {
            if (!ticket.lands()) return
            _state.update { state ->
                if (!ticket.lands(state)) return@update state
                state.copy(intakeSupported = false, intakeLoading = false, intake = null, intakeError = null)
            }
        } catch (error: Exception) {
            if (!ticket.lands()) return
            _state.update { state ->
                if (!ticket.lands(state)) return@update state
                state.copy(intakeLoading = false, intakeError = error.message.orEmpty())
            }
        }
    }

    private suspend fun loadMemory(api: HealthApi, generation: Long) {
        val ticket = Ticket(HealthRead.MEMORY, generation)
        _state.update { state ->
            if (state.scopeGeneration != generation) return@update state
            state.copy(memoryLoading = true, memoryError = null)
        }
        try {
            val entries = api.memory()
            if (!ticket.lands()) return
            _state.update { state ->
                if (!ticket.lands(state)) return@update state
                state.copy(memorySupported = true, memoryLoading = false, memory = entries, memoryError = null)
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: HealthRouteUnsupportedException) {
            if (!ticket.lands()) return
            _state.update { state ->
                if (!ticket.lands(state)) return@update state
                state.copy(memorySupported = false, memoryLoading = false, memory = emptyList(), memoryError = null)
            }
        } catch (error: Exception) {
            if (!ticket.lands()) return
            _state.update { state ->
                if (!ticket.lands(state)) return@update state
                state.copy(memoryLoading = false, memoryError = error.message.orEmpty())
            }
        }
    }

    companion object {
        /** The hub's default cup size (`cup_ml`) before it has answered a cup write. */
        internal const val DEFAULT_WATER_CUP_ML = 250.0

        internal fun buildEditorRows(
            state: HealthItemsState,
            supportedKinds: Set<persona.core.contracts.api.HealthItemKind>,
        ): List<HealthItemsEditorRow> {
            val shown = HealthDomain.shownItems(state, supportedKinds)
            val offered = HealthDomain.offeredItems(state, supportedKinds)
            val shownWire = shown.map { it.wireValue }.toSet()
            val rest = offered.filterNot { it.wireValue in shownWire }
            return (shown + rest).map { item ->
                HealthItemsEditorRow(id = item, enabled = item.wireValue in shownWire)
            }
        }
    }
}

/** The kinds of read the Health space makes; each is fenced on its own by [HealthReadFence]. */
internal enum class HealthRead { CONVERSATIONS, INTAKE, ITEMS, REPORTS, REPORT_RECORD, MEMORY, TRENDS }

/**
 * The latest read of each [HealthRead] kind (Web `read.current` in the Health hooks). Live invalidations, refreshes
 * and the reloads after a write can overlap, and the network can answer them out of order: only the newest read of
 * a kind may land. A write that lands supersedes the reads of its kind started before it, and a scope or computer
 * change supersedes everything it invalidates.
 */
internal class HealthReadFence {
    private val latest = HealthRead.entries.associateWith { AtomicLong() }

    fun begin(kind: HealthRead): Long = latest.getValue(kind).incrementAndGet()

    fun isLatest(kind: HealthRead, token: Long): Boolean = latest.getValue(kind).get() == token

    fun supersede(vararg kinds: HealthRead) {
        kinds.forEach { latest.getValue(it).incrementAndGet() }
    }

    fun supersedeAll() = supersede(*HealthRead.entries.toTypedArray())
}

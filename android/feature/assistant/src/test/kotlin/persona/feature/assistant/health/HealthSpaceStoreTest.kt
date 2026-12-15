package persona.feature.assistant.health

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Session
import persona.core.contracts.api.AssistantSpace
import persona.core.contracts.api.HealthApi
import persona.core.contracts.api.HealthCatalogItem
import persona.core.contracts.api.HealthDeviceWorkout
import persona.core.contracts.api.HealthIntakeDraft
import persona.core.contracts.api.HealthIntakeEntry
import persona.core.contracts.api.HealthIntakeKind
import persona.core.contracts.api.HealthIntakeKindSummary
import persona.core.contracts.api.HealthIntakeMutation
import persona.core.contracts.api.HealthIntakeSnapshot
import persona.core.contracts.api.HealthIntakeTotals
import persona.core.contracts.api.HealthItemId
import persona.core.contracts.api.HealthItemSource
import persona.core.contracts.api.HealthItemsStaleException
import persona.core.contracts.api.HealthItemsState
import persona.core.contracts.api.HealthMemoryEntry
import persona.core.contracts.api.HealthReport
import persona.core.contracts.api.HealthReportStatus
import persona.core.contracts.api.HealthRouteUnsupportedException
import persona.core.contracts.api.HealthSpaceConversations
import persona.core.contracts.api.HealthTrendMetricKind
import persona.core.contracts.api.HealthTrendsAccessState
import persona.core.contracts.api.HealthTrendsSnapshot
import persona.core.contracts.api.HealthTrendsSource
import persona.core.contracts.api.HealthUploadedFile
import persona.core.contracts.api.HealthWorkoutActivity
import persona.core.contracts.api.HealthWorkoutUpload

@OptIn(ExperimentalCoroutinesApi::class)
class HealthSpaceStoreTest {

    private class FakeHealthApi(
        val managerTag: String? = null,
        private val root: FakeHealthApi? = null,
    ) : HealthApi {
        private val target: FakeHealthApi get() = root ?: this
        val callsByManager = mutableListOf<Pair<String?, String>>()
        val loggedDrafts = mutableListOf<HealthIntakeDraft>()
        val undoneIds = mutableListOf<String>()
        val savedItemCalls = mutableListOf<Pair<List<HealthItemId>, Long>>()
        val deletedReports = mutableListOf<String>()
        val deletedMemories = mutableListOf<String>()
        val submittedWorkouts = mutableListOf<HealthWorkoutUpload>()

        var machineId: String? = "mac-1"
        var chats: List<Session> = listOf(
            Session(machineId = "mac-1", sessionId = "h1", title = "Sleep chat", assistant = true, space = AssistantSpace.HEALTH),
        )
        var itemsState: HealthItemsState = HealthItemsState(
            catalog = listOf(
                HealthCatalogItem(HealthItemId.parse("water"), HealthItemSource.PERSONA),
                HealthCatalogItem(HealthItemId.parse("protein"), HealthItemSource.PERSONA),
                HealthCatalogItem(HealthItemId.parse("activity"), HealthItemSource.APPLE_HEALTH),
            ),
            items = listOf(
                HealthItemId.parse("water"),
                HealthItemId.parse("future_cgm"),
                HealthItemId.parse("protein"),
            ),
            revision = 2L,
            saved = true,
        )
        var intakeSnapshot: HealthIntakeSnapshot = HealthIntakeSnapshot(
            items = listOf(HealthItemId.parse("water"), HealthItemId.parse("protein")),
            water = HealthIntakeKindSummary(today = 500.0, goal = 2000),
            protein = HealthIntakeKindSummary(today = 30.0, goal = 80),
        )
        var reportsList: List<HealthReport> = listOf(
            HealthReport(
                name = "checkup-2026.pdf",
                title = "Annual Physical",
                path = "reports/checkup-2026.pdf",
                recordPath = "records/checkup-2026.md",
                status = HealthReportStatus.RECORDED,
            ),
        )
        var reportRecordText: String = "# Annual Physical\nAll markers normal."
        var memories: List<HealthMemoryEntry> = listOf(
            HealthMemoryEntry(name = "goals.md", title = "Hydration", detail = "2L/day", body = "Drink 2L daily."),
        )

        var gateSpaceLoad: CompletableDeferred<Unit>? = null
        var gateLogIntake: CompletableDeferred<Unit>? = null
        var failNextIntakeLog: Exception? = null
        var failItemsUnsupported: Boolean = false
        var failIntakeUnsupported: Boolean = false
        var staleItemsOnSave: HealthItemsState? = null
        var uploadResult = HealthUploadedFile(path = "reports/annual checkup.pdf", name = "annual checkup.pdf", size = 512L)

        override fun forManager(manager: String?): HealthApi = FakeHealthApi(managerTag = manager, root = target)

        override suspend fun spaceConversations(): HealthSpaceConversations {
            target.callsByManager += managerTag to "space"
            target.gateSpaceLoad?.await()
            return HealthSpaceConversations(machineId = target.machineId, conversations = target.chats)
        }

        override suspend fun items(): HealthItemsState {
            target.callsByManager += managerTag to "items"
            if (target.failItemsUnsupported) throw HealthRouteUnsupportedException()
            return target.itemsState
        }

        override suspend fun saveItems(items: List<HealthItemId>, revision: Long): HealthItemsState {
            target.callsByManager += managerTag to "saveItems"
            target.savedItemCalls += items to revision
            target.staleItemsOnSave?.let { remote ->
                target.staleItemsOnSave = null
                throw HealthItemsStaleException(remote)
            }
            val next = target.itemsState.copy(items = items, revision = revision + 1, saved = true)
            target.itemsState = next
            return next
        }

        override suspend fun intake(days: Int): HealthIntakeSnapshot {
            target.callsByManager += managerTag to "intake"
            if (target.failIntakeUnsupported) throw HealthRouteUnsupportedException()
            return target.intakeSnapshot
        }

        override suspend fun logIntake(draft: HealthIntakeDraft): HealthIntakeMutation {
            target.callsByManager += managerTag to "logIntake"
            target.loggedDrafts += draft
            target.gateLogIntake?.await()
            target.failNextIntakeLog?.let { err ->
                target.failNextIntakeLog = null
                throw err
            }
            val delta = draft.amount ?: 250.0
            val water = target.intakeSnapshot.water.today + if (draft.kind == HealthIntakeKind.WATER) delta else 0.0
            val protein = target.intakeSnapshot.protein.today + if (draft.kind == HealthIntakeKind.PROTEIN) delta else 0.0
            val entry = HealthIntakeEntry(id = draft.id, kind = draft.kind, amount = delta, at = "2026-12-15T10:00:00Z", note = draft.note)
            return HealthIntakeMutation(entry = entry, today = HealthIntakeTotals(water = water, protein = protein))
        }

        override suspend fun undoIntake(id: String): HealthIntakeMutation {
            target.callsByManager += managerTag to "undoIntake"
            target.undoneIds += id
            return HealthIntakeMutation(
                entry = null,
                today = HealthIntakeTotals(water = target.intakeSnapshot.water.today, protein = target.intakeSnapshot.protein.today),
            )
        }

        override suspend fun reports(machineId: String): List<HealthReport> {
            target.callsByManager += managerTag to "reports"
            return target.reportsList
        }

        override suspend fun reportRecord(machineId: String, recordPath: String): String {
            target.callsByManager += managerTag to "record"
            return target.reportRecordText
        }

        override suspend fun deleteReport(machineId: String, name: String) {
            target.callsByManager += managerTag to "deleteReport"
            target.deletedReports += name
            target.reportsList = target.reportsList.filterNot { it.name == name }
        }

        override suspend fun uploadReport(
            machineId: String,
            fileName: String,
            bytes: ByteArray,
            contentType: String,
        ): HealthUploadedFile {
            target.callsByManager += managerTag to "upload"
            return target.uploadResult
        }

        override suspend fun submitWorkoutReport(report: HealthWorkoutUpload): Boolean {
            target.callsByManager += managerTag to "workout"
            target.submittedWorkouts += report
            return true
        }

        override suspend fun memory(): List<HealthMemoryEntry> {
            target.callsByManager += managerTag to "memory"
            return target.memories
        }

        override suspend fun deleteMemory(name: String) {
            target.callsByManager += managerTag to "deleteMemory"
            target.deletedMemories += name
            target.memories = target.memories.filterNot { it.name == name }
        }
    }

    private class FakeTrendsSource(
        var snapshot: HealthTrendsSnapshot = HealthTrendsSnapshot(
            access = HealthTrendsAccessState.PERMISSION_REQUIRED,
            days = 7,
            missingMetrics = listOf(HealthTrendMetricKind.STEPS),
        ),
        var workoutUpload: HealthWorkoutUpload? = null,
    ) : HealthTrendsSource {
        override val permissions: Set<String> = setOf("steps")
        override suspend fun read(days: Int): HealthTrendsSnapshot = snapshot.copy(days = days)
        override suspend fun buildWorkoutUpload(workout: HealthDeviceWorkout): HealthWorkoutUpload? = workoutUpload
    }

    @Test
    fun switchingManagerOrHubResetsRemoteStateCancelsLateResponsesAndFencesUndo() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val storeScope = TestScope(dispatcher)
        val api = FakeHealthApi()
        val trends = FakeTrendsSource()
        val store = HealthSpaceStore(scope = storeScope, trendsSource = trends, uuidGenerator = { "uuid-1" })

        val fullFeatures = setOf("health_items", "health_intake")
        store.bindScope("hub-a", "manager-1", api, fullFeatures, offline = false, fallbackMachineId = "mac-1")
        storeScope.advanceUntilIdle()

        assertEquals("manager-1", store.state.value.scope.managerId)
        assertEquals(500.0, store.state.value.intake!!.water.today, 0.01)
        assertTrue(api.callsByManager.all { it.first == "manager-1" })

        // Log water under manager-1 -> creates Undo action fenced to manager-1's generation.
        store.logWaterCup()
        storeScope.advanceUntilIdle()
        val undoAction = store.state.value.feedback?.undo
        assertNotNull(undoAction)
        assertEquals(750.0, store.state.value.intake!!.water.today, 0.01)

        // Start a slow space load on manager-1, then switch to manager-2 before it completes.
        val gate = CompletableDeferred<Unit>()
        api.gateSpaceLoad = gate
        store.refreshRemote()
        store.bindScope("hub-a", "manager-2", api, fullFeatures, offline = false, fallbackMachineId = "mac-1")
        // Remote state must be wiped immediately on switch.
        assertNull(store.state.value.intake)
        assertNull(store.state.value.reports)
        assertNull(store.state.value.memory)
        assertNull(store.state.value.feedback)

        // Old undo action from manager-1 MUST be ignored under manager-2!
        store.undoIntake(undoAction!!)
        assertTrue(api.undoneIds.isEmpty())

        // Release gate and verify manager-2 data loads cleanly.
        gate.complete(Unit)
        storeScope.advanceUntilIdle()
        assertEquals("manager-2", store.state.value.scope.managerId)
        assertEquals(500.0, store.state.value.intake!!.water.today, 0.01)

        // Switch hub to hub-b -> clears again.
        store.bindScope("hub-b", "manager-2", api, fullFeatures, offline = true, fallbackMachineId = null)
        assertNull(store.state.value.intake)
        assertTrue(store.state.value.offline)
    }

    @Test
    fun itemsEditorHandles409ConflictByAdoptingRemoteStateAndPreservingUnknownIds() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val storeScope = TestScope(dispatcher)
        val api = FakeHealthApi()
        val store = HealthSpaceStore(scope = storeScope, trendsSource = null)

        store.bindScope("hub-a", null, api, setOf("health_items", "health_intake"), offline = false, fallbackMachineId = "mac-1")
        storeScope.advanceUntilIdle()

        store.openItemsEditor()
        assertTrue(store.state.value.editingItems)
        // Reorder protein above water.
        store.moveEditorRow(1, -1)

        // First save triggers 409 with remote revision 6 containing another unknown ID.
        api.staleItemsOnSave = HealthItemsState(
            catalog = api.itemsState.catalog,
            items = listOf(HealthItemId.parse("water"), HealthItemId.parse("future_remote_only"), HealthItemId.parse("protein")),
            revision = 6L,
            saved = true,
        )
        store.saveItemsEditor()
        storeScope.advanceUntilIdle()

        // Editor stays open with conflict flag and adopts remote revision 6.
        assertTrue(store.state.value.editingItems)
        assertTrue(store.state.value.editorConflict)
        assertEquals(6L, store.state.value.itemsState!!.revision)
        assertEquals(6L, store.state.value.editorBase!!.revision)

        // Saving again uses revision 6 and preserves future_remote_only in exact order!
        store.moveEditorRow(1, -1)
        store.saveItemsEditor()
        storeScope.advanceUntilIdle()

        assertFalse(store.state.value.editingItems)
        val lastSaved = api.savedItemCalls.last()
        assertEquals(6L, lastSaved.second)
        assertEquals(listOf("protein", "future_remote_only", "water"), lastSaved.first.map { it.wireValue })
    }

    @Test
    fun failedIntakeLogRollsBackAndRetryReusesExactCallerUuid() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val storeScope = TestScope(dispatcher)
        val api = FakeHealthApi()
        var seq = 0
        val store = HealthSpaceStore(scope = storeScope, trendsSource = null, uuidGenerator = { "client-uuid-${++seq}" })

        store.bindScope("hub-a", null, api, setOf("health_items", "health_intake"), offline = false, fallbackMachineId = "mac-1")
        storeScope.advanceUntilIdle()

        api.failNextIntakeLog = RuntimeException("temporary timeout")
        store.logCustomIntake(HealthIntakeKind.PROTEIN, 25.0, "shake")
        storeScope.advanceUntilIdle()

        // Rolled back to 30g and exposes retry with exact same UUID.
        assertEquals(30.0, store.state.value.intake!!.protein.today, 0.01)
        val retry = store.state.value.feedback?.retry
        assertNotNull(retry)
        assertEquals("client-uuid-1", retry!!.draft.id)

        // Retry succeeds with identical UUID.
        store.retryIntake(retry)
        storeScope.advanceUntilIdle()
        assertEquals(55.0, store.state.value.intake!!.protein.today, 0.01)
        assertEquals(listOf("client-uuid-1", "client-uuid-1"), api.loggedDrafts.map { it.id })
    }

    @Test
    fun oldHub404DegradesGracefullyWithoutBlockingHealthChatsOrTrends() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val storeScope = TestScope(dispatcher)
        val api = FakeHealthApi().apply {
            failItemsUnsupported = true
            failIntakeUnsupported = true
        }
        val trends = FakeTrendsSource()
        val store = HealthSpaceStore(scope = storeScope, trendsSource = trends)

        store.bindScope("hub-old", null, api, features = setOf("health_items", "health_intake"), offline = false, fallbackMachineId = "mac-1")
        storeScope.advanceUntilIdle()

        assertFalse(store.state.value.itemsSupported)
        assertFalse(store.state.value.intakeSupported)
        assertTrue(store.state.value.degraded)
        assertEquals(1, store.state.value.chats?.size)
        assertEquals(HealthTrendsAccessState.PERMISSION_REQUIRED, store.state.value.trends?.access)
    }

    @Test
    fun reportUploadReadDeleteWorkoutSubmitAndMemoryDeleteFlowCorrectly() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val storeScope = TestScope(dispatcher)
        val api = FakeHealthApi()
        val uploadPayload = HealthWorkoutUpload(
            id = "w-1",
            title = "Morning Run",
            activity = HealthWorkoutActivity.RUNNING,
            source = "health_connect",
            start = "2026-12-15T06:00:00Z",
            end = "2026-12-15T06:30:00Z",
            enabledAt = "2026-12-15T00:00:00Z",
            durationSeconds = 1800.0,
        )
        val trends = FakeTrendsSource(
            snapshot = HealthTrendsSnapshot(
                access = HealthTrendsAccessState.AVAILABLE,
                days = 7,
                workouts = listOf(
                    HealthDeviceWorkout(
                        id = "w-1",
                        title = "Morning Run",
                        activity = HealthWorkoutActivity.RUNNING,
                        source = "health_connect",
                        start = "2026-12-15T06:00:00Z",
                        end = "2026-12-15T06:30:00Z",
                        durationSeconds = 1800.0,
                        distanceMeters = 5000.0,
                    ),
                ),
            ),
            workoutUpload = uploadPayload,
        )
        val store = HealthSpaceStore(scope = storeScope, trendsSource = trends)

        store.bindScope("hub-a", null, api, setOf("health_items", "health_intake"), offline = false, fallbackMachineId = "mac-1")
        storeScope.advanceUntilIdle()

        // Open and read report record, then delete it.
        store.openReport(api.reportsList.first())
        storeScope.advanceUntilIdle()
        assertTrue(store.state.value.openReportRecord!!.contains("Annual Physical"))
        store.deleteOpenReport()
        storeScope.advanceUntilIdle()
        assertEquals(listOf("checkup-2026.pdf"), api.deletedReports)
        assertNull(store.state.value.openReport)

        // Upload report quotes path with spaces in prompt.
        var promptSent: String? = null
        store.uploadReport(
            fileName = "annual checkup.pdf",
            bytes = byteArrayOf(1, 2, 3),
            contentType = "application/pdf",
            buildPrompt = { quoted -> "Review $quoted" },
            onUploadedPrompt = { promptSent = it },
        )
        storeScope.advanceUntilIdle()
        assertEquals("Review `reports/annual checkup.pdf`", promptSent)

        // Submit workout report marks it submitted.
        store.submitWorkout(trends.snapshot.workouts.first())
        storeScope.advanceUntilIdle()
        assertTrue("w-1" in store.state.value.submittedWorkoutIds)
        assertEquals(1, api.submittedWorkouts.size)

        // Open & delete health memory entry.
        store.openMemory(api.memories.first())
        store.deleteOpenMemory()
        storeScope.advanceUntilIdle()
        assertEquals(listOf("goals.md"), api.deletedMemories)
        assertTrue(store.state.value.memory.orEmpty().isEmpty())
    }
}

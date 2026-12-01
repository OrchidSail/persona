package persona.core.data

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import persona.core.contracts.Hello
import persona.core.contracts.NavigationEvent
import persona.core.contracts.ServerEvent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.NavigationFetchResult
import persona.core.contracts.api.NavigationPreferencesApi
import persona.core.contracts.api.NavigationSaveResult
import persona.core.contracts.api.NavigationSyncStatus
import persona.core.contracts.api.SidebarPageGroup
import persona.core.contracts.api.SidebarPrefs
import persona.core.domain.navigation.sidebarPrefsToJson
import java.io.IOException

class SidebarNavigationRepositoryTest {
    @get:Rule val temporary = TemporaryFolder()

    private class FakeConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
        override fun reconnect() = Unit
        override fun send(message: JsonObject) = false
    }

    private class FakeNavigationApi(
        var fetch: suspend () -> NavigationFetchResult = { NavigationFetchResult.Loaded(null) },
        var save: suspend (JsonObject) -> NavigationSaveResult = { NavigationSaveResult.Saved(it) },
    ) : NavigationPreferencesApi {
        val puts = mutableListOf<JsonObject>()
        var reads = 0
        override suspend fun readNavigation(): NavigationFetchResult {
            reads++
            return fetch()
        }
        override suspend fun putSidebarPages(pages: JsonObject): NavigationSaveResult {
            puts += pages
            return save(pages)
        }
    }

    private fun withScope(block: suspend (CoroutineScope) -> Unit) = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        try {
            block(scope)
        } finally {
            scope.cancel()
        }
    }

    @Test fun restoresCachedPrefsOnStartupAndSyncsFromHubAndWebSocketPush() = withScope { scope ->
        val disk = ListSnapshotStore(temporary.newFolder())
        val initial = SidebarPrefs(order = listOf("todos", "inbox"), hidden = listOf("kb"))
        val conn1 = FakeConnection()
        val api1 = FakeNavigationApi(
            fetch = { NavigationFetchResult.Unsupported },
            save = { NavigationSaveResult.Unsupported },
        )
        val repo1 = SidebarNavigationRepository(api1, conn1, scope, disk)
        repo1.refresh()
        assertTrue(repo1.update(initial))
        assertEquals(NavigationSyncStatus.LocalOnly, repo1.state.value.syncStatus)

        // Second session restores local cache immediately, then upgrades to hub record on refresh.
        val remote = SidebarPrefs(
            order = listOf("inbox", "todos"),
            hidden = listOf("routines"),
            groups = listOf(SidebarPageGroup("u:work", "Work"), SidebarPageGroup("")),
            assign = mapOf("inbox" to "u:work"),
        )
        val conn2 = FakeConnection()
        val api2 = FakeNavigationApi(fetch = { NavigationFetchResult.Loaded(sidebarPrefsToJson(remote)) })
        val repo2 = SidebarNavigationRepository(api2, conn2, scope, disk)
        repo2.refresh()
        assertEquals(remote, repo2.state.value.prefs)
        assertEquals(NavigationSyncStatus.Synced, repo2.state.value.syncStatus)

        // Live WebSocket navigation event updates state immediately without extra GET.
        withTimeout(5000) { conn2.events.subscriptionCount.first { it > 0 } }
        val pushed = SidebarPrefs(hidden = listOf("health"))
        val readsBeforePush = api2.reads
        conn2.events.emit(NavigationEvent(pages = sidebarPrefsToJson(pushed)))
        withTimeout(5000) { repo2.state.first { it.prefs == pushed } }
        assertEquals(pushed, repo2.state.value.prefs)
        assertEquals(readsBeforePush, api2.reads)
    }

    @Test fun handsOverLocalPrefsWhenHubHasNoRecordYet() = withScope { scope ->
        val disk = ListSnapshotStore(temporary.newFolder())
        val local = SidebarPrefs(hidden = listOf("routines"))
        val localRepo = SidebarNavigationRepository(null, null, scope, disk)
        assertTrue(localRepo.update(local))

        val conn = FakeConnection()
        val api = FakeNavigationApi(fetch = { NavigationFetchResult.Loaded(null) })
        val syncedRepo = SidebarNavigationRepository(api, conn, scope, disk)
        syncedRepo.refresh()
        assertTrue(api.puts.isNotEmpty())
        assertEquals(local, syncedRepo.state.value.prefs)
        assertEquals(NavigationSyncStatus.Synced, syncedRepo.state.value.syncStatus)
    }

    @Test fun readOnly403RevertsOptimisticEditAndReportsReadOnly() = withScope { scope ->
        val disk = ListSnapshotStore(temporary.newFolder())
        val authoritative = SidebarPrefs(hidden = listOf("routines"))
        val conn = FakeConnection()
        val api = FakeNavigationApi(
            fetch = { NavigationFetchResult.Loaded(sidebarPrefsToJson(authoritative)) },
            save = { NavigationSaveResult.ReadOnly },
        )
        val repo = SidebarNavigationRepository(api, conn, scope, disk)
        repo.refresh()
        assertEquals(authoritative, repo.state.value.prefs)

        val ok = repo.update(SidebarPrefs(hidden = listOf("kb")))
        assertFalse(ok)
        assertEquals(authoritative, repo.state.value.prefs)
        assertEquals(NavigationSyncStatus.ReadOnly, repo.state.value.syncStatus)
    }

    @Test fun failedWriteKeepsLocalEditAndRetriesOnReconnectHello() = withScope { scope ->
        val disk = ListSnapshotStore(temporary.newFolder())
        val conn = FakeConnection()
        var failWrite = true
        val api = FakeNavigationApi(
            fetch = { NavigationFetchResult.Loaded(sidebarPrefsToJson(SidebarPrefs.Empty)) },
            save = { pages ->
                if (failWrite) throw IOException("offline")
                NavigationSaveResult.Saved(pages)
            },
        )
        val repo = SidebarNavigationRepository(api, conn, scope, disk)
        repo.refresh()

        val edited = SidebarPrefs(order = listOf("todos", "inbox"), hidden = listOf("health"))
        assertFalse(repo.update(edited))
        assertEquals(edited, repo.state.value.prefs)
        assertEquals(NavigationSyncStatus.Error, repo.state.value.syncStatus)

        // Reconnect hello retries pending upload rather than overwriting with stale remote state.
        withTimeout(5000) { conn.events.subscriptionCount.first { it > 0 } }
        failWrite = false
        conn.events.emit(Hello(hubId = "test-hub", resumed = false))
        withTimeout(5000) { repo.state.first { it.syncStatus == NavigationSyncStatus.Synced } }
        assertEquals(edited, repo.state.value.prefs)
        assertEquals(NavigationSyncStatus.Synced, repo.state.value.syncStatus)
        assertEquals(2, api.puts.size)
    }
}

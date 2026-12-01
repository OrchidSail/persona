package persona.core.data

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.async
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.Serializable
import persona.core.contracts.Hello
import persona.core.contracts.NavigationEvent
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.NavigationFetchResult
import persona.core.contracts.api.NavigationPreferencesApi
import persona.core.contracts.api.NavigationSaveResult
import persona.core.contracts.api.NavigationSyncStatus
import persona.core.contracts.api.SidebarNavigationState
import persona.core.contracts.api.SidebarNavigationStore
import persona.core.contracts.api.SidebarPrefs
import persona.core.domain.navigation.encodeSidebarPrefs
import persona.core.domain.navigation.parseSidebarPrefs
import persona.core.domain.navigation.readSidebarPrefs
import persona.core.domain.navigation.sidebarPrefsChosen
import persona.core.domain.navigation.sidebarPrefsToJson
import java.util.concurrent.atomic.AtomicLong

@Serializable
private data class CachedSidebarNavigation(
    val prefsJson: String = "",
    val pendingUpload: Boolean = false,
)

/**
 * Hub-backed and locally cached sidebar navigation preferences (`GET`/`PUT /api/v1/navigation` + live `navigation`
 * WebSocket events). Restores cached preferences immediately for offline/cold-start rendering, degrades gracefully on
 * older hubs (404/405 -> local-only) and read-only devices (403 -> clear read-only notice, hub state preserved).
 */
class SidebarNavigationRepository(
    private val api: NavigationPreferencesApi?,
    private val connection: HubConnection?,
    scope: CoroutineScope,
    private val snapshots: ListSnapshotStore? = null,
    initialPrefs: SidebarPrefs = SidebarPrefs.Empty,
) : SidebarNavigationStore {
    private val mutableState = MutableStateFlow(
        SidebarNavigationState(
            prefs = initialPrefs,
            syncStatus = if (api == null) NavigationSyncStatus.LocalOnly else NavigationSyncStatus.Unknown,
        ),
    )
    override val state: StateFlow<SidebarNavigationState> = mutableState.asStateFlow()

    private val lock = Mutex()
    private val editSeq = AtomicLong(0L)
    private var lastAuthoritative: SidebarPrefs = initialPrefs
    private var pendingUpload: Boolean = false

    private val restored = scope.async {
        val cached = snapshots.restore<CachedSidebarNavigation>(SNAPSHOT_KEY) ?: return@async
        val prefs = parseSidebarPrefs(cached.prefsJson)
        lastAuthoritative = prefs
        pendingUpload = cached.pendingUpload
        if (editSeq.get() == 0L) {
            mutableState.update { it.copy(prefs = prefs) }
        }
    }

    init {
        if (api != null) {
            scope.launch { quietly { refresh() } }
        }
        connection?.let { conn ->
            scope.launch {
                conn.events.collect { event ->
                    when (event) {
                        is Hello -> if (event.resumed != true && api != null) quietly { refresh() }
                        is NavigationEvent -> event.pages?.let { pages ->
                            quietly { adoptPush(pages) }
                        }
                        else -> Unit
                    }
                }
            }
        }
    }

    override suspend fun refresh() = lock.withLock {
        restored.await()
        val remoteApi = api ?: run {
            mutableState.update { it.copy(syncStatus = NavigationSyncStatus.LocalOnly, errorMessage = null) }
            return@withLock
        }
        val seqAtStart = editSeq.get()
        val fetched = try {
            remoteApi.readNavigation()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            return@withLock
        }
        when (fetched) {
            NavigationFetchResult.Unsupported -> {
                pendingUpload = false
                saveCache(mutableState.value.prefs, pending = false)
                mutableState.update { it.copy(syncStatus = NavigationSyncStatus.LocalOnly, errorMessage = null) }
            }
            is NavigationFetchResult.Loaded -> {
                if (editSeq.get() != seqAtStart) return@withLock
                val remotePages = fetched.pages
                if (pendingUpload) {
                    pushLocked(remoteApi, mutableState.value.prefs, seqAtStart)
                } else if (remotePages != null) {
                    val remotePrefs = readSidebarPrefs(remotePages)
                    lastAuthoritative = remotePrefs
                    if (editSeq.get() != seqAtStart) return@withLock
                    pendingUpload = false
                    saveCache(remotePrefs, pending = false)
                    if (editSeq.get() != seqAtStart) return@withLock
                    mutableState.update {
                        it.copy(prefs = remotePrefs, syncStatus = NavigationSyncStatus.Synced, errorMessage = null)
                    }
                } else if (sidebarPrefsChosen(mutableState.value.prefs)) {
                    // Hand over local preferences once when the hub has no stored record yet (matching Web).
                    lastAuthoritative = SidebarPrefs.Empty
                    pushLocked(remoteApi, mutableState.value.prefs, seqAtStart)
                } else {
                    lastAuthoritative = SidebarPrefs.Empty
                    mutableState.update {
                        it.copy(syncStatus = NavigationSyncStatus.Synced, errorMessage = null)
                    }
                }
            }
        }
    }

    override suspend fun update(prefs: SidebarPrefs): Boolean {
        val seq = editSeq.incrementAndGet()
        mutableState.update { it.copy(prefs = prefs, saving = true, errorMessage = null) }
        return lock.withLock {
            restored.await()
            val remoteApi = api
            if (remoteApi == null) {
                lastAuthoritative = prefs
                pendingUpload = false
                saveCache(prefs, pending = false)
                mutableState.update {
                    it.copy(
                        prefs = if (editSeq.get() == seq) prefs else it.prefs,
                        syncStatus = NavigationSyncStatus.LocalOnly,
                        saving = editSeq.get() != seq,
                        errorMessage = null,
                    )
                }
                return@withLock true
            }
            // If a newer edit is already queued behind us, persist locally and let the latest edit send.
            if (editSeq.get() != seq) {
                saveCache(mutableState.value.prefs, pending = true)
                return@withLock true
            }
            pushLocked(remoteApi, prefs, seq)
        }
    }

    override fun clearError() {
        mutableState.update { it.copy(errorMessage = null) }
    }

    private suspend fun adoptPush(pages: kotlinx.serialization.json.JsonElement) = lock.withLock {
        restored.await()
        if (pendingUpload || mutableState.value.saving) return@withLock
        val remotePrefs = readSidebarPrefs(pages)
        lastAuthoritative = remotePrefs
        saveCache(remotePrefs, pending = false)
        mutableState.update {
            it.copy(prefs = remotePrefs, syncStatus = NavigationSyncStatus.Synced, errorMessage = null)
        }
    }

    private suspend fun pushLocked(
        remoteApi: NavigationPreferencesApi,
        prefs: SidebarPrefs,
        seq: Long,
    ): Boolean {
        saveCache(prefs, pending = true)
        val result = try {
            remoteApi.putSidebarPages(sidebarPrefsToJson(prefs))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            pendingUpload = true
            saveCache(prefs, pending = true)
            mutableState.update {
                it.copy(
                    prefs = if (editSeq.get() == seq) prefs else it.prefs,
                    syncStatus = NavigationSyncStatus.Error,
                    saving = editSeq.get() != seq,
                    errorMessage = failure.message,
                )
            }
            return false
        }
        return when (result) {
            is NavigationSaveResult.Saved -> {
                val settled = result.pages?.let(::readSidebarPrefs) ?: prefs
                lastAuthoritative = settled
                pendingUpload = false
                saveCache(settled, pending = false)
                mutableState.update {
                    it.copy(
                        prefs = if (editSeq.get() == seq) settled else it.prefs,
                        syncStatus = NavigationSyncStatus.Synced,
                        saving = editSeq.get() != seq,
                        errorMessage = null,
                    )
                }
                true
            }
            NavigationSaveResult.Unsupported -> {
                lastAuthoritative = prefs
                pendingUpload = false
                saveCache(prefs, pending = false)
                mutableState.update {
                    it.copy(
                        prefs = if (editSeq.get() == seq) prefs else it.prefs,
                        syncStatus = NavigationSyncStatus.LocalOnly,
                        saving = editSeq.get() != seq,
                        errorMessage = null,
                    )
                }
                true
            }
            NavigationSaveResult.ReadOnly -> {
                pendingUpload = false
                val reverted = lastAuthoritative
                saveCache(reverted, pending = false)
                mutableState.update {
                    it.copy(
                        prefs = reverted,
                        syncStatus = NavigationSyncStatus.ReadOnly,
                        saving = false,
                        errorMessage = null,
                    )
                }
                false
            }
        }
    }

    private suspend fun saveCache(prefs: SidebarPrefs, pending: Boolean) {
        val encoded = if (sidebarPrefsChosen(prefs)) encodeSidebarPrefs(prefs) else ""
        snapshots.save(SNAPSHOT_KEY, CachedSidebarNavigation(prefsJson = encoded, pendingUpload = pending))
    }

    private companion object {
        const val SNAPSHOT_KEY = "sidebar-navigation"
    }
}

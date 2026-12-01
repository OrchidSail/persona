package persona.core.contracts.api

import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject

/**
 * One sidebar group in the user's order (`""` is the built-in Pages group, `"u:<id>"` is a user-created group,
 * and any other id is an extension's `nav_page` group). A null [title] uses the group's default name.
 */
data class SidebarPageGroup(
    val id: String,
    val title: String? = null,
)

/**
 * The user's sidebar page arrangement (`pages` of `GET`/`PUT /api/v1/navigation`, matching `web/src/lib/sidebar-pages.ts`).
 */
data class SidebarPrefs(
    val order: List<String> = emptyList(),
    val shown: List<String> = emptyList(),
    val hidden: List<String> = emptyList(),
    val groups: List<SidebarPageGroup> = emptyList(),
    val assign: Map<String, String> = emptyMap(),
    val removed: List<String> = emptyList(),
) {
    companion object {
        val Empty = SidebarPrefs()
    }
}

/** Sync state between this device and the hub's `/api/v1/navigation` route. */
enum class NavigationSyncStatus {
    /** Not yet checked against the hub (cached or default prefs shown). */
    Unknown,
    /** Synced with the hub across all of the user's devices. */
    Synced,
    /** Older hub (404/405) or local-only mode: saved on this device only. */
    LocalOnly,
    /** Read-only / answer-only device (403): cannot change shared navigation settings on the hub. */
    ReadOnly,
    /** Last write failed transiently (kept locally and retried on reconnect). */
    Error,
}

/** Current sidebar navigation state observed by the sidebar and Settings organizer. */
data class SidebarNavigationState(
    val prefs: SidebarPrefs = SidebarPrefs.Empty,
    val syncStatus: NavigationSyncStatus = NavigationSyncStatus.Unknown,
    val saving: Boolean = false,
    val errorMessage: String? = null,
)

/** Outcome of `GET /api/v1/navigation`. */
sealed interface NavigationFetchResult {
    /** Route supported; [pages] is null when no sidebar arrangement has been stored on the hub yet. */
    data class Loaded(val pages: JsonElement?) : NavigationFetchResult
    /** Hub does not expose `/api/v1/navigation` (HTTP 404 or 405). */
    data object Unsupported : NavigationFetchResult
}

/** Outcome of `PUT /api/v1/navigation` for the `pages` field. */
sealed interface NavigationSaveResult {
    /** Hub stored the change and returned the resulting `pages` payload. */
    data class Saved(val pages: JsonElement?) : NavigationSaveResult
    /** Hub does not expose `/api/v1/navigation` (HTTP 404 or 405). */
    data object Unsupported : NavigationSaveResult
    /** Device lacks write permission on the hub (HTTP 403 / `forbidden`). */
    data object ReadOnly : NavigationSaveResult
}

/** Transport for the hub's `/api/v1/navigation` route (default manager). */
interface NavigationPreferencesApi {
    suspend fun readNavigation(): NavigationFetchResult
    suspend fun putSidebarPages(pages: JsonObject): NavigationSaveResult
}

/** Live sidebar navigation store shared by the sidebar and Settings › Organize sidebar. */
interface SidebarNavigationStore {
    val state: StateFlow<SidebarNavigationState>
    suspend fun refresh()
    suspend fun update(prefs: SidebarPrefs): Boolean
    suspend fun reset(): Boolean = update(SidebarPrefs.Empty)
    fun clearError()
}

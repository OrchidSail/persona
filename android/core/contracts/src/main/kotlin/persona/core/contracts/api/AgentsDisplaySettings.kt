package persona.core.contracts.api

import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

@Serializable
data class AgentsDisplaySettings(
    @SerialName("show_botmux") val showBotmux: Boolean,
    val configured: Boolean,
    @SerialName("use_herdr_tab_name") val useHerdrTabName: Boolean? = null,
    @SerialName("sort_by_activity") val sortByActivity: Boolean? = null,
    val grouping: String? = null,
    val sort: String? = null,
    @SerialName("row_style") val rowStyle: String? = null,
)

interface AgentDisplayApi {
    suspend fun read(): AgentsDisplaySettings
    /** The server returns the winning value even when another client configured it first. */
    suspend fun migrateHidden(): AgentsDisplaySettings
    /** Persists the hub-wide "Use the herdr tab name as the session name" preference (#13899). */
    suspend fun setUseHerdrTabName(enabled: Boolean): AgentsDisplaySettings =
        throw UnsupportedOperationException("Updating use_herdr_tab_name is unsupported")
    /** Persists the hub-wide Agents list grouping (`PUT {"grouping": ...}`, #18750/#18770). */
    suspend fun setGrouping(grouping: String): AgentsDisplaySettings =
        throw UnsupportedOperationException("Updating grouping is unsupported")
    /** Persists the hub-wide Agents list sort (`PUT {"sort": ...}`, #18750/#18770). */
    suspend fun setSort(sort: String): AgentsDisplaySettings =
        throw UnsupportedOperationException("Updating sort is unsupported")
    /** Persists the older hub activity-sort toggle (`PUT {"sort_by_activity": ...}`) when `sort` is omitted (#18750). */
    suspend fun setSortByActivity(enabled: Boolean): AgentsDisplaySettings =
        throw UnsupportedOperationException("Updating sort_by_activity is unsupported")
    /** Persists the hub-wide Agents list row style (`PUT {"row_style": ...}`, #18851/#18770). */
    suspend fun setRowStyle(rowStyle: String): AgentsDisplaySettings =
        throw UnsupportedOperationException("Updating row_style is unsupported")
}

/** Stable pairing identity for the cache; namespace is only the row's identifier in the merged list. */
data class AgentsDisplayHub(val scope: String, val namespace: String?, val selected: Boolean,
    val hello: StateFlow<SocketHello?>, val api: AgentDisplayApi)

fun interface AgentsDisplayHubs {
    fun paired(): Flow<List<AgentsDisplayHub>>
}

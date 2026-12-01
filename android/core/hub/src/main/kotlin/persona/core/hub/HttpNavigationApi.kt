package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.NavigationFetchResult
import persona.core.contracts.api.NavigationPreferencesApi
import persona.core.contracts.api.NavigationSaveResult
import persona.core.contracts.api.RequestManager

/**
 * Hub HTTP transport for `GET`/`PUT /api/v1/navigation` (default manager, docs/protocol/protocol.md "Navigation").
 * Older hubs without the route (404/405) return [NavigationFetchResult.Unsupported] / [NavigationSaveResult.Unsupported],
 * and read-only devices (403) return [NavigationSaveResult.ReadOnly] without breaking the session.
 */
class HttpNavigationApi(
    private val connection: OkHttpHubConnection,
    private val isCurrent: () -> Boolean = { true },
) : NavigationPreferencesApi {

    override suspend fun readNavigation(): NavigationFetchResult = withContext(RequestManager("")) {
        if (!isCurrent()) throw CancellationException("Pairing changed")
        try {
            val raw = connection.request(PATH, "GET").use { response ->
                if (!isCurrent()) throw CancellationException("Pairing changed")
                response.body?.string().orEmpty()
            }
            NavigationFetchResult.Loaded(extractPages(raw))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            if (failure.status == 404 || failure.status == 405) NavigationFetchResult.Unsupported
            else throw failure
        }
    }

    override suspend fun putSidebarPages(pages: JsonObject): NavigationSaveResult = withContext(RequestManager("")) {
        if (!isCurrent()) throw CancellationException("Pairing changed")
        val payload = buildJsonObject { put("pages", pages) }.toString()
        try {
            val raw = connection.request(PATH, "PUT", payload.toRequestBody(JsonMediaType)).use { response ->
                if (!isCurrent()) throw CancellationException("Pairing changed")
                response.body?.string().orEmpty()
            }
            NavigationSaveResult.Saved(extractPages(raw) ?: pages)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            when {
                failure.status == 404 || failure.status == 405 -> NavigationSaveResult.Unsupported
                failure.status == 403 || failure.code == "forbidden" -> NavigationSaveResult.ReadOnly
                else -> throw failure
            }
        }
    }

    private fun extractPages(raw: String) =
        if (raw.isBlank()) null
        else runCatching {
            (JsonCodec.parseToJsonElement(raw) as? JsonObject)?.get("pages")?.takeUnless { it is JsonNull }
        }.getOrNull()

    private companion object {
        const val PATH = "/api/v1/navigation"
        val JsonMediaType = "application/json".toMediaType()
    }
}

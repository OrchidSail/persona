package persona.core.hub

import kotlinx.coroutines.runBlocking
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import org.junit.Assert.*
import org.junit.Test

/** Switch all models is offered from the inheritance catalog's two fields (docs/assistant/model-config.md "Switch all models"). */
class ModelCatalogSwitchAllGateTest {
    private val plain = """{"purposes":[],"providers":[],"default_permission_mode":"default"}"""

    private fun api(answers: Map<String, Pair<Int, String>>, seen: MutableList<String> = mutableListOf()) =
        HttpModelConfiguration { path, method, _, _ ->
            seen += "$method $path"
            val (code, body) = answers[path] ?: (404 to """{"error":"not found"}""")
            Response.Builder().request(Request.Builder().url("https://example.com$path").build()).protocol(Protocol.HTTP_1_1)
                .code(code).message("x").body(body.toResponseBody("application/json".toMediaType())).build()
        }

    @Test fun takesTheGateFromTheInheritanceCatalog() = runBlocking {
        val seen = mutableListOf<String>()
        val catalog = api(mapOf(
            "/api/v1/model-config" to (200 to plain),
            "/api/v1/model-config?view=inheritance" to (200 to """{"layout_version":2,"overrides_revision":"r7","switch_all":true,"purposes":[{"id":"x","unknown":1}]}"""),
        ), seen).catalog()
        assertTrue(catalog.switchAll)
        assertEquals("r7", catalog.overridesRevision)
        assertEquals(listOf("GET /api/v1/model-config", "GET /api/v1/model-config?view=inheritance"), seen)
    }

    @Test fun staysHiddenWhenTheHubDoesNotOfferIt() = runBlocking {
        val off = api(mapOf(
            "/api/v1/model-config" to (200 to plain),
            "/api/v1/model-config?view=inheritance" to (200 to """{"overrides_revision":"r7"}"""),
        )).catalog()
        assertFalse(off.switchAll)
        val noRevision = api(mapOf(
            "/api/v1/model-config" to (200 to plain),
            "/api/v1/model-config?view=inheritance" to (200 to """{"switch_all":true}"""),
        )).catalog()
        assertFalse(noRevision.switchAll)
    }

    @Test fun aFailedGateReadKeepsTheCatalog() = runBlocking {
        val failed = api(mapOf(
            "/api/v1/model-config" to (200 to plain),
            "/api/v1/model-config?view=inheritance" to (500 to """{"error":"boom"}"""),
        )).catalog()
        assertFalse(failed.switchAll)
        assertNull(failed.overridesRevision)
        val garbled = api(mapOf(
            "/api/v1/model-config" to (200 to plain),
            "/api/v1/model-config?view=inheritance" to (200 to "not json"),
        )).catalog()
        assertFalse(garbled.switchAll)
    }
}

package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ModelConfigurationUnsupported
import persona.core.contracts.api.ModelResetOverridesRequest
import persona.core.contracts.api.ModelSwitchAllRequest

class HttpModelBulkTest {
    private fun <T> withModelHub(block: suspend (MockWebServer, HttpModelConfiguration) -> T): T = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            block(server, HttpModelConfiguration { path, method, body, _ ->
                http.newCall(Request.Builder().url(server.url(path)).method(method, body).build()).execute()
            })
        }
    }

    @Test fun modelOverridesAndBulkSwitchRoundTripAnd404Fallback() = withModelHub { server, api ->
        server.enqueue(
            MockResponse().setBody(
                """{"conversation_picks":[{"session_id":"s1","title":"Chat 1","current":{"provider":"launcher.claude","model":"opus"}}],"routine_overrides":[]}""",
            ),
        )
        val overrides = api.modelOverrides()
        assertEquals(1, overrides?.conversationPicks?.size)
        assertEquals("s1", overrides?.conversationPicks?.first()?.sessionId)
        val req1 = server.takeRequest()
        assertEquals("GET", req1.method)
        assertEquals("/api/v1/model-config/overrides", req1.path)

        server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
        assertNull(api.modelOverrides())
        assertEquals("/api/v1/model-config/overrides", server.takeRequest().path)

        server.enqueue(
            MockResponse().setBody(
                """{"dry_run":true,"applied":false,"target":{"provider":"launcher.claude","model":"sonnet"},"purposes":[],"tiers":[],"skipped":[{"purpose_id":"inbox.triage","name":"Screening","code":"incompatible","reason":"API only"}],"conversation_picks":[],"routine_overrides":[]}""",
            ),
        )
        val preview = api.switchAllModels(ModelSwitchAllRequest(provider = "launcher.claude", model = "sonnet", dryRun = true))
        assertTrue(preview.dryRun)
        assertEquals(1, preview.skipped.size)
        val req2 = server.takeRequest()
        assertEquals("POST", req2.method)
        assertEquals("/api/v1/model-config/switch-all", req2.path)
        val body2 = JsonCodec.parseToJsonElement(req2.body.readUtf8()).jsonObject
        assertEquals("launcher.claude", body2["provider"]?.jsonPrimitive?.content)
        assertEquals("sonnet", body2["model"]?.jsonPrimitive?.content)
        assertEquals("true", body2["dry_run"]?.jsonPrimitive?.content)

        server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
        var unsupportedSwitch = false
        try {
            api.switchAllModels(ModelSwitchAllRequest(provider = "launcher.claude", dryRun = true))
        } catch (_: ModelConfigurationUnsupported) {
            unsupportedSwitch = true
        }
        assertTrue(unsupportedSwitch)
        server.takeRequest()

        server.enqueue(
            MockResponse().setBody(
                """{"dry_run":false,"applied":true,"conversation_picks":[{"session_id":"s1","title":"Chat 1","current":{"model":"opus"}}],"routine_overrides":[]}""",
            ),
        )
        val reset = api.resetModelOverrides(ModelResetOverridesRequest(clearConversationPicks = true, clearRoutineOverrides = false, dryRun = false))
        assertTrue(reset.applied)
        assertEquals(1, reset.conversationPicks.size)
        val req3 = server.takeRequest()
        assertEquals("POST", req3.method)
        assertEquals("/api/v1/model-config/reset-overrides", req3.path)
        val body3 = JsonCodec.parseToJsonElement(req3.body.readUtf8()).jsonObject
        assertEquals("true", body3["clear_conversation_picks"]?.jsonPrimitive?.content)
        assertEquals("false", body3["clear_routine_overrides"]?.jsonPrimitive?.content)
        assertEquals("false", body3["dry_run"]?.jsonPrimitive?.content)

        server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
        var unsupportedReset = false
        try {
            api.resetModelOverrides(ModelResetOverridesRequest(dryRun = true))
        } catch (_: ModelConfigurationUnsupported) {
            unsupportedReset = true
        }
        assertTrue(unsupportedReset)
    }
    @Test fun conversationBatchStatusAndRestore() = withModelHub { server, api ->
        server.enqueue(
            MockResponse().setBody(
                """{"batch_id":"b 1","settled":true,"conversations":[{"machine_id":"m1","session_id":"main-1","role":"main","title":"Persona","outcome":"refused","reason":"busy"}]}""",
            ),
        )
        val status = api.bulkConversationBatch("b 1")
        assertEquals("refused", status.conversations.single().outcome)
        assertEquals("busy", status.conversations.single().reason)
        val get = server.takeRequest()
        assertEquals("GET", get.method)
        assertEquals("/api/v1/model-config/switch-all/conversations/b%201", get.path)

        server.enqueue(MockResponse().setBody("""{"batch_id":"b2","restore_of":"b1","settled":false,"conversations":[]}"""))
        val restore = api.restoreBulkConversations("b1")
        assertEquals("b1", restore.restoreOf)
        val post = server.takeRequest()
        assertEquals("POST", post.method)
        assertEquals("/api/v1/model-config/switch-all/restore-conversations", post.path)
        assertEquals("b1", JsonCodec.parseToJsonElement(post.body.readUtf8()).jsonObject["batch_id"]?.jsonPrimitive?.content)

        // A batch the hub does not know is an error to show; a hub without the route is an older hub.
        server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"conversation switch batch not found"}"""))
        var missing: Throwable? = null
        try {
            api.restoreBulkConversations("gone")
        } catch (failure: Throwable) {
            missing = failure
        }
        assertTrue(missing != null && missing !is ModelConfigurationUnsupported)
        server.takeRequest()

        server.enqueue(MockResponse().setResponseCode(404))
        var unsupported = false
        try {
            api.bulkConversationBatch("b1")
        } catch (_: ModelConfigurationUnsupported) {
            unsupported = true
        }
        assertTrue(unsupported)
    }
}

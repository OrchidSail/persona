package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.DirectionModelPinPutRequest
import persona.core.contracts.api.ModelConfigurationUnsupported
import persona.core.contracts.api.ModelResetOverridesRequest
import persona.core.contracts.api.ModelSwitchAllRequest
import persona.core.contracts.api.ModelSwitchMode
import persona.core.contracts.api.ModelSwitchTarget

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
                """{"mode":"balanced","dry_run":true,"applied":false,"target":{"provider":"launcher.claude","model":"sonnet"},"will_create_profile":true,"purposes":[],"tiers":[],"skipped":[{"purpose_id":"inbox.triage","name":"Screening","code":"incompatible","reason":"API only"}],"conversation_picks":[],"pinned_directions_skipped":[{"direction_id":"dir-1","name":"Infra","pin":{"provider":"launcher.codex","model":"gpt-5.4"}}],"routine_overrides":[],"rollback_available":true}""",
            ),
        )
        val preview = api.switchAllModels(
            ModelSwitchAllRequest(
                mode = ModelSwitchMode.Balanced,
                sources = listOf(
                    ModelSwitchTarget(provider = "launcher.claude", model = "sonnet"),
                    ModelSwitchTarget(provider = "launcher.codex", model = "gpt-5.4"),
                ),
                dryRun = true,
            ),
        )
        assertTrue(preview.dryRun)
        assertTrue(preview.willCreateProfile)
        assertEquals(1, preview.skipped.size)
        assertEquals(1, preview.pinnedDirectionsSkipped.size)
        val req2 = server.takeRequest()
        assertEquals("POST", req2.method)
        assertEquals("/api/v1/model-config/switch-all", req2.path)
        val body2 = JsonCodec.parseToJsonElement(req2.body.readUtf8()).jsonObject
        assertEquals("balanced", body2["mode"]?.jsonPrimitive?.content)
        assertEquals(2, body2["sources"]?.jsonArray?.size)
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

    @Test fun v4SwitchSourcesBatchDirectionPinsAndRollbackTargetRoundTrip() = withModelHub { server, api ->
        server.enqueue(
            MockResponse().setBody(
                """{"groups":[{"kind":"native","label":"Local sign-in","hint":"","sources":[{"id":"native:claude","group":"native","provider_id":"launcher.claude","label":"Claude Code","capability":"all_purposes","health":{"state":"ok"},"has_window_quota":true,"selectable":true,"supports_pin":true}]}],"direction_pins":[{"direction_id":"dir/1","name":"Infra","pinned":false,"current":{}}]}""",
            ),
        )
        val sources = api.switchSources()
        assertEquals(1, sources?.groups?.size)
        assertEquals("native:claude", sources?.groups?.first()?.sources?.first()?.id)
        val reqSources = server.takeRequest()
        assertEquals("GET", reqSources.method)
        assertEquals("/api/v1/model-config/switch-sources", reqSources.path)

        server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
        assertNull(api.switchSources())
        server.takeRequest()

        server.enqueue(
            MockResponse().setBody(
                """{"batch_id":"swb_123","mode":"immediate","state":"running","target":{"provider":"launcher.claude"},"total":2,"done":1,"deferred_busy":1,"failed":0,"items":[{"session_id":"s1","title":"Main","role":"main","state":"handed_off"},{"session_id":"s2","title":"Lead","role":"supervisor","state":"deferred_busy"}]}""",
            ),
        )
        val batch = api.switchBatch("swb_123")
        assertEquals("running", batch.state)
        assertEquals(1, batch.deferredBusy)
        assertEquals(2, batch.items.size)
        val reqBatch = server.takeRequest()
        assertEquals("GET", reqBatch.method)
        assertEquals("/api/v1/model-config/switch-batches/swb_123", reqBatch.path)

        server.enqueue(
            MockResponse().setBody(
                """{"directions":[{"direction_id":"dir/1","name":"Infra","pinned":false,"current":{}}]}""",
            ),
        )
        val pins = api.directionModelPins()
        assertEquals(1, pins?.directions?.size)
        val reqPins = server.takeRequest()
        assertEquals("GET", reqPins.method)
        assertEquals("/api/v1/model-config/direction-pins", reqPins.path)

        server.enqueue(
            MockResponse().setBody(
                """{"direction":{"direction_id":"dir/1","name":"Infra","pinned":true,"pin":{"provider":"launcher.claude","model":"opus"},"current":{}},"handoff_state":"deferred_busy"}""",
            ),
        )
        val putRes = api.putDirectionModelPin("dir/1", DirectionModelPinPutRequest(provider = "launcher.claude", model = "opus", effort = "high"))
        assertTrue(putRes.direction.pinned)
        assertEquals("deferred_busy", putRes.handoffState)
        val reqPut = server.takeRequest()
        assertEquals("PUT", reqPut.method)
        assertEquals("/api/v1/model-config/direction-pins/dir%2F1", reqPut.path)
        val putBody = JsonCodec.parseToJsonElement(reqPut.body.readUtf8()).jsonObject
        assertEquals("launcher.claude", putBody["provider"]?.jsonPrimitive?.content)
        assertEquals("opus", putBody["model"]?.jsonPrimitive?.content)
        assertEquals("high", putBody["effort"]?.jsonPrimitive?.content)

        server.enqueue(
            MockResponse().setBody(
                """{"direction":{"direction_id":"dir/1","name":"Infra","pinned":false,"current":{}},"handoff_state":"none"}""",
            ),
        )
        val delRes = api.deleteDirectionModelPin("dir/1")
        assertFalse(delRes.direction.pinned)
        val reqDel = server.takeRequest()
        assertEquals("DELETE", reqDel.method)
        assertEquals("/api/v1/model-config/direction-pins/dir%2F1", reqDel.path)

        server.enqueue(MockResponse().setBody("""{"revision":2,"active":"perf","profiles":[],"events":[]}"""))
        api.rollbackProfileTo("rb-99")
        val reqRb = server.takeRequest()
        assertEquals("POST", reqRb.method)
        assertEquals("/api/v1/model-profiles/rollback", reqRb.path)
        val rbBody = JsonCodec.parseToJsonElement(reqRb.body.readUtf8()).jsonObject
        assertEquals("rb-99", rbBody["id"]?.jsonPrimitive?.content)

        server.enqueue(MockResponse().setBody("""{"revision":3,"active":"perf","profiles":[],"events":[]}"""))
        api.rollbackProfileTo(null)
        val reqRbEmpty = server.takeRequest()
        assertEquals("POST", reqRbEmpty.method)
        assertEquals("/api/v1/model-profiles/rollback", reqRbEmpty.path)
        assertEquals("", reqRbEmpty.body.readUtf8())
    }
}

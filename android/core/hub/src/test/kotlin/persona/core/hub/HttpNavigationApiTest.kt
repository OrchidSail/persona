package persona.core.hub

import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Endpoint
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.NavigationFetchResult
import persona.core.contracts.api.NavigationSaveResult
import persona.core.contracts.api.RequestManager
import java.net.InetAddress
import okhttp3.mockwebserver.MockWebServer

class HttpNavigationApiTest {
    private val loopback = InetAddress.getLoopbackAddress().hostAddress!!

    private fun startHub(
        requests: Channel<RecordedRequest>,
        onNavigation: (RecordedRequest) -> MockResponse,
    ): MockWebServer = MockWebServer().apply {
        dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.path!!.substringBefore('?')
                if (path == "/api/v1/health") return MockResponse().setBody("""{"ok":true,"hub_id":"test-hub"}""")
                if (path == "/api/v1/ws") return MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                    override fun onOpen(webSocket: WebSocket, response: Response) {
                        webSocket.send("""{"type":"hello","hub_id":"test-hub","features":["client_ops"]}""")
                    }
                })
                if (path == "/api/v1/navigation") {
                    requests.trySend(request)
                    return onNavigation(request)
                }
                return MockResponse().setBody("{}")
            }
        }
        start(InetAddress.getLoopbackAddress(), 0)
    }

    private fun connectionFor(server: MockWebServer): OkHttpHubConnection {
        val url = server.url("/").newBuilder().host(loopback).build().toString().trimEnd('/')
        return OkHttpHubConnection(
            HubConnectionConfig("test-hub", null, "nav-token", listOf(Endpoint(url, "name")), "test-device"),
            HubNetwork("online"),
        )
    }

    @Test fun getAndPutRoundTripPagesOnlyAndIgnoreNonDefaultManagerPin() = runBlocking {
        val requests = Channel<RecordedRequest>(Channel.UNLIMITED)
        var storedPagesJson = """{"order":["inbox","todos"],"shown":[],"hidden":["routines"]}"""
        startHub(requests) { req ->
            if (req.method == "PUT") {
                val body = JsonCodec.parseToJsonElement(req.body.clone().readUtf8()) as JsonObject
                storedPagesJson = body["pages"]!!.toString()
                MockResponse().setBody("""{"start":"home","pages":$storedPagesJson}""")
            } else {
                MockResponse().setBody("""{"start":"home","pages":$storedPagesJson}""")
            }
        }.use { server ->
            connectionFor(server).use { conn ->
                withTimeout(5000) { conn.currentHello.first { it != null } }
                val api = HttpNavigationApi(conn)
                // Even when invoked under another manager context, /api/v1/navigation targets the default manager.
                val loaded = withContext(RequestManager("m-other")) { api.readNavigation() }
                assertTrue(loaded is NavigationFetchResult.Loaded)
                val pagesObj = (loaded as NavigationFetchResult.Loaded).pages as JsonObject
                assertEquals(listOf("routines"), (pagesObj["hidden"] as JsonArray).map { (it as JsonPrimitive).content })

                val nextPages = buildJsonObject {
                    put("order", buildJsonArray { add(JsonPrimitive("todos")); add(JsonPrimitive("inbox")) })
                    put("shown", buildJsonArray {})
                    put("hidden", buildJsonArray { add(JsonPrimitive("kb")) })
                }
                val saved = withContext(RequestManager("m-other")) { api.putSidebarPages(nextPages) }
                assertTrue(saved is NavigationSaveResult.Saved)

                val getReq = withTimeout(5000) { requests.receive() }
                val putReq = withTimeout(5000) { requests.receive() }
                assertEquals("GET", getReq.method)
                assertNull(getReq.requestUrl!!.queryParameter("manager"))
                assertEquals("PUT", putReq.method)
                assertNull(putReq.requestUrl!!.queryParameter("manager"))
                val putBody = JsonCodec.parseToJsonElement(putReq.body.readUtf8()) as JsonObject
                assertEquals(setOf("pages"), putBody.keys)
                assertFalse("start" in putBody)
                assertFalse("overview" in putBody)
            }
        }
    }

    @Test fun emptyHubNavigationReturnsNullPages() = runBlocking {
        val requests = Channel<RecordedRequest>(Channel.UNLIMITED)
        startHub(requests) { MockResponse().setBody("{}") }.use { server ->
            connectionFor(server).use { conn ->
                withTimeout(5000) { conn.currentHello.first { it != null } }
                val result = HttpNavigationApi(conn).readNavigation()
                assertEquals(NavigationFetchResult.Loaded(null), result)
            }
        }
    }

    @Test fun oldHub404And405DegradeToUnsupported() = runBlocking {
        val requests = Channel<RecordedRequest>(Channel.UNLIMITED)
        var status = 404
        startHub(requests) { MockResponse().setResponseCode(status).setBody("""{"error":"not found","code":"not_found"}""") }.use { server ->
            connectionFor(server).use { conn ->
                withTimeout(5000) { conn.currentHello.first { it != null } }
                val api = HttpNavigationApi(conn)
                val payload = buildJsonObject {
                    put("order", buildJsonArray {})
                    put("shown", buildJsonArray {})
                    put("hidden", buildJsonArray {})
                }
                assertEquals(NavigationFetchResult.Unsupported, api.readNavigation())
                assertEquals(NavigationSaveResult.Unsupported, api.putSidebarPages(payload))
                status = 405
                assertEquals(NavigationFetchResult.Unsupported, api.readNavigation())
                assertEquals(NavigationSaveResult.Unsupported, api.putSidebarPages(payload))
            }
        }
    }

    @Test fun readOnly403ReturnsReadOnlyWithoutRevokingConnection() = runBlocking {
        val requests = Channel<RecordedRequest>(Channel.UNLIMITED)
        startHub(requests) { req ->
            if (req.method == "PUT") {
                MockResponse().setResponseCode(403)
                    .setBody("""{"error":"only a device with full access may change the start page","code":"forbidden","retryable":false}""")
            } else {
                MockResponse().setBody("""{"pages":{"order":[],"shown":[],"hidden":["routines"]}}""")
            }
        }.use { server ->
            connectionFor(server).use { conn ->
                withTimeout(5000) { conn.currentHello.first { it != null } }
                val api = HttpNavigationApi(conn)
                assertTrue(api.readNavigation() is NavigationFetchResult.Loaded)
                val payload = buildJsonObject {
                    put("order", buildJsonArray {})
                    put("shown", buildJsonArray {})
                    put("hidden", buildJsonArray {})
                }
                assertEquals(NavigationSaveResult.ReadOnly, api.putSidebarPages(payload))
                assertEquals(ConnectionState.Online, conn.state.value)
            }
        }
    }
}

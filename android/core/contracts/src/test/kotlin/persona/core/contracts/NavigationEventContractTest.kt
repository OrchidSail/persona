package persona.core.contracts

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ExtensionUiPlace

class NavigationEventContractTest {
    @Test fun decodesAndRoundTripsNavigationEvent() {
        val raw = """{"type":"navigation","start":"inbox","pages":{"order":["inbox","todos"],"shown":[],"hidden":["routines"]}}"""
        val decoded = ServerEvent.decode(raw) as? NavigationEvent
        assertNotNull(decoded)
        assertEquals("inbox", decoded!!.start)
        val pages = decoded.pages as JsonObject
        assertEquals(listOf("inbox", "todos"), (pages["order"] as JsonArray).map { (it as JsonPrimitive).content })
        assertEquals(listOf("routines"), (pages["hidden"] as JsonArray).map { (it as JsonPrimitive).content })

        val reencoded = JsonCodec.encodeToString(ServerEventSerializer, decoded)
        val roundTripped = ServerEvent.decode(reencoded) as NavigationEvent
        assertEquals(decoded, roundTripped)
    }

    @Test fun decodesPartialNavigationEventWithoutPages() {
        val decoded = ServerEvent.decode("""{"type":"navigation","start":""}""") as NavigationEvent
        assertEquals("", decoded.start)
        assertNull(decoded.pages)
        assertNull(decoded.overview)
    }

    @Test fun decodesExtensionUiPlaceWithOptionalNavGroup() {
        val withGroup = JsonCodec.decodeFromString<ExtensionUiPlace>(
            """{"extension":"finance-ext","id":"budget","title":"Budget","placement":"nav_page","icon":"money","group":{"id":"finance","title":"Money"}}""",
        )
        assertNotNull(withGroup.group)
        assertEquals("finance", withGroup.group!!.id)
        assertEquals("Money", withGroup.group!!.title)

        val withoutGroup = JsonCodec.decodeFromString<ExtensionUiPlace>(
            """{"extension":"example-usage","id":"usage","title":"Usage","placement":"nav_page"}""",
        )
        assertNull(withoutGroup.group)
        assertTrue(withoutGroup.placement == "nav_page")
    }
}

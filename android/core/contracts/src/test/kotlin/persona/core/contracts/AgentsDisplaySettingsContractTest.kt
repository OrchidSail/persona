package persona.core.contracts

import kotlinx.serialization.encodeToString
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.AgentsDisplaySettings
import persona.core.contracts.api.SessionListPage
import persona.core.contracts.api.SpaceOrderRef

class AgentsDisplaySettingsContractTest {
    @Test fun decodesDisplaySettingsFromCurrentFreshAndOlderHubs() {
        val full = JsonCodec.decodeFromString<AgentsDisplaySettings>(
            """{"show_botmux":true,"configured":true,"use_herdr_tab_name":true,"sort_by_activity":true,"show_filter":false,"botmux_owner_union_id":"","grouping":"todo","sort":"updated","row_style":"cards"}""",
        )
        assertEquals(true, full.showBotmux)
        assertEquals(true, full.configured)
        assertEquals(true, full.useHerdrTabName)
        assertEquals(true, full.sortByActivity)
        assertEquals("todo", full.grouping)
        assertEquals("updated", full.sort)
        assertEquals("cards", full.rowStyle)

        val fresh = JsonCodec.decodeFromString<AgentsDisplaySettings>(
            """{"show_botmux":true,"configured":false,"use_herdr_tab_name":false,"sort_by_activity":false,"grouping":"","sort":"","row_style":""}""",
        )
        assertEquals("", fresh.grouping)
        assertEquals("", fresh.sort)
        assertEquals("", fresh.rowStyle)
        assertEquals(false, fresh.sortByActivity)

        val older = JsonCodec.decodeFromString<AgentsDisplaySettings>(
            """{"show_botmux":false,"configured":true}""",
        )
        assertNull(older.useHerdrTabName)
        assertNull(older.sortByActivity)
        assertNull(older.grouping)
        assertNull(older.sort)
        assertNull(older.rowStyle)
    }

    @Test fun decodesSessionListPageSpaceOrderAndToleratesUnexpectedShapes() {
        val valid = JsonCodec.decodeFromString<SessionListPage>(
            """{"sessions":[],"remove":[],"has_more":false,"revision":"r1","total":0,"space_order":[{"machine_id":"box","id":"c"},{"machine_id":"box","id":""}]}""",
        )
        assertEquals(listOf(SpaceOrderRef("box", "c"), SpaceOrderRef("box", "")), valid.spaceOrder)

        val empty = JsonCodec.decodeFromString<SessionListPage>(
            """{"sessions":[],"remove":[],"has_more":false,"revision":"r1","total":0,"space_order":[]}""",
        )
        assertEquals(emptyList<SpaceOrderRef>(), empty.spaceOrder)

        val absent = JsonCodec.decodeFromString<SessionListPage>(
            """{"sessions":[],"remove":[],"has_more":false,"revision":"r1","total":0}""",
        )
        assertNull(absent.spaceOrder)

        val malformedObject = JsonCodec.decodeFromString<SessionListPage>(
            """{"sessions":[],"remove":[],"has_more":false,"revision":"r1","total":0,"space_order":{"box":"c"}}""",
        )
        assertEquals("r1", malformedObject.revision)
        assertNull(malformedObject.spaceOrder)

        val malformedElement = JsonCodec.decodeFromString<SessionListPage>(
            """{"sessions":[],"remove":[],"has_more":false,"revision":"r1","total":0,"space_order":[{"machine_id":42,"id":"c"}]}""",
        )
        assertEquals("r1", malformedElement.revision)
        assertNull(malformedElement.spaceOrder)
    }

    @Test fun decodesSessionsListSpaceOrderHintTolerantly() {
        assertEquals(
            SessionsListEvent("r1", spaceOrder = true),
            ServerEvent.decode("""{"type":"sessions_list","revision":"r1","space_order":true}"""),
        )
        assertEquals(
            SessionsListEvent("r1", spaceOrder = false),
            ServerEvent.decode("""{"type":"sessions_list","revision":"r1","space_order":false}"""),
        )
        assertEquals(
            SessionsListEvent("r1", spaceOrder = false),
            ServerEvent.decode("""{"type":"sessions_list","revision":"r1"}"""),
        )
        assertEquals(
            SessionsListEvent("r1", spaceOrder = false),
            ServerEvent.decode("""{"type":"sessions_list","revision":"r1","space_order":"yes"}"""),
        )
        val encoded = JsonCodec.encodeToString<ServerEvent>(SessionsListEvent("r2", spaceOrder = true))
        assertEquals(SessionsListEvent("r2", spaceOrder = true), ServerEvent.decode(encoded))
    }
}

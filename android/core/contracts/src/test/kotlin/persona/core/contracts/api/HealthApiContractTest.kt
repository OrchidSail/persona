package persona.core.contracts.api

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.HealthIntakeEvent
import persona.core.contracts.HealthItemsEvent
import persona.core.contracts.ServerEvent

class HealthApiContractTest {

    @Test
    fun closedSetEnumsFallBackToUnknownForUnrecognizedWireValues() {
        assertEquals(HealthItemKind.UNKNOWN, HealthItemKind.fromWire("sleep_stages_v2"))
        assertEquals(HealthItemKind.UNKNOWN, HealthItemKind.fromWire(null))
        assertEquals(HealthItemKind.WATER, HealthItemKind.fromWire("water"))
        assertEquals(HealthItemKind.PROTEIN, HealthItemKind.fromWire("PROTEIN"))

        assertEquals(HealthItemSource.UNKNOWN, HealthItemSource.fromWire("wear_os_future"))
        assertEquals(HealthItemSource.UNKNOWN, HealthItemSource.fromWire(""))
        assertEquals(HealthItemSource.PERSONA, HealthItemSource.fromWire("persona"))
        assertEquals(HealthItemSource.APPLE_HEALTH, HealthItemSource.fromWire("apple_health"))

        assertEquals(HealthIntakeKind.UNKNOWN, HealthIntakeKind.fromWire("caffeine"))
        assertEquals(HealthIntakeKind.UNKNOWN, HealthIntakeKind.fromWire(null))
        assertEquals(HealthIntakeKind.WATER, HealthIntakeKind.fromWire("water"))
        assertEquals(HealthIntakeKind.PROTEIN, HealthIntakeKind.fromWire("protein"))

        assertEquals(HealthReportKind.UNKNOWN, HealthReportKind.fromWire("dexa_scan"))
        assertEquals(HealthReportKind.CHECKUP, HealthReportKind.fromWire("checkup"))
        assertEquals(HealthReportKind.WORKOUT, HealthReportKind.fromWire("workout"))

        assertEquals(HealthReportStatus.UNKNOWN, HealthReportStatus.fromWire("archived"))
        assertEquals(HealthReportStatus.RECORDED, HealthReportStatus.fromWire("recorded"))
        assertEquals(HealthReportStatus.UNRECORDED, HealthReportStatus.fromWire("unrecorded"))

        assertEquals(HealthTrendMetricKind.UNKNOWN, HealthTrendMetricKind.fromWire("vo2_max"))
        assertEquals(HealthTrendMetricKind.STEPS, HealthTrendMetricKind.fromWire("steps"))
        assertEquals(HealthTrendMetricKind.HEART_RATE, HealthTrendMetricKind.fromWire("heart_rate"))

        assertEquals(HealthTrendsAccessState.UNKNOWN, HealthTrendsAccessState.fromWire("revoked_v2"))
        assertEquals(HealthTrendsAccessState.PERMISSION_REQUIRED, HealthTrendsAccessState.fromWire("permission_required"))

        assertEquals(HealthStrengthStatus.UNKNOWN, HealthStrengthStatus.fromWire("paused"))
        assertEquals(HealthStrengthStatus.AVAILABLE, HealthStrengthStatus.fromWire("available"))

        assertEquals(HealthWorkoutActivity.UNKNOWN, HealthWorkoutActivity.fromWire("rowing"))
        assertEquals(HealthWorkoutActivity.RUNNING, HealthWorkoutActivity.fromWire("running"))
    }

    @Test
    fun healthItemIdPreservesUnknownWireIdentifiersLosslessly() {
        val water = HealthItemId.parse("water")
        val future = HealthItemId.parse("glucose_cgm")
        assertEquals(HealthItemKind.WATER, water.kind)
        assertEquals("water", water.wireValue)
        assertFalse(water.kind == HealthItemKind.UNKNOWN)

        assertEquals(HealthItemKind.UNKNOWN, future.kind)
        assertEquals("glucose_cgm", future.wireValue)
        assertTrue(future.kind == HealthItemKind.UNKNOWN)
    }

    @Test
    fun mergeItemsPreservesUnknownAndHiddenPlatformIdsInOriginalPositions() {
        val supported = setOf(HealthItemKind.WATER, HealthItemKind.PROTEIN)
        val state = HealthItemsState(
            catalog = listOf(
                HealthCatalogItem(HealthItemId.parse("water"), HealthItemSource.PERSONA),
                HealthCatalogItem(HealthItemId.parse("protein"), HealthItemSource.PERSONA),
                HealthCatalogItem(HealthItemId.parse("activity"), HealthItemSource.APPLE_HEALTH),
            ),
            items = listOf(
                HealthItemId.parse("water"),
                HealthItemId.parse("future_ketones"),
                HealthItemId.parse("activity"),
                HealthItemId.parse("protein"),
                HealthItemId.parse("future_bp"),
            ),
            revision = 1L,
            saved = true,
        )
        val offered = HealthDomain.offeredItems(state, supported)
        assertEquals(listOf(HealthItemId.parse("water"), HealthItemId.parse("protein")), offered)

        // User reorders protein before water in the Today editor.
        val merged = HealthDomain.mergeItems(
            stored = state.items,
            shown = listOf(HealthItemId.parse("protein"), HealthItemId.parse("water")),
            supportedKinds = supported,
        )
        assertEquals(
            listOf("protein", "future_ketones", "activity", "water", "future_bp"),
            merged.map { it.wireValue },
        )

        // User hides water while keeping protein enabled -> unknown and hidden platform IDs still remain intact.
        val mergedHideWater = HealthDomain.mergeItems(
            stored = state.items,
            shown = listOf(HealthItemId.parse("protein")),
            supportedKinds = supported,
        )
        assertEquals(
            listOf("protein", "future_ketones", "activity", "future_bp"),
            mergedHideWater.map { it.wireValue },
        )
    }

    @Test
    fun intakeAmountParsingAndGoalRatioEnforceBounds() {
        assertEquals(250.0, HealthDomain.parseIntakeAmount("250", HealthIntakeKind.WATER))
        assertEquals(30.5, HealthDomain.parseIntakeAmount(" 30.5 ", HealthIntakeKind.PROTEIN))
        assertNull(HealthDomain.parseIntakeAmount("0", HealthIntakeKind.WATER))
        assertNull(HealthDomain.parseIntakeAmount("6000", HealthIntakeKind.WATER))
        assertNull(HealthDomain.parseIntakeAmount("600", HealthIntakeKind.PROTEIN))
        assertNull(HealthDomain.parseIntakeAmount("abc", HealthIntakeKind.PROTEIN))
        assertNull(HealthDomain.parseIntakeAmount("100", HealthIntakeKind.UNKNOWN))

        assertEquals(0f, HealthDomain.goalRatio(0.0, 2000), 0.001f)
        assertEquals(0.5f, HealthDomain.goalRatio(1000.0, 2000), 0.001f)
        assertEquals(1f, HealthDomain.goalRatio(3200.0, 2000), 0.001f)
    }

    @Test
    fun parseMemoryEntriesDropsIndexAndReadsFrontmatter() {
        val entries = HealthDomain.parseMemoryEntries(
            listOf(
                MemoryFile(name = "MEMORY.md", content = "# Index\n- goals.md", updatedAt = "2026-12-01T00:00:00Z"),
                MemoryFile(
                    name = "goals.md",
                    content = """
                        ---
                        name: Hydration target
                        description: Aim for 2.2 L daily
                        ---
                        Drink steadily in the morning.
                    """.trimIndent(),
                    updatedAt = "2026-12-10T08:00:00Z",
                ),
                MemoryFile(
                    name = "knee-history.md",
                    content = "# Left knee\nNo pain since autumn.",
                    updatedAt = null,
                ),
            ),
        )
        assertEquals(2, entries.size)
        assertEquals("Hydration target", entries[0].title)
        assertEquals("Aim for 2.2 L daily", entries[0].detail)
        assertEquals("Drink steadily in the morning.", entries[0].body)
        assertEquals("Left knee", entries[1].title)
        assertEquals("No pain since autumn.", entries[1].detail)
    }

    @Test
    fun serverEventDecodesHealthIntakeAndHealthItemsEvents() {
        val intakeEvent = ServerEvent.decode("""{"type":"health_intake"}""")
        assertEquals(HealthIntakeEvent, intakeEvent)

        val itemsEvent = ServerEvent.decode("""{"type":"health_items","revision":7}""")
        assertEquals(HealthItemsEvent(revision = 7L), itemsEvent)
    }

    @Test
    fun quoteUploadedPathQuotesPathsWithSpaces() {
        assertEquals("reports/checkup.pdf", HealthDomain.quoteUploadedPath("reports/checkup.pdf"))
        assertEquals("`reports/annual checkup.pdf`", HealthDomain.quoteUploadedPath("reports/annual checkup.pdf"))
    }
}

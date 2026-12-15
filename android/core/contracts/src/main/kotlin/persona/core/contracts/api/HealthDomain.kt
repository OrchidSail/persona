package persona.core.contracts.api

import kotlin.math.min

/**
 * Pure domain helpers for the Health space (`docs/assistant/health.md`):
 * item-order merging that preserves unknown & hidden IDs, intake input parsing,
 * goal ratios, and Health memory frontmatter parsing.
 */
object HealthDomain {
    const val WATER_MIN_ML = 1.0
    const val WATER_MAX_ML = 3000.0
    const val PROTEIN_MIN_G = 0.1
    const val PROTEIN_MAX_G = 200.0
    const val MAX_REPORT_UPLOAD_BYTES = 25L * 1024L * 1024L

    private val DECIMAL_ONE_PLACE = Regex("^\\d+(\\.\\d)?$")
    private val FRONTMATTER = Regex("^---\\r?\\n([\\s\\S]*?)\\r?\\n---\\r?\\n?")

    /** Items from [state] that this client can display and that exist in the catalog, in stored order. */
    fun shownItems(
        state: HealthItemsState,
        supportedKinds: Set<HealthItemKind>,
    ): List<HealthItemId> {
        val catalogWire = state.catalog.map { it.id.wireValue }.toSet()
        return state.items.filter { it.kind in supportedKinds && it.wireValue in catalogWire }
    }

    /** Items offered by the editor, in catalog order. */
    fun offeredItems(
        state: HealthItemsState,
        supportedKinds: Set<HealthItemKind>,
    ): List<HealthItemId> = state.catalog.map { it.id }.filter { it.kind in supportedKinds }

    /**
     * Merges edited [shown] items back into [stored] while preserving every item outside [supportedKinds]
     * (including [HealthItemKind.UNKNOWN] future IDs and platform-only items such as `activity`)
     * in their exact original order and positions (mirrors Web `mergeItems`).
     */
    fun mergeItems(
        stored: List<HealthItemId>,
        shown: List<HealthItemId>,
        supportedKinds: Set<HealthItemKind>,
    ): List<HealthItemId> {
        val queue = ArrayDeque(shown.distinctBy { it.wireValue })
        val out = mutableListOf<HealthItemId>()
        var lastSupportedIndex = -1
        for (item in stored) {
            if (item.kind !in supportedKinds) {
                out += item
                continue
            }
            val fill = queue.removeFirstOrNull()
            if (fill != null) {
                out += fill
                lastSupportedIndex = out.lastIndex
            }
        }
        if (queue.isNotEmpty()) {
            out.addAll(lastSupportedIndex + 1, queue)
        }
        return out
    }

    /** Validates a typed intake amount: 1–3000 ml for water, 0.1–200 g for protein, at most one decimal place. */
    fun parseIntakeAmount(raw: String, kind: HealthIntakeKind): Double? {
        if (kind == HealthIntakeKind.UNKNOWN) return null
        val normalized = raw.trim().replace(',', '.')
        if (!DECIMAL_ONE_PLACE.matches(normalized)) return null
        val value = normalized.toDoubleOrNull() ?: return null
        val (minValue, maxValue) = when (kind) {
            HealthIntakeKind.WATER -> WATER_MIN_ML to WATER_MAX_ML
            HealthIntakeKind.PROTEIN -> PROTEIN_MIN_G to PROTEIN_MAX_G
            HealthIntakeKind.UNKNOWN -> return null
        }
        return value.takeIf { it in minValue..maxValue }
    }

    /** Goal completion ratio in `[0f, 1f]`. */
    fun goalRatio(today: Double, goal: Int): Float =
        if (goal > 0 && today > 0.0) min(1.0, today / goal.toDouble()).toFloat() else 0f

    /**
     * Parses raw memory files from `GET /api/v1/assistant/memory?space=health` into displayable entries,
     * omitting the `MEMORY.md` index file and stripping optional YAML frontmatter (mirrors Web `memoryEntries`).
     */
    fun parseMemoryEntries(files: List<MemoryFile>): List<HealthMemoryEntry> =
        files.filterNot { it.name.equals("MEMORY.md", ignoreCase = true) }
            .map { parseMemoryEntry(it.name, it.content, it.updatedAt.orEmpty()) }

    fun parseMemoryEntry(name: String, content: String, updatedAt: String = ""): HealthMemoryEntry {
        var frontTitle: String? = null
        var frontDesc: String? = null
        var body = content
        val match = FRONTMATTER.find(content)
        if (match != null) {
            val header = match.groupValues[1]
            body = content.substring(match.range.last + 1).trimStart()
            for (line in header.lines()) {
                val sep = line.indexOf(':')
                if (sep <= 0) continue
                val key = line.substring(0, sep).trim().lowercase()
                val value = line.substring(sep + 1).trim().trim('"', '\'')
                if (value.isEmpty()) continue
                when (key) {
                    "name", "title" -> if (frontTitle == null) frontTitle = value
                    "description" -> if (frontDesc == null) frontDesc = value
                }
            }
        }
        val cleanBody = body.trim()
        val lines = cleanBody.lines().map { it.trim() }.filter { it.isNotEmpty() }
        val heading = lines.firstOrNull()?.takeIf { it.startsWith("#") }?.trimStart('#')?.trim()
        val fallbackTitle = name.substringBeforeLast('.').replace('-', ' ').replace('_', ' ').trim().ifEmpty { name }
        val title = frontTitle ?: heading?.takeIf { it.isNotEmpty() } ?: fallbackTitle
        val detail = frontDesc ?: lines.firstOrNull { !it.startsWith("#") }.orEmpty()
        return HealthMemoryEntry(
            name = name,
            title = title,
            detail = detail,
            body = cleanBody,
            updatedAt = updatedAt,
        )
    }

    /** Shell-safe quoting of uploaded report paths for the initial Health conversation prompt. */
    fun quoteUploadedPath(path: String): String =
        if (path.any { it.isWhitespace() || it == '"' || it == '\'' }) "`$path`" else path
}

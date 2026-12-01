package persona.core.domain.navigation

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.SidebarPageGroup
import persona.core.contracts.api.SidebarPrefs
import kotlin.random.Random

/**
 * How many extension pages stay in the main sidebar list by default before later ones wait under More
 * (matching `EXTENSION_CAP` in `web/src/lib/sidebar-pages.ts`).
 */
const val SIDEBAR_EXTENSION_CAP = 3

/** The page that is never hidden or moved out of the default Pages group (`LOCKED` in Web). */
const val SIDEBAR_LOCKED_PAGE = "settings"

/** Server-enforced bounds (`server/internal/assistant/navigation.go`). */
const val SIDEBAR_PAGES_MAX = 256
const val SIDEBAR_GROUPS_MAX = 32
const val SIDEBAR_GROUP_TITLE_MAX = 40

private val SidebarPageKeyPattern =
    Regex("""^(?:[a-z][a-z0-9-]{0,63}|p:[^/\u0000-\u0020\u007f]{1,128}/[^/\u0000-\u0020\u007f]{1,128})$""")
private val SidebarGroupIdPattern =
    Regex("""^(?:u:[a-z0-9]{1,16}|[a-z][a-z0-9-]{0,31})$""")

/** Whether [key] identifies an extension `nav_page` (`p:<extension>/<page>`). */
fun isExtensionSidebarPage(key: String): Boolean = key.startsWith("p:")

/** Converts an Android sidebar item key (including `extension:<ext>/<id>`) to its `/api/v1/navigation` page key. */
fun canonicalSidebarPageKey(key: String): String =
    if (key.startsWith("extension:")) "p:" + key.removePrefix("extension:") else key

fun isValidSidebarPageKey(key: String): Boolean = key.isNotEmpty() && SidebarPageKeyPattern.matches(key)

fun isValidSidebarGroupId(id: String): Boolean = id.isEmpty() || SidebarGroupIdPattern.matches(id)

/** Clamps [text] to at most [maxCodePoints] Unicode code points (matching Go `utf8.RuneCountInString`). */
internal fun clampCodePoints(text: String, maxCodePoints: Int): String {
    if (maxCodePoints <= 0 || text.isEmpty()) return ""
    var codePoints = 0
    var index = 0
    while (index < text.length && codePoints < maxCodePoints) {
        index += Character.charCount(text.codePointAt(index))
        codePoints++
    }
    return if (index >= text.length) text else text.substring(0, index)
}

private fun JsonElement?.asNonEmptyStrings(): List<String> {
    val array = this as? JsonArray ?: return emptyList()
    return array.mapNotNull { item ->
        (item as? JsonPrimitive)?.takeIf { it.isString }?.content?.takeIf { it.isNotEmpty() }
    }
}

/**
 * Decodes [element] as `SidebarPrefs`, tolerating missing, unknown (including legacy `more`), or malformed fields
 * (`readPrefs` in `web/src/lib/sidebar-pages.ts`).
 */
fun readSidebarPrefs(element: JsonElement?): SidebarPrefs {
    val obj = element as? JsonObject ?: return SidebarPrefs.Empty
    val order = obj["order"].asNonEmptyStrings()
    val shown = obj["shown"].asNonEmptyStrings()
    val hidden = obj["hidden"].asNonEmptyStrings()
    val groups = (obj["groups"] as? JsonArray).orEmpty().mapNotNull { item ->
        val groupObj = item as? JsonObject ?: return@mapNotNull null
        val id = (groupObj["id"] as? JsonPrimitive)?.takeIf { it.isString }?.content ?: return@mapNotNull null
        val title = (groupObj["title"] as? JsonPrimitive)?.takeIf { it.isString }?.content?.takeIf { it.isNotEmpty() }
        SidebarPageGroup(id = id, title = title)
    }
    val assign = buildMap<String, String> {
        val assignObj = obj["assign"] as? JsonObject ?: return@buildMap
        for ((key, value) in assignObj) {
            val groupId = (value as? JsonPrimitive)?.takeIf { it.isString }?.content ?: continue
            put(key, groupId)
        }
    }
    val removed = obj["removed"].asNonEmptyStrings()
    return SidebarPrefs(
        order = order,
        shown = shown,
        hidden = hidden,
        groups = groups,
        assign = assign,
        removed = removed,
    )
}

/** Parses raw JSON into [SidebarPrefs]; unreadable or malformed input yields [SidebarPrefs.Empty]. */
fun parseSidebarPrefs(raw: String?): SidebarPrefs {
    if (raw.isNullOrBlank()) return SidebarPrefs.Empty
    return runCatching { readSidebarPrefs(JsonCodec.parseToJsonElement(raw)) }.getOrDefault(SidebarPrefs.Empty)
}

/**
 * Encodes [prefs] to the exact wire shape accepted by `PUT /api/v1/navigation` (`pages` object):
 * always includes `order`, `shown`, and `hidden` arrays, omits empty optional fields, and respects server limits.
 */
fun sidebarPrefsToJson(prefs: SidebarPrefs): JsonObject {
    fun cleanKeys(keys: List<String>): List<String> =
        keys.asSequence().filter(::isValidSidebarPageKey).distinct().take(SIDEBAR_PAGES_MAX).toList()

    val order = cleanKeys(prefs.order)
    val shown = cleanKeys(prefs.shown)
    val hidden = cleanKeys(prefs.hidden)
    val seenGroups = LinkedHashSet<String>()
    val groups = prefs.groups.mapNotNull { g ->
        if (!isValidSidebarGroupId(g.id) || !seenGroups.add(g.id)) return@mapNotNull null
        val title = g.title?.trim()?.let { clampCodePoints(it, SIDEBAR_GROUP_TITLE_MAX) }?.takeIf { it.isNotEmpty() }
        if (g.id.startsWith("u:") && title == null) return@mapNotNull null
        SidebarPageGroup(g.id, title)
    }.take(SIDEBAR_GROUPS_MAX)
    val assign = prefs.assign.entries.asSequence()
        .filter { (k, v) -> isValidSidebarPageKey(k) && isValidSidebarGroupId(v) }
        .take(SIDEBAR_PAGES_MAX)
        .associate { it.key to it.value }
    val removed = prefs.removed.asSequence()
        .filter { it.isNotEmpty() && !it.startsWith("u:") && isValidSidebarGroupId(it) }
        .distinct()
        .take(SIDEBAR_GROUPS_MAX)
        .toList()

    return buildJsonObject {
        put("order", buildJsonArray { order.forEach { add(JsonPrimitive(it)) } })
        put("shown", buildJsonArray { shown.forEach { add(JsonPrimitive(it)) } })
        put("hidden", buildJsonArray { hidden.forEach { add(JsonPrimitive(it)) } })
        if (groups.isNotEmpty()) {
            put("groups", buildJsonArray {
                groups.forEach { g ->
                    add(buildJsonObject {
                        put("id", g.id)
                        g.title?.let { put("title", it) }
                    })
                }
            })
        }
        if (assign.isNotEmpty()) {
            put("assign", buildJsonObject { assign.forEach { (k, v) -> put(k, v) } })
        }
        if (removed.isNotEmpty()) {
            put("removed", buildJsonArray { removed.forEach { add(JsonPrimitive(it)) } })
        }
    }
}

fun encodeSidebarPrefs(prefs: SidebarPrefs): String = sidebarPrefsToJson(prefs).toString()

/** Whether [prefs] holds any user customization at all (`chosen` in `web/src/lib/sidebar-pages.ts`). */
fun sidebarPrefsChosen(prefs: SidebarPrefs): Boolean =
    prefs.order.isNotEmpty() ||
        prefs.shown.isNotEmpty() ||
        prefs.hidden.isNotEmpty() ||
        prefs.groups.isNotEmpty() ||
        prefs.removed.isNotEmpty() ||
        prefs.assign.isNotEmpty()

/**
 * Returns [keys] in the user's [order]. Any key absent from [order] (a newly added page or extension) is inserted
 * immediately before the first subsequent default key already present in [order], so new extensions land before
 * Settings as they would by default (`ordered` in `web/src/lib/sidebar-pages.ts`).
 */
fun orderedSidebarPages(keys: List<String>, order: List<String>): List<String> {
    val present = keys.toSet()
    val out = mutableListOf<String>()
    val seenOrder = LinkedHashSet<String>()
    for (k in order) {
        if (k in present && seenOrder.add(k)) out.add(k)
    }
    val known = out.toSet()
    keys.forEachIndexed { index, key ->
        if (key in known) return@forEachIndexed
        val next = keys.subList(index + 1, keys.size).firstOrNull { it in known }
        val targetIndex = if (next == null) out.size else out.indexOf(next)
        out.add(targetIndex, key)
    }
    return out
}

/**
 * Computes which [keys] remain visible in the main sidebar list vs waiting under More (`inList` in Web):
 * Settings is always included; explicit `hidden` / `shown` choices override defaults; undecided built-in pages stay
 * shown; undecided extension pages stay shown until [SIDEBAR_EXTENSION_CAP] extension pages are in the list.
 */
fun inSidebarList(keys: List<String>, prefs: SidebarPrefs): Set<String> {
    val shown = prefs.shown.toSet()
    val hidden = prefs.hidden.toSet()
    var extensions = keys.count { isExtensionSidebarPage(it) && it in shown && it !in hidden }
    val out = LinkedHashSet<String>()
    for (k in keys) {
        when {
            k == SIDEBAR_LOCKED_PAGE -> out.add(k)
            k in hidden -> Unit
            k in shown -> out.add(k)
            !isExtensionSidebarPage(k) -> out.add(k)
            extensions < SIDEBAR_EXTENSION_CAP -> {
                out.add(k)
                extensions++
            }
        }
    }
    return out
}

/** Split of pages into the main sidebar list and what waits under More, both in user order. */
data class ArrangedSidebarPages<T>(
    val shown: List<T>,
    val more: List<T>,
)

fun <T> arrangeSidebarPages(
    pages: List<T>,
    prefs: SidebarPrefs,
    keyOf: (T) -> String,
): ArrangedSidebarPages<T> {
    val byKey = LinkedHashMap<String, T>(pages.size)
    for (page in pages) byKey[keyOf(page)] = page
    val keys = orderedSidebarPages(pages.map(keyOf), prefs.order)
    val listed = inSidebarList(keys, prefs)
    val all = keys.mapNotNull(byKey::get)
    return ArrangedSidebarPages(
        shown = all.filter { keyOf(it) in listed },
        more = all.filter { keyOf(it) !in listed },
    )
}

/** One rendered sidebar group and its ordered visible pages. */
data class SidebarPageSection<T>(
    val id: String,
    val title: String?,
    val pages: List<T>,
)

/** Grouped visible pages in user group order plus overflow/hidden pages waiting under More. */
data class ArrangedSidebarSections<T>(
    val sections: List<SidebarPageSection<T>>,
    val more: List<T>,
)

/**
 * Computes the sidebar groups in the user's order with resolved titles (`pageGroups` in `web/src/lib/sidebar-pages.ts`):
 * Pages (`""`) first unless moved, user groups (`u:*`), and non-removed extension groups.
 */
fun <T> sidebarPageGroups(
    pages: List<T>,
    prefs: SidebarPrefs,
    groupOf: (T) -> SidebarPageGroup?,
): List<SidebarPageGroup> {
    val removed = prefs.removed.toSet()
    val named = LinkedHashMap<String, String>()
    for (page in pages) {
        val group = groupOf(page) ?: continue
        if (group.id.isNotEmpty() && group.id !in removed && group.id !in named) {
            named[group.id] = group.title.orEmpty()
        }
    }
    val out = mutableListOf<SidebarPageGroup>()
    fun add(id: String, title: String?) {
        if (out.none { it.id == id }) {
            out.add(SidebarPageGroup(id, title?.takeIf { it.isNotEmpty() }))
        }
    }
    if (prefs.groups.none { it.id == "" }) add("", null)
    for (g in prefs.groups) {
        if (g.id == "" || g.id.startsWith("u:") || g.id in named) {
            add(g.id, g.title?.trim()?.takeIf { it.isNotEmpty() } ?: named[g.id])
        }
    }
    for ((id, title) in named) add(id, title)
    return out
}

/**
 * Splits [pages] into their resolved groups in order, plus the pages waiting under More (`arrangeSections` in Web).
 * Settings always stays in the default Pages (`""`) group.
 */
fun <T> arrangeSidebarSections(
    pages: List<T>,
    prefs: SidebarPrefs,
    keyOf: (T) -> String,
    groupOf: (T) -> SidebarPageGroup?,
): ArrangedSidebarSections<T> {
    val arranged = arrangeSidebarPages(pages, prefs, keyOf)
    val groups = sidebarPageGroups(pages, prefs, groupOf)
    val ids = groups.map { it.id }.toSet()
    fun resolvedGroup(page: T): String {
        val key = keyOf(page)
        if (key == SIDEBAR_LOCKED_PAGE) return ""
        val moved = prefs.assign[key]
        if (moved != null && moved in ids) return moved
        val extGroup = groupOf(page)?.id
        if (extGroup != null && extGroup in ids) return extGroup
        return ""
    }
    val sections = groups.map { g ->
        SidebarPageSection(g.id, g.title, arranged.shown.filter { resolvedGroup(it) == g.id })
    }
    return ArrangedSidebarSections(sections = sections, more = arranged.more)
}

// ── Immutable mutations (aligned with web/src/lib/sidebar-pages.ts) ──────────────

/** Generates a user group id matching server `^u:[a-z0-9]{1,16}$`. */
fun generateSidebarUserGroupId(
    nowMillis: Long = System.currentTimeMillis(),
    suffix: Int = Random.nextInt(1296),
): String {
    val ts = nowMillis.coerceAtLeast(0L).toString(36).lowercase()
    val rnd = suffix.mod(1296).toString(36).lowercase()
    return "u:" + (ts + rnd).take(16).ifEmpty { "1" }
}

/** Puts page [key] in the sidebar (`on = true`) or under More (`on = false`); Settings is locked. */
fun SidebarPrefs.withSidebarPageShown(key: String, on: Boolean): SidebarPrefs {
    if (key == SIDEBAR_LOCKED_PAGE) return this
    return copy(
        shown = if (on) shown.filterNot { it == key } + key else shown.filterNot { it == key },
        hidden = if (on) hidden.filterNot { it == key } else hidden.filterNot { it == key } + key,
    )
}

/** Writes the full page order list. */
fun SidebarPrefs.withSidebarPageOrder(keys: List<String>): SidebarPrefs = copy(order = keys.toList())

/** Moves [key] by [delta] (-1 up, +1 down) within [keys]. */
fun SidebarPrefs.withSidebarPageMoved(keys: List<String>, key: String, delta: Int): SidebarPrefs {
    val i = keys.indexOf(key)
    val j = i + delta
    if (i < 0 || j !in keys.indices) return this
    val next = keys.toMutableList()
    next[i] = next[j].also { next[j] = next[i] }
    return withSidebarPageOrder(next)
}

/** Swaps [key] with its adjacent sibling in [groupKeys], updating the full [allKeys] order (matching Web). */
fun SidebarPrefs.withSidebarPageMovedInGroup(
    allKeys: List<String>,
    groupKeys: List<String>,
    key: String,
    delta: Int,
): SidebarPrefs {
    val pos = groupKeys.indexOf(key)
    val other = groupKeys.getOrNull(pos + delta) ?: return this
    val i = allKeys.indexOf(key)
    val j = allKeys.indexOf(other)
    if (i < 0 || j < 0) return this
    val next = allKeys.toMutableList()
    next[i] = next[j].also { next[j] = next[i] }
    return withSidebarPageOrder(next)
}

private fun SidebarPrefs.listedGroups(currentGroupIds: List<String>): List<SidebarPageGroup> =
    currentGroupIds.map { id -> groups.firstOrNull { it.id == id } ?: SidebarPageGroup(id) }

/** Creates a user-owned group at the end of [currentGroupIds]; returns null if title is blank or cap reached. */
fun SidebarPrefs.withSidebarGroupAdded(
    currentGroupIds: List<String>,
    title: String,
    idGenerator: () -> String = ::generateSidebarUserGroupId,
): Pair<SidebarPrefs, String>? {
    val trimmed = clampCodePoints(title.trim(), SIDEBAR_GROUP_TITLE_MAX)
    if (trimmed.isEmpty()) return null
    val existing = listedGroups(currentGroupIds)
    if (existing.size >= SIDEBAR_GROUPS_MAX) return null
    var id = idGenerator()
    var attempts = 0
    while (existing.any { it.id == id } && attempts < 8) {
        id = generateSidebarUserGroupId(System.currentTimeMillis() + attempts + 1, Random.nextInt(1296))
        attempts++
    }
    if (!isValidSidebarGroupId(id) || !id.startsWith("u:")) return null
    return copy(groups = existing + SidebarPageGroup(id, trimmed)) to id
}

/** Renames group [groupId] (blank restores default name for non-user groups; user groups require a name). */
fun SidebarPrefs.withSidebarGroupRenamed(
    currentGroupIds: List<String>,
    groupId: String,
    title: String,
): SidebarPrefs {
    val trimmed = clampCodePoints(title.trim(), SIDEBAR_GROUP_TITLE_MAX)
    if (groupId.startsWith("u:") && trimmed.isEmpty()) return this
    val updated = listedGroups(currentGroupIds).map { g ->
        if (g.id == groupId) SidebarPageGroup(groupId, trimmed.takeIf { it.isNotEmpty() }) else g
    }
    return copy(groups = updated)
}

/** Moves group [groupId] by [delta] (-1 up, +1 down). */
fun SidebarPrefs.withSidebarGroupMoved(
    currentGroupIds: List<String>,
    groupId: String,
    delta: Int,
): SidebarPrefs {
    val list = listedGroups(currentGroupIds).toMutableList()
    val i = list.indexOfFirst { it.id == groupId }
    val j = i + delta
    if (i < 0 || j !in list.indices) return this
    list[i] = list[j].also { list[j] = list[i] }
    return copy(groups = list)
}

/** Removes group [groupId] (built-in `""` cannot be removed); extension groups are recorded in `removed`. */
fun SidebarPrefs.withSidebarGroupRemoved(groupId: String): SidebarPrefs {
    if (groupId.isEmpty()) return this
    val nextAssign = assign.filterValues { it != groupId }
    val nextGroups = groups.filterNot { it.id == groupId }
    val nextRemoved = if (groupId.startsWith("u:")) removed else removed.filterNot { it == groupId } + groupId
    return copy(groups = nextGroups, assign = nextAssign, removed = nextRemoved)
}

/** Assigns page [key] to [groupId] (`""` for Pages); Settings always stays in Pages. */
fun SidebarPrefs.withSidebarPageGroup(key: String, groupId: String): SidebarPrefs {
    if (key == SIDEBAR_LOCKED_PAGE) return this
    return copy(assign = assign + (key to groupId))
}

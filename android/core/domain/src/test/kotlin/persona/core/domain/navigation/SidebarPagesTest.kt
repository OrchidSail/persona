package persona.core.domain.navigation

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.SidebarPageGroup
import persona.core.contracts.api.SidebarPrefs

class SidebarPagesTest {
    private data class Page(
        val key: String,
        val group: SidebarPageGroup? = null,
    )

    @Test fun parseSidebarPrefsToleratesMalformedAndUnknownFields() {
        assertEquals(SidebarPrefs.Empty, parseSidebarPrefs(null))
        assertEquals(SidebarPrefs.Empty, parseSidebarPrefs(""))
        assertEquals(SidebarPrefs.Empty, parseSidebarPrefs("{not-json"))
        assertEquals(SidebarPrefs.Empty, parseSidebarPrefs("[]"))
        assertEquals(SidebarPrefs.Empty, parseSidebarPrefs("\"string\""))

        // Legacy `more` boolean, wrong item types, empty strings, and unknown keys are safely ignored.
        val parsed = parseSidebarPrefs(
            """
            {
              "order": ["inbox", "", 123, "todos"],
              "shown": [true, "p:ext/a"],
              "hidden": ["routines", null],
              "more": false,
              "unknown_field": {"nested": true},
              "groups": [null, {"id": 42}, {"id": ""}, {"id": "u:abc", "title": "Life"}, {"id": "work", "title": ""}],
              "assign": {"health": "u:abc", "bad": 99, "kb": ""},
              "removed": ["finance", "", 7]
            }
            """.trimIndent(),
        )
        assertEquals(listOf("inbox", "todos"), parsed.order)
        assertEquals(listOf("p:ext/a"), parsed.shown)
        assertEquals(listOf("routines"), parsed.hidden)
        assertEquals(
            listOf(SidebarPageGroup("", null), SidebarPageGroup("u:abc", "Life"), SidebarPageGroup("work", null)),
            parsed.groups,
        )
        assertEquals(mapOf("health" to "u:abc", "kb" to ""), parsed.assign)
        assertEquals(listOf("finance"), parsed.removed)
    }

    @Test fun jsonRoundTripEmitsRequiredArraysAndSanitizesServerConstraints() {
        val emptyJson = sidebarPrefsToJson(SidebarPrefs.Empty)
        assertEquals(setOf("order", "shown", "hidden"), emptyJson.keys)
        assertTrue((emptyJson["order"] as JsonArray).isEmpty())
        assertTrue((emptyJson["shown"] as JsonArray).isEmpty())
        assertTrue((emptyJson["hidden"] as JsonArray).isEmpty())
        assertEquals(SidebarPrefs.Empty, readSidebarPrefs(emptyJson))

        val emojiTitle = "🔥".repeat(45)
        val raw = SidebarPrefs(
            order = listOf("inbox", "INVALID KEY", "p:-pages/index", "inbox"),
            shown = listOf("p:ext/one"),
            hidden = listOf("routines"),
            groups = listOf(
                SidebarPageGroup("", null),
                SidebarPageGroup("u:life1", emojiTitle),
                SidebarPageGroup("u:blank", "   "),
                SidebarPageGroup("u:life1", "Duplicate"),
                SidebarPageGroup("finance", "  Money  "),
            ),
            assign = mapOf("health" to "u:life1", "bad key" to "", "kb" to "INVALID_GROUP"),
            removed = listOf("", "u:life1", "legacy-group", "legacy-group"),
        )
        val encoded = sidebarPrefsToJson(raw)
        val roundTripped = readSidebarPrefs(encoded)
        assertEquals(listOf("inbox", "p:-pages/index"), roundTripped.order)
        assertEquals(listOf("p:ext/one"), roundTripped.shown)
        assertEquals(listOf("routines"), roundTripped.hidden)
        assertEquals(3, roundTripped.groups.size)
        assertEquals("", roundTripped.groups[0].id)
        assertNull(roundTripped.groups[0].title)
        assertEquals("u:life1", roundTripped.groups[1].id)
        assertEquals(SIDEBAR_GROUP_TITLE_MAX, roundTripped.groups[1].title!!.codePointCount(0, roundTripped.groups[1].title!!.length))
        assertEquals(SidebarPageGroup("finance", "Money"), roundTripped.groups[2])
        assertEquals(mapOf("health" to "u:life1"), roundTripped.assign)
        assertEquals(listOf("legacy-group"), roundTripped.removed)

        val encodedText = encodeSidebarPrefs(roundTripped)
        assertEquals(roundTripped, parseSidebarPrefs(encodedText))
        assertTrue(sidebarPrefsChosen(roundTripped))
        assertFalse(sidebarPrefsChosen(SidebarPrefs.Empty))
    }

    @Test fun orderedSidebarPagesInsertsNewPagesBeforeDefaultSuccessorAndKeepsSettingsLast() {
        val defaults = listOf("inbox", "todos", "routines", "p:ext/new", "settings")
        val savedOrder = listOf("todos", "inbox", "settings", "gone-page")
        assertEquals(
            listOf("todos", "inbox", "routines", "p:ext/new", "settings"),
            orderedSidebarPages(defaults, savedOrder),
        )
        assertEquals(defaults, orderedSidebarPages(defaults, emptyList()))
        assertEquals(
            listOf("todos", "inbox", "routines", "p:ext/new", "settings"),
            orderedSidebarPages(defaults, listOf("todos", "todos", "inbox", "settings")),
        )
    }

    @Test fun inSidebarListEnforcesExtensionCapAndLocksSettings() {
        val keys = listOf(
            "inbox", "todos",
            "p:ext/1", "p:ext/2", "p:ext/3", "p:ext/4", "p:ext/5",
            "settings",
        )
        // Default: all built-ins + first EXTENSION_CAP (3) extensions + locked settings.
        val defaultListed = inSidebarList(keys, SidebarPrefs.Empty)
        assertEquals(setOf("inbox", "todos", "p:ext/1", "p:ext/2", "p:ext/3", "settings"), defaultListed)

        // Settings stays in the list even if hidden explicitly.
        val hiddenSettings = SidebarPrefs(hidden = listOf("todos", "settings", "p:ext/1"))
        val afterHide = inSidebarList(keys, hiddenSettings)
        assertTrue("settings" in afterHide)
        assertFalse("todos" in afterHide)
        assertFalse("p:ext/1" in afterHide)
        // Hiding p:ext/1 frees one default slot for p:ext/4.
        assertEquals(setOf("inbox", "p:ext/2", "p:ext/3", "p:ext/4", "settings"), afterHide)

        // Explicitly shown extensions count toward EXTENSION_CAP before undecided ones (Web parity).
        val explicitThree = SidebarPrefs(shown = listOf("p:ext/4", "p:ext/5", "p:ext/3"))
        val listedExplicit = inSidebarList(keys, explicitThree)
        assertEquals(setOf("inbox", "todos", "p:ext/3", "p:ext/4", "p:ext/5", "settings"), listedExplicit)
        assertFalse("p:ext/1" in listedExplicit)
        assertFalse("p:ext/2" in listedExplicit)
    }

    @Test fun arrangeSidebarSectionsHandlesCustomExtensionRemovedAndLockedGroups() {
        val finance = SidebarPageGroup("finance", "Finance")
        val tools = SidebarPageGroup("tools", "Tools")
        val pages = listOf(
            Page("inbox"),
            Page("health"),
            Page("routines"),
            Page("p:fin/budget", finance),
            Page("p:tool/calc", tools),
            Page("p:ext/3"),
            Page("p:ext/4"),
            Page("settings"),
        )

        val prefs = SidebarPrefs(
            order = listOf("routines", "inbox", "health", "p:fin/budget", "p:tool/calc", "p:ext/3", "p:ext/4", "settings"),
            hidden = listOf("routines"),
            groups = listOf(
                SidebarPageGroup("u:life", "Life"),
                SidebarPageGroup("", null),
                SidebarPageGroup("finance", "Money"),
            ),
            assign = mapOf(
                "health" to "u:life",
                "settings" to "u:life", // locked: must remain in ""
                "inbox" to "u:missing", // unknown group: falls back to ""
            ),
            removed = listOf("tools"),
        )

        val groups = sidebarPageGroups(pages, prefs) { it.group }
        assertEquals(
            listOf(
                SidebarPageGroup("u:life", "Life"),
                SidebarPageGroup("", null),
                SidebarPageGroup("finance", "Money"),
            ),
            groups,
        )

        val arranged = arrangeSidebarSections(pages, prefs, { it.key }, { it.group })
        assertEquals(listOf("routines", "p:ext/4"), arranged.more.map { it.key })
        assertEquals(3, arranged.sections.size)
        assertEquals("u:life", arranged.sections[0].id)
        assertEquals(listOf("health"), arranged.sections[0].pages.map { it.key })
        assertEquals("", arranged.sections[1].id)
        // `p:tool/calc` returned to "" because `tools` is in `removed`; `settings` stayed in "" despite assign.
        assertEquals(listOf("inbox", "p:tool/calc", "p:ext/3", "settings"), arranged.sections[1].pages.map { it.key })
        assertEquals("finance", arranged.sections[2].id)
        assertEquals("Money", arranged.sections[2].title)
        assertEquals(listOf("p:fin/budget"), arranged.sections[2].pages.map { it.key })
    }

    @Test fun mutationsMatchWebSemanticsAndGroupIdConstraints() {
        var prefs = SidebarPrefs.Empty
        // Settings cannot be hidden or reassigned.
        assertEquals(prefs, prefs.withSidebarPageShown(SIDEBAR_LOCKED_PAGE, false))
        assertEquals(prefs, prefs.withSidebarPageGroup(SIDEBAR_LOCKED_PAGE, "u:life"))

        prefs = prefs.withSidebarPageShown("routines", false)
        assertEquals(listOf("routines"), prefs.hidden)
        prefs = prefs.withSidebarPageShown("routines", true)
        assertEquals(listOf("routines"), prefs.shown)
        assertTrue(prefs.hidden.isEmpty())

        val added = prefs.withSidebarGroupAdded(listOf("", "finance"), "  My Group  ")
        assertNotNull(added)
        val (withGroup, groupId) = added!!
        assertTrue(groupId.matches(Regex("^u:[a-z0-9]{1,16}$")))
        assertEquals(listOf("", "finance", groupId), withGroup.groups.map { it.id })

        // User group cannot be renamed to blank; extension group blank restores default title.
        assertEquals(withGroup, withGroup.withSidebarGroupRenamed(listOf("", "finance", groupId), groupId, "   "))
        val renamedExt = withGroup.withSidebarGroupRenamed(listOf("", "finance", groupId), "finance", "Custom")
        assertEquals("Custom", renamedExt.groups.first { it.id == "finance" }.title)
        val restoredExt = renamedExt.withSidebarGroupRenamed(listOf("", "finance", groupId), "finance", "")
        assertNull(restoredExt.groups.first { it.id == "finance" }.title)

        // Move group up and remove group.
        val movedGroup = restoredExt.withSidebarGroupMoved(listOf("", "finance", groupId), groupId, -1)
        assertEquals(listOf("", groupId, "finance"), movedGroup.groups.map { it.id })

        val assigned = movedGroup.withSidebarPageGroup("health", groupId).withSidebarPageGroup("kb", "finance")
        val removedUser = assigned.withSidebarGroupRemoved(groupId)
        assertFalse("health" in removedUser.assign)
        assertTrue(groupId !in removedUser.removed)
        val removedExt = removedUser.withSidebarGroupRemoved("finance")
        assertFalse("kb" in removedExt.assign)
        assertEquals(listOf("finance"), removedExt.removed)
        // Default Pages group cannot be removed.
        assertEquals(removedExt, removedExt.withSidebarGroupRemoved(""))

        // Swap within group updates overall order.
        val all = listOf("inbox", "health", "todos", "settings")
        val movedPage = SidebarPrefs.Empty.withSidebarPageMovedInGroup(all, listOf("inbox", "todos"), "todos", -1)
        assertEquals(listOf("todos", "health", "inbox", "settings"), movedPage.order)

        // Canonical key conversion.
        assertEquals("p:example/usage", canonicalSidebarPageKey("extension:example/usage"))
        assertEquals("p:example/usage", canonicalSidebarPageKey("p:example/usage"))
        assertEquals("inbox", canonicalSidebarPageKey("inbox"))
    }
}

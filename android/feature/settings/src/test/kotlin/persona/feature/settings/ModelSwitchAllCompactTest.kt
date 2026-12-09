package persona.feature.settings

import android.content.res.Configuration
import android.content.res.Resources
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.util.Locale
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.DirectionModelPinView
import persona.core.contracts.api.ModelOverridesSummary
import persona.core.contracts.api.ModelRoutineOverride
import persona.core.contracts.api.ModelSwitchGroupKind
import persona.core.contracts.api.ModelSwitchHealth
import persona.core.contracts.api.ModelSwitchMode
import persona.core.contracts.api.ModelSwitchQuotaWindow
import persona.core.contracts.api.ModelSwitchSource
import persona.core.contracts.api.ModelSwitchSourceGroup
import persona.core.contracts.api.ModelSwitchSourcesResponse

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class ModelSwitchAllCompactTest {
    private fun resources(tag: String): Resources {
        val base = ApplicationProvider.getApplicationContext<android.content.Context>()
        val config = Configuration(base.resources.configuration).apply { setLocale(Locale.forLanguageTag(tag)) }
        return base.createConfigurationContext(config).resources
    }

    private fun src(id: String, group: String, selectable: Boolean = true, health: String? = "ok", current: Boolean = false) =
        ModelSwitchSource(
            id = id,
            group = group,
            providerId = id,
            label = id,
            health = ModelSwitchHealth(state = health),
            selectable = selectable,
            currentDefault = current,
        )

    private val sources = ModelSwitchSourcesResponse(
        groups = listOf(
            ModelSwitchSourceGroup(
                kind = ModelSwitchGroupKind.Native,
                label = "Local sign-in",
                sources = listOf(
                    src("claude", ModelSwitchGroupKind.Native, current = true),
                    src("agy", ModelSwitchGroupKind.Native, selectable = false, health = "not_logged_in"),
                ),
            ),
            ModelSwitchSourceGroup(
                kind = ModelSwitchGroupKind.Managed,
                label = "Managed gateways",
                sources = listOf(src("broken", ModelSwitchGroupKind.Managed, selectable = false, health = "failing")),
            ),
            ModelSwitchSourceGroup(
                kind = ModelSwitchGroupKind.Direct,
                label = "Direct API & extensions",
                sources = listOf(src("api", ModelSwitchGroupKind.Direct)),
            ),
        ),
        directionPins = listOf(
            DirectionModelPinView(directionId = "d1", name = "Lead", pinned = true),
            DirectionModelPinView(directionId = "d2", name = "Other", pinned = false),
        ),
    )

    @Test fun unusableSourcesFoldUnderOtherAndEmptyGroupsDisappear() {
        val split = splitSwitchSources(sources, keepIds = setOf("claude"))
        assertEquals(listOf(ModelSwitchGroupKind.Native, ModelSwitchGroupKind.Direct), split.groups.map { it.kind })
        assertEquals(listOf("claude"), split.groups.first().sources.map { it.id })
        assertEquals(listOf("agy", "broken"), split.others.map { it.id })
    }

    @Test fun aSelectedSourceIsNeverFolded() {
        val signedOutButSelectable = sources.copy(
            groups = listOf(
                ModelSwitchSourceGroup(
                    kind = ModelSwitchGroupKind.Native,
                    sources = listOf(src("codex", ModelSwitchGroupKind.Native, health = "not_logged_in")),
                ),
            ),
        )
        assertEquals(1, splitSwitchSources(signedOutButSelectable, emptySet()).others.size)
        val kept = splitSwitchSources(signedOutButSelectable, setOf("codex"))
        assertTrue(kept.others.isEmpty())
        assertEquals(listOf("codex"), kept.groups.single().sources.map { it.id })
    }

    @Test fun groupTitlesAndHintsFollowTheAppLanguageNotTheHub() {
        val zh = resources("zh")
        assertEquals("本机登录", switchGroupLabel(zh, ModelSwitchGroupKind.Native, "Local sign-in"))
        assertEquals("托管网关", switchGroupLabel(zh, ModelSwitchGroupKind.Managed, "Managed gateways"))
        assertEquals("API 直连与扩展", switchGroupLabel(zh, ModelSwitchGroupKind.Direct, "Direct API & extensions"))
        assertFalse(switchGroupHint(zh, ModelSwitchGroupKind.Native, "Official tools signed in on your computers.").contains("Official"))
        val ja = resources("ja")
        assertEquals("ローカルログイン", switchGroupLabel(ja, ModelSwitchGroupKind.Native, "Local sign-in"))
        assertEquals("Custom group", switchGroupLabel(ja, "future_kind", "Custom group"))
        assertEquals("hub hint", switchGroupHint(ja, "future_kind", "hub hint"))
    }

    @Test fun compactQuotaShowsTheTightestWindow() {
        val res = resources("en")
        val withQuota = src("claude", ModelSwitchGroupKind.Native).copy(
            quotaWindows = listOf(
                ModelSwitchQuotaWindow(label = "5h", remainingPercent = 56.2),
                ModelSwitchQuotaWindow(label = "7d", remainingPercent = 32.0),
            ),
        )
        assertEquals("7d 32%", compactQuotaLabel(res, withQuota))
        assertNull(compactQuotaLabel(res, src("api", ModelSwitchGroupKind.Direct)))
    }

    @Test fun moreOptionsSummaryNamesOnlyNonDefaultsAndPinnedSkips() {
        val en = resources("en")
        val defaults = ModelSwitchAllUiState()
        assertEquals("Default settings", moreOptionsSummary(en, defaults, hasActiveProfile = true, pinnedCount = 0))
        assertEquals(
            "Default settings · Will skip 2 pinned direction(s)",
            moreOptionsSummary(en, defaults, hasActiveProfile = true, pinnedCount = 2),
        )
        val changed = defaults.copy(
            includeSubPurposes = false,
            includeTiers = false,
            clearRoutineOverrides = true,
            overrides = ModelOverridesSummary(routineOverrides = listOf(ModelRoutineOverride(taskId = "t1", title = "Daily"))),
        )
        assertEquals(
            "Sub-uses left out · Presets kept · Resets 1 task overrides · Will skip 1 pinned direction(s)",
            moreOptionsSummary(en, changed, hasActiveProfile = true, pinnedCount = 1),
        )
        // Without an active profile presets are off by default; balanced mode has no preset switch at all.
        assertEquals("Default settings", moreOptionsSummary(en, defaults.copy(includeTiers = false), hasActiveProfile = false, pinnedCount = 0))
        assertEquals(
            "Default settings",
            moreOptionsSummary(en, defaults.copy(includeTiers = false, mode = ModelSwitchMode.Balanced), hasActiveProfile = true, pinnedCount = 0),
        )
        assertEquals("默认设置 · 将跳过 1 个固定方向", moreOptionsSummary(resources("zh"), defaults, true, 1))
    }

    @Test fun entrySubtitleNamesTheCurrentDefault() {
        val en = resources("en")
        assertEquals("Now: claude · 1 pinned", switchEntrySubtitle(en, sources))
        assertEquals("Now: claude · tap to switch", switchEntrySubtitle(en, sources.copy(directionPins = emptyList())))
        assertEquals(
            en.getString(R.string.settings_model_bulk_entry_subtitle_balanced),
            switchEntrySubtitle(en, sources.copy(balancedActive = true)),
        )
        assertEquals(en.getString(R.string.settings_model_bulk_entry_subtitle), switchEntrySubtitle(en, null))
        assertEquals("当前：claude · 点按切换", switchEntrySubtitle(resources("zh"), sources.copy(directionPins = emptyList())))
    }

    @Test fun switchDefaultsAreUnchanged() {
        val s = ModelSwitchAllUiState()
        assertEquals(ModelSwitchMode.Smooth, s.mode)
        assertTrue(s.includeSubPurposes)
        assertTrue(s.includeTiers)
        assertTrue(s.followDefaults)
        assertFalse(s.clearRoutineOverrides)
        assertEquals(listOf(ModelSwitchMode.Smooth, ModelSwitchMode.Immediate, ModelSwitchMode.Balanced), SwitchModeOrder)
    }
}

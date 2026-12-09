package persona.feature.settings

import android.content.res.Resources
import kotlin.math.roundToInt
import persona.core.contracts.api.DirectionModelPinView
import persona.core.contracts.api.ModelSwitchGroupKind
import persona.core.contracts.api.ModelSwitchMode
import persona.core.contracts.api.ModelSwitchSource
import persona.core.contracts.api.ModelSwitchSourceGroup
import persona.core.contracts.api.ModelSwitchSourcesResponse

/*
 * Presentation helpers for the compact "Switch all models" page. They only decide what is shown folded or open and
 * how a line reads; the switch request, its defaults and undo stay in ModelSwitchAllModel.
 */

/** The switch modes in the order the segmented control shows them. */
internal val SwitchModeOrder = listOf(ModelSwitchMode.Smooth, ModelSwitchMode.Immediate, ModelSwitchMode.Balanced)

/** A group of usable sources, and every unusable one gathered under "Other N". */
internal data class SwitchSourceSplit(
    val groups: List<ModelSwitchSourceGroup>,
    val others: List<ModelSwitchSource>,
)

internal fun ModelSwitchSource.unavailableForSwitch(): Boolean {
    val st = health.state?.trim().orEmpty()
    val kind = health.kind?.trim().orEmpty()
    return !selectable || st == "not_logged_in" || kind == "not_logged_in"
}

/**
 * Keeps the usable sources in their groups and folds the signed-out or unusable ones into one list. A source in
 * [keepIds] (the one chosen, or a balanced pick) always stays in its group so a selection is never hidden.
 */
internal fun splitSwitchSources(sources: ModelSwitchSourcesResponse, keepIds: Set<String>): SwitchSourceSplit {
    val others = mutableListOf<ModelSwitchSource>()
    val groups = sources.groups.mapNotNull { group ->
        val (folded, shown) = group.sources.partition { it.unavailableForSwitch() && it.id !in keepIds }
        others += folded
        if (shown.isEmpty()) null else group.copy(sources = shown)
    }
    return SwitchSourceSplit(groups, others)
}

/** The group's title in the app's language; the hub's label is used only for a kind this client does not know. */
internal fun switchGroupLabel(res: Resources, kind: String, hubLabel: String): String = when (kind) {
    ModelSwitchGroupKind.Native -> res.getString(R.string.settings_model_bulk_group_native)
    ModelSwitchGroupKind.Managed -> res.getString(R.string.settings_model_bulk_group_managed)
    ModelSwitchGroupKind.Direct -> res.getString(R.string.settings_model_bulk_group_direct)
    else -> hubLabel.ifBlank { res.getString(R.string.settings_model_bulk_group_direct) }
}

internal fun switchGroupHint(res: Resources, kind: String, hubHint: String): String = when (kind) {
    ModelSwitchGroupKind.Native -> res.getString(R.string.settings_model_bulk_group_native_hint)
    ModelSwitchGroupKind.Managed -> res.getString(R.string.settings_model_bulk_group_managed_hint)
    ModelSwitchGroupKind.Direct -> res.getString(R.string.settings_model_bulk_group_direct_hint)
    else -> hubHint
}

/** The tightest quota window as "5h 56%", or null without window quotas. */
internal fun compactQuotaLabel(res: Resources, source: ModelSwitchSource): String? =
    source.quotaWindows.minByOrNull { it.remainingPercent }?.let { w ->
        res.getString(R.string.settings_model_bulk_quota_short, w.label, w.remainingPercent.roundToInt())
    }

/**
 * The line under the folded "More options": the options changed from their defaults, then how many pinned
 * directions the switch skips. Defaults: sub-uses included, presets updated when a profile is active, scheduled
 * task overrides kept.
 */
internal fun moreOptionsSummary(
    res: Resources,
    state: ModelSwitchAllUiState,
    hasActiveProfile: Boolean,
    pinnedCount: Int,
): String {
    val changed = buildList {
        if (!state.includeSubPurposes) add(res.getString(R.string.settings_model_bulk_more_sub_off))
        if (state.mode != ModelSwitchMode.Balanced && hasActiveProfile && !state.includeTiers) {
            add(res.getString(R.string.settings_model_bulk_more_tiers_off))
        }
        if (state.clearRoutineOverrides) {
            add(res.getString(R.string.settings_model_bulk_more_routines_on, state.overrides.routineOverrides.size))
        }
    }
    val parts = changed.ifEmpty { listOf(res.getString(R.string.settings_model_bulk_more_defaults)) }.toMutableList()
    if (pinnedCount > 0) parts += res.getString(R.string.settings_model_bulk_more_pinned_skip, pinnedCount)
    return parts.joinToString(" · ")
}

/** The settings entry's one line: the current default source, the balanced pool or pinned directions. */
internal fun switchEntrySubtitle(res: Resources, sources: ModelSwitchSourcesResponse?): String {
    if (sources == null) return res.getString(R.string.settings_model_bulk_entry_subtitle)
    if (sources.balancedActive) return res.getString(R.string.settings_model_bulk_entry_subtitle_balanced)
    val pinned = sources.directionPins.count(DirectionModelPinView::pinned)
    val current = sources.allSources().firstOrNull(ModelSwitchSource::currentDefault)?.label?.takeIf(String::isNotBlank)
    return when {
        current != null && pinned > 0 -> res.getString(R.string.settings_model_bulk_entry_subtitle_current_pinned, current, pinned)
        current != null -> res.getString(R.string.settings_model_bulk_entry_subtitle_current, current)
        pinned > 0 -> res.getString(R.string.settings_model_bulk_entry_subtitle_pinned, pinned)
        else -> res.getString(R.string.settings_model_bulk_entry_subtitle)
    }
}

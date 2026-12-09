package persona.feature.settings

import android.content.res.Resources
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.text.style.TextOverflow
import java.time.Instant
import kotlin.math.roundToInt
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import persona.core.contracts.api.DirectionModelPinPutResponse
import persona.core.contracts.api.DirectionModelPinView
import persona.core.contracts.api.DirectionPinHandoffState
import persona.core.contracts.api.ModelConversationPickOverride
import persona.core.contracts.api.ModelProfile
import persona.core.contracts.api.ModelProfileUndo
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelResetOverridesResponse
import persona.core.contracts.api.ModelSwitchAllResponse
import persona.core.contracts.api.ModelSwitchAutoHandoffItem
import persona.core.contracts.api.ModelSwitchBatchItemState
import persona.core.contracts.api.ModelSwitchBatchState
import persona.core.contracts.api.ModelSwitchBatchStatus
import persona.core.contracts.api.ModelSwitchCapability
import persona.core.contracts.api.ModelSwitchHealth
import persona.core.contracts.api.ModelSwitchMode
import persona.core.contracts.api.ModelSwitchRuntimeEntry
import persona.core.contracts.api.ModelSwitchSource
import persona.core.contracts.api.ModelSwitchSourcesResponse
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JBottomBar
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JCheckbox
import persona.core.designsystem.JChip
import persona.core.designsystem.JDivider
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRadio
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.foldToggle
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.stableAlpha

private const val DISABLED_SOURCE_ALPHA = 0.55f
private const val BATCH_POLL_INTERVAL_MS = 1500L

internal fun LazyListScope.modelBulkSection(
    res: Resources,
    state: ModelSwitchAllUiState,
    query: String,
    onOpenSwitchAll: () -> Unit,
    onOpenResetOverrides: () -> Unit,
) {
    if (state.supported != true || query.isNotBlank()) return
    val picks = state.overrides.conversationPicks.size
    val routines = state.overrides.routineOverrides.size
    val resetSubtitle = if (picks == 0 && routines == 0) {
        res.getString(R.string.settings_model_bulk_reset_entry_none)
    } else {
        res.getString(R.string.settings_model_bulk_reset_entry_summary, picks, routines)
    }
    val switchSubtitle = switchEntrySubtitle(res, state.sourcesData)
    item("model-bulk-header") {
        JSectionHeader(stringResource(R.string.settings_model_bulk_section_title))
    }
    item("model-bulk-switch-entry") {
        JGroupItem(GroupPosition(first = true, last = false)) {
            JRow(
                title = stringResource(R.string.settings_model_bulk_entry_title),
                subtitle = switchSubtitle,
                subtitleLines = 1,
                leadingIcon = PersonaIcons.ai,
                modifier = Modifier.testTag("model-switch-all-entry"),
                onClick = onOpenSwitchAll,
            )
        }
    }
    item("model-bulk-reset-entry") {
        JGroupItem(GroupPosition(first = false, last = true)) {
            JRow(
                title = stringResource(R.string.settings_model_bulk_reset_entry_title),
                subtitle = resetSubtitle,
                leadingIcon = PersonaIcons.undo,
                modifier = Modifier.testTag("model-reset-overrides-entry"),
                onClick = onOpenResetOverrides,
            )
        }
    }
}

@Composable
internal fun ModelSwitchAllPage(
    bulkModel: ModelSwitchAllModel,
    providers: List<ModelProvider>,
    activeProfile: ModelProfile?,
    rollbackUndo: ModelProfileUndo? = null,
    onBack: () -> Unit,
    onApplied: (ModelSwitchAllResponse) -> Unit,
    onUndone: () -> Unit = {},
    onDirectionPinChanged: (String) -> Unit = {},
) {
    val state by bulkModel.state.collectAsState()
    val res = LocalResources.current
    val scope = rememberCoroutineScope()
    var activePicker by remember { mutableStateOf<String?>(null) }
    var moreOptionsOpen by rememberSaveable { mutableStateOf(false) }
    var otherSourcesOpen by rememberSaveable { mutableStateOf(false) }
    var barDetailsOpen by rememberSaveable { mutableStateOf(false) }

    val nativeLabel = stringResource(R.string.settings_model_bulk_group_native)
    val managedLabel = stringResource(R.string.settings_model_bulk_group_managed)
    val directLabel = stringResource(R.string.settings_model_bulk_group_direct)
    val effectiveSources = remember(state.sourcesData, providers, nativeLabel, managedLabel, directLabel) {
        state.sourcesData ?: fallbackSwitchSources(providers, nativeLabel, managedLabel, directLabel)
    }
    val allSources = remember(effectiveSources) { effectiveSources.allSources() }
    val selectedSource = allSources.firstOrNull { it.id == state.selectedSourceId }
    val activeEntry = selectedSource?.let { entryForSource(it, state.selectedEntryBySource) }
    val activeProviderId = selectedSource?.let { effectiveProviderFor(it, state.selectedEntryBySource) }.orEmpty()
    val activeProviderObj = providers.firstOrNull { it.id == activeProviderId }
    val pinnableOptions = remember(effectiveSources) { pinnableSourceOptions(effectiveSources) }
    val canUndo = state.lastUndo != null || rollbackUndo != null
    val profileLabel = activeProfile?.displayName ?: effectiveSources.activeProfileName
    val hasActiveProfile = activeProfile != null || !effectiveSources.activeProfileId.isNullOrBlank()
    val pinnedCount = effectiveSources.directionPins.count(DirectionModelPinView::pinned)

    LaunchedEffect(effectiveSources, activeProfile?.id) {
        bulkModel.syncDefaults(effectiveSources, hasActiveProfile)
    }
    LaunchedEffect(state.mode, selectedSource?.id, activeEntry?.providerId) {
        if (state.mode != ModelSwitchMode.Balanced) {
            bulkModel.loadModelsForSource(selectedSource, activeEntry, activeProviderObj)
        }
    }
    LaunchedEffect(state.activeBatch?.batchId, state.activeBatch?.state) {
        val batch = state.activeBatch
        if (batch != null && batch.state == ModelSwitchBatchState.Running) {
            while (true) {
                delay(BATCH_POLL_INTERVAL_MS)
                bulkModel.pollActiveBatch()
                if (bulkModel.state.value.activeBatch?.state != ModelSwitchBatchState.Running) break
            }
        }
    }
    LaunchedEffect(state.pinSheet?.providerId) {
        val provId = state.pinSheet?.providerId
        if (!provId.isNullOrBlank()) {
            bulkModel.loadModelsForPinSheet(pinnableOptions.firstOrNull { it.providerId == provId })
        }
    }

    val preview = state.preview
    if (preview != null) {
        ModelSwitchAllPreviewPage(
            preview = preview,
            applying = state.applyBusy,
            followDefaults = state.followDefaults,
            onFollowDefaults = bulkModel::setFollowDefaults,
            error = state.error?.resolve(res),
            onBack = bulkModel::clearPreview,
            onConfirm = {
                scope.launch {
                    val result = bulkModel.applySwitch(effectiveSources) { appliedRes ->
                        formatAppliedSummary(res, appliedRes)
                    }
                    if (result != null) onApplied(result)
                }
            },
        )
        return
    }

    val triggerUndo: () -> Unit = {
        scope.launch {
            if (bulkModel.undoLastSwitch(rollbackUndo?.id)) {
                onUndone()
            }
        }
    }
    val canPreview = bulkModel.canPreview(effectiveSources)

    JListPage(
        title = stringResource(R.string.settings_model_bulk_page_title),
        onBack = onBack,
        actions = {
            JButton(
                text = stringResource(R.string.settings_model_bulk_top_undo_action),
                onClick = triggerUndo,
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                icon = PersonaIcons.undo,
                enabled = canUndo && !state.undoBusy,
                loading = state.undoBusy,
                modifier = Modifier.testTag("model-bulk-top-undo-button"),
            )
        },
        bottomBar = {
            ModelSwitchStickyBottomBar(
                res = res,
                state = state,
                effectiveSources = effectiveSources,
                selectedSource = selectedSource,
                activeEntry = activeEntry,
                hasActiveProfile = !profileLabel.isNullOrBlank(),
                canPreview = canPreview,
                detailsOpen = barDetailsOpen,
                onToggleDetails = { barDetailsOpen = !barDetailsOpen },
                onPreview = { scope.launch { bulkModel.previewSwitch(effectiveSources) } },
            )
        },
    ) {
        state.lastUndo?.let { undo ->
            item("undo-banner") {
                JNotice(
                    text = stringResource(R.string.settings_model_bulk_undo_banner_summary, undo.summary),
                    status = Status.Unread,
                    icon = PersonaIcons.undo,
                    actionLabel = stringResource(R.string.settings_model_bulk_undo_action),
                    onAction = triggerUndo,
                    inlineAction = true,
                    modifier = Modifier.padding(top = Tokens.Space.s).testTag("model-bulk-undo-banner"),
                )
            }
        }
        state.undoError?.let { err ->
            item("undo-error") {
                JNotice(err.resolve(res), Modifier.padding(top = Tokens.Space.s), status = Status.NeedsYou)
            }
        }
        state.activeBatch?.let { batch ->
            item("batch-status") {
                ImmediateBatchStatusCard(
                    batch = batch,
                    modifier = Modifier.padding(top = Tokens.Space.s).testTag("model-bulk-batch-status"),
                )
            }
        }
        modelSwitchModeSection(
            selectedMode = state.mode,
            balancedActive = effectiveSources.balancedActive,
            onSelectMode = bulkModel::selectMode,
        )
        modelSwitchSourceGroupsSection(
            res = res,
            state = state,
            effectiveSources = effectiveSources,
            othersOpen = otherSourcesOpen,
            onToggleOthers = { otherSourcesOpen = !otherSourcesOpen },
            onSelectSource = { src -> bulkModel.selectSource(src.id, src.selectable) },
            onToggleBalanced = { src -> bulkModel.toggleBalancedSource(src.id, src.selectable) },
            onSelectEntry = { src, entry ->
                bulkModel.selectSourceEntry(
                    sourceId = src.id,
                    entryProviderId = entry.providerId,
                    selectSourceAlso = state.mode != ModelSwitchMode.Balanced && src.selectable,
                )
            },
            onOpenModelPicker = { activePicker = "model" },
            onOpenEffortPicker = { activePicker = "effort" },
            onCustomModelChange = bulkModel::setCustomModelText,
        )
        modelMoreOptionsToggle(
            summary = moreOptionsSummary(res, state, hasActiveProfile, pinnedCount),
            open = moreOptionsOpen,
            onToggle = { moreOptionsOpen = !moreOptionsOpen },
        )
        if (moreOptionsOpen) {
            modelSwitchOptionsSection(
                res = res,
                state = state,
                profileLabel = profileLabel,
                onSubPurposes = bulkModel::setIncludeSubPurposes,
                onIncludeTiers = bulkModel::setIncludeTiers,
                onClearRoutines = bulkModel::setClearRoutineOverrides,
            )
            modelDirectionPinsSection(
                res = res,
                directionPins = effectiveSources.directionPins,
                pinnableOptions = pinnableOptions,
                unpinningId = state.unpinningDirectionId,
                onOpenAdd = { bulkModel.openAddDirectionPinSheet(effectiveSources) },
                onOpenEdit = { dir -> bulkModel.openEditDirectionPinSheet(dir, effectiveSources) },
                onUnpin = { dir ->
                    scope.launch {
                        val resPin = bulkModel.clearDirectionPin(dir.directionId)
                        if (resPin != null) {
                            onDirectionPinChanged(res.getString(R.string.settings_model_bulk_dir_pins_cleared, dir.name))
                        }
                    }
                },
            )
        }
        state.error?.let { err ->
            item("error") {
                JNotice(err.resolve(res), Modifier.padding(top = Tokens.Space.m), status = Status.NeedsYou)
            }
        }
    }

    ModelBulkTuningPickerSheets(
        activePicker = activePicker,
        selectedSource = selectedSource,
        activeEntry = activeEntry,
        isApiProvider = activeProviderObj?.kind == "api" || !activeEntry?.api.isNullOrBlank() || !selectedSource?.api.isNullOrBlank(),
        state = state,
        onDismiss = { activePicker = null },
        onSelectModel = { bulkModel.selectModel(it); activePicker = null },
        onSelectCustomModel = { bulkModel.enableCustomModel(); activePicker = null },
        onSelectEffort = { bulkModel.selectEffort(it); activePicker = null },
    )

    state.pinSheet?.let { sheet ->
        DirectionPinEditorSheet(
            sheet = sheet,
            unpinnedDirections = effectiveSources.directionPins.filterNot(DirectionModelPinView::pinned),
            pinnableOptions = pinnableOptions,
            onDismiss = bulkModel::closeDirectionPinSheet,
            onSelectDirection = bulkModel::selectPinSheetDirection,
            onSelectProvider = bulkModel::selectPinSheetProvider,
            onSelectModel = bulkModel::selectPinSheetModel,
            onEnableCustomModel = bulkModel::enablePinSheetCustomModel,
            onCustomModelChange = bulkModel::setPinSheetCustomModelText,
            onSelectEffort = bulkModel::selectPinSheetEffort,
            onSave = {
                scope.launch {
                    val saved: DirectionModelPinPutResponse? = bulkModel.saveDirectionPin()
                    if (saved != null) {
                        val targetLabel = saved.direction.pin?.let { formatBulkBinding(res, it) }
                            ?: res.getString(R.string.settings_model_bulk_model_default)
                        val msg = if (saved.handoffState == DirectionPinHandoffState.DeferredBusy) {
                            res.getString(R.string.settings_model_bulk_dir_pins_saved_busy, saved.direction.name, targetLabel)
                        } else {
                            res.getString(R.string.settings_model_bulk_dir_pins_saved, saved.direction.name, targetLabel)
                        }
                        onDirectionPinChanged(msg)
                    }
                }
            },
        )
    }
}

private fun LazyListScope.modelSwitchModeSection(
    selectedMode: String,
    balancedActive: Boolean,
    onSelectMode: (String) -> Unit,
) {
    item("mode-header") {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            JSectionHeader(stringResource(R.string.settings_model_bulk_step_mode))
            if (balancedActive) {
                JTag(
                    text = stringResource(R.string.settings_model_bulk_balanced_active_badge),
                    tone = Tone.Positive,
                    modifier = Modifier.testTag("model-bulk-balanced-active-badge"),
                )
            }
        }
    }
    item("mode-segmented") {
        val labels = listOf(
            stringResource(R.string.settings_model_bulk_mode_smooth_short),
            stringResource(R.string.settings_model_bulk_mode_immediate_short),
            stringResource(R.string.settings_model_bulk_mode_balanced_short),
        )
        val hint = when (selectedMode) {
            ModelSwitchMode.Immediate -> stringResource(R.string.settings_model_bulk_mode_immediate_hint)
            ModelSwitchMode.Balanced -> stringResource(R.string.settings_model_bulk_mode_balanced_hint)
            else -> stringResource(R.string.settings_model_bulk_mode_smooth_hint)
        }
        Column(modifier = Modifier.fillMaxWidth()) {
            JSegmented(
                options = labels.map { JSegment(it) },
                selected = SwitchModeOrder.indexOf(selectedMode),
                onSelect = { idx -> SwitchModeOrder.getOrNull(idx)?.let(onSelectMode) },
                compact = true,
                modifier = Modifier.fillMaxWidth().testTag("model-bulk-mode-segmented"),
            )
            Text(
                text = hint,
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2,
                modifier = Modifier
                    .padding(top = Tokens.Space.xs, start = Tokens.Space.xs)
                    .testTag("model-bulk-mode-desc-$selectedMode"),
            )
        }
    }
}

private fun LazyListScope.modelSwitchSourceGroupsSection(
    res: Resources,
    state: ModelSwitchAllUiState,
    effectiveSources: ModelSwitchSourcesResponse,
    othersOpen: Boolean,
    onToggleOthers: () -> Unit,
    onSelectSource: (ModelSwitchSource) -> Unit,
    onToggleBalanced: (ModelSwitchSource) -> Unit,
    onSelectEntry: (ModelSwitchSource, ModelSwitchRuntimeEntry) -> Unit,
    onOpenModelPicker: () -> Unit,
    onOpenEffortPicker: () -> Unit,
    onCustomModelChange: (String) -> Unit,
) {
    val isBalanced = state.mode == ModelSwitchMode.Balanced
    item("sources-header") {
        Column(modifier = Modifier.fillMaxWidth()) {
            JSectionHeader(
                if (isBalanced) {
                    stringResource(R.string.settings_model_bulk_step_sources_balanced, state.balancedSourceIds.size)
                } else {
                    stringResource(R.string.settings_model_bulk_step_sources)
                },
            )
            if (isBalanced && state.balancedSourceIds.size < 2) {
                Text(
                    text = stringResource(R.string.settings_model_bulk_balanced_min_hint),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.cautionText,
                    modifier = Modifier.padding(bottom = Tokens.Space.xs).testTag("model-bulk-balanced-min-hint"),
                )
            }
        }
    }
    val keepIds = if (isBalanced) state.balancedSourceIds.toSet() else setOf(state.selectedSourceId)
    val split = splitSwitchSources(effectiveSources, keepIds)
    split.groups.forEach { group ->
        item("source-group-header-${group.kind}") {
            Text(
                text = buildAnnotatedString {
                    withStyle(SpanStyle(fontWeight = FontWeight.SemiBold, color = PersonaTheme.palette.ink2)) {
                        append(switchGroupLabel(res, group.kind, group.label))
                    }
                    val hint = switchGroupHint(res, group.kind, group.hint)
                    if (hint.isNotBlank()) {
                        append("  ")
                        withStyle(SpanStyle(color = PersonaTheme.palette.ink3)) { append(hint) }
                    }
                },
                style = PersonaTheme.type.micro,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(start = Tokens.Space.xs, top = Tokens.Space.s, bottom = Tokens.Space.xs)
                    .testTag("model-bulk-group-${group.kind}"),
            )
        }
        itemsIndexed(group.sources, key = { _, src -> "src-${src.id}" }) { idx, src ->
            val isSelected = if (isBalanced) src.id in state.balancedSourceIds else state.selectedSourceId == src.id
            val maxReached = isBalanced && !isSelected && state.balancedSourceIds.size >= 3
            val chosenEntry = entryForSource(src, state.selectedEntryBySource)
            JGroupItem(GroupPosition.of(idx, group.sources.size)) {
                ModelSwitchSourceRow(
                    res = res,
                    source = src,
                    chosenEntry = chosenEntry,
                    isBalanced = isBalanced,
                    isSelected = isSelected,
                    maxReached = maxReached,
                    state = state,
                    onClick = {
                        if (src.selectable && !maxReached) {
                            if (isBalanced) onToggleBalanced(src) else onSelectSource(src)
                        }
                    },
                    onSelectEntry = { entry -> onSelectEntry(src, entry) },
                    onOpenModelPicker = onOpenModelPicker,
                    onOpenEffortPicker = onOpenEffortPicker,
                    onCustomModelChange = onCustomModelChange,
                )
            }
        }
    }
    if (split.others.isNotEmpty()) {
        val total = 1 + if (othersOpen) split.others.size else 0
        item("source-others-toggle") {
            JGroupItem(GroupPosition.of(0, total), Modifier.padding(top = Tokens.Space.s)) {
                JRow(
                    title = stringResource(R.string.settings_model_bulk_sources_other, split.others.size),
                    subtitle = split.others.joinToString(" · ") { it.label },
                    subtitleLines = 1,
                    chevron = false,
                    trailing = { FoldCaret(othersOpen) },
                    modifier = Modifier.foldToggle(othersOpen, onToggleOthers).testTag("model-bulk-sources-others"),
                )
            }
        }
        if (othersOpen) {
            itemsIndexed(split.others, key = { _, src -> "src-other-${src.id}" }) { idx, src ->
                JGroupItem(GroupPosition.of(idx + 1, total)) {
                    UnavailableSourceRow(res, src)
                }
            }
        }
    }
}

@Composable
private fun FoldCaret(open: Boolean) {
    JIcon(
        PersonaIcons.disclosure,
        null,
        size = Tokens.Space.l,
        tint = PersonaTheme.palette.ink3,
        modifier = Modifier.rotate(if (open) 90f else 0f),
        decorative = true,
    )
}

@Composable
private fun UnavailableSourceRow(res: Resources, source: ModelSwitchSource) {
    val reason = source.disabledReason?.takeIf(String::isNotBlank)
        ?: source.machines.joinToString(" · ") { it.machineName }.takeIf(String::isNotBlank)
    JRow(
        title = source.label,
        subtitle = reason,
        subtitleLines = 1,
        chevron = false,
        enabled = false,
        trailing = sourceHealthBadge(res, source.health)?.let { (label, tone) -> { JTag(label, tone) } },
        modifier = Modifier
            .stableAlpha(DISABLED_SOURCE_ALPHA)
            .testTag("model-bulk-source-${source.id}"),
    )
}

/** One line per source: name, a state tag only when it matters, and the tightest quota on the right. */
@Composable
private fun ModelSwitchSourceRow(
    res: Resources,
    source: ModelSwitchSource,
    chosenEntry: ModelSwitchRuntimeEntry?,
    isBalanced: Boolean,
    isSelected: Boolean,
    maxReached: Boolean,
    state: ModelSwitchAllUiState,
    onClick: () -> Unit,
    onSelectEntry: (ModelSwitchRuntimeEntry) -> Unit,
    onOpenModelPicker: () -> Unit,
    onOpenEffortPicker: () -> Unit,
    onCustomModelChange: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    val enabled = source.selectable && !maxReached
    val hBadge = sourceHealthBadge(res, source.health)?.takeIf { source.health.state?.trim() != "ok" }
    val limitedCap = when (source.capability) {
        ModelSwitchCapability.BackgroundOnly -> stringResource(R.string.settings_model_bulk_cap_background_only)
        ModelSwitchCapability.Conversation -> stringResource(R.string.settings_model_bulk_cap_conversation)
        else -> null
    }
    val trailingText = compactQuotaLabel(res, source)
        ?: if (isBalanced && !source.hasWindowQuota && source.selectable) {
            stringResource(R.string.settings_model_bulk_quota_payg_badge)
        } else {
            null
        }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("model-bulk-source-${source.id}"),
    ) {
        JRow(
            selected = isSelected,
            enabled = enabled,
            chevron = false,
            role = if (isBalanced) Role.Checkbox else Role.RadioButton,
            onClick = if (enabled) onClick else null,
            trailing = trailingText?.let { text ->
                {
                    Text(
                        text = text,
                        style = PersonaTheme.type.micro,
                        color = palette.ink3,
                        maxLines = 1,
                        modifier = Modifier.testTag("model-bulk-source-quota-${source.id}"),
                    )
                }
            },
            modifier = Modifier
                .stableAlpha(if (source.selectable) 1f else DISABLED_SOURCE_ALPHA)
                .testTag("model-bulk-source-row-${source.id}"),
        ) {
            if (isBalanced) {
                JCheckbox(checked = isSelected, onCheckedChange = null, enabled = enabled)
            } else {
                JRadio(selected = isSelected, onClick = null, enabled = enabled)
            }
            Row(
                modifier = Modifier.weight(1f),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = source.label,
                    style = PersonaTheme.type.body.copy(fontWeight = FontWeight.Medium),
                    color = if (source.selectable) palette.ink else palette.ink3,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                if (source.currentDefault) {
                    JTag(stringResource(R.string.settings_model_bulk_current_default_short), Tone.Positive)
                }
                limitedCap?.let { JTag(it, Tone.Caution) }
                hBadge?.let { (label, tone) -> JTag(label, tone) }
                if (source.extensionSync?.healthState == "cached_degraded") {
                    JTag(stringResource(R.string.settings_model_bulk_ext_degraded), Tone.Caution)
                }
            }
        }

        if (isSelected && source.selectable) {
            SelectedSourceDetails(
                res = res,
                source = source,
                chosenEntry = chosenEntry,
                isBalanced = isBalanced,
                state = state,
                onSelectEntry = onSelectEntry,
                onOpenModelPicker = onOpenModelPicker,
                onOpenEffortPicker = onOpenEffortPicker,
                onCustomModelChange = onCustomModelChange,
            )
        }
    }
}

/**
 * Opens under the chosen source only: where it runs and every quota window, the runtime entry, then the model and
 * reasoning effort. A balanced pick shows only its entry choice, so a pool of three stays short.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun SelectedSourceDetails(
    res: Resources,
    source: ModelSwitchSource,
    chosenEntry: ModelSwitchRuntimeEntry?,
    isBalanced: Boolean,
    state: ModelSwitchAllUiState,
    onSelectEntry: (ModelSwitchRuntimeEntry) -> Unit,
    onOpenModelPicker: () -> Unit,
    onOpenEffortPicker: () -> Unit,
    onCustomModelChange: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    val hasEntries = source.entries.size > 1
    if (isBalanced && !hasEntries) return
    val capText = when (source.capability) {
        ModelSwitchCapability.BackgroundOnly -> stringResource(R.string.settings_model_bulk_cap_background_only)
        ModelSwitchCapability.Conversation -> stringResource(R.string.settings_model_bulk_cap_conversation)
        else -> stringResource(R.string.settings_model_bulk_cap_all_purposes)
    }
    val metaParts = buildList {
        add(capText)
        if (source.machines.isNotEmpty()) add(source.machines.joinToString(" · ") { it.machineName })
        if (!source.subtitle.isNullOrBlank() && source.entries.size <= 1) add(source.subtitle.orEmpty())
        source.extensionSync?.let { ext ->
            add(
                when {
                    ext.healthState == "cached_degraded" -> stringResource(R.string.settings_model_bulk_ext_degraded)
                    ext.mode == "detached" -> stringResource(R.string.settings_model_bulk_ext_detached)
                    else -> stringResource(R.string.settings_model_bulk_ext_live)
                },
            )
        }
    }
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .background(palette.sunken)
            .testTag("model-bulk-source-details-${source.id}"),
    ) {
        JDivider()
        Column(
            modifier = Modifier.fillMaxWidth().padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            if (!isBalanced) {
                Text(
                    text = metaParts.joinToString(" · "),
                    style = PersonaTheme.type.micro,
                    color = palette.ink3,
                )
                if (source.quotaWindows.size > 1 || source.quotaWindows.any { !it.resetsAt.isNullOrBlank() }) {
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        source.quotaWindows.forEach { w ->
                            val reset = formatResetClock(w.resetsAt)
                            val pct = w.remainingPercent.roundToInt()
                            val label = if (reset.isNotEmpty()) {
                                res.getString(R.string.settings_model_bulk_quota_left_reset, w.label, pct, reset)
                            } else {
                                res.getString(R.string.settings_model_bulk_quota_left, w.label, pct)
                            }
                            JTag(label, Tone.Neutral)
                        }
                    }
                }
            }
            if (hasEntries) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    itemVerticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = stringResource(R.string.settings_model_bulk_entry_picker_label),
                        style = PersonaTheme.type.micro,
                        color = palette.ink3,
                    )
                    source.entries.forEach { entry ->
                        val activeEnt = chosenEntry?.providerId == entry.providerId
                        JChip(
                            text = entry.label,
                            selected = activeEnt,
                            muted = !entry.selectable,
                            onClick = if (entry.selectable) ({ onSelectEntry(entry) }) else null,
                            role = Role.RadioButton,
                            modifier = Modifier.testTag("model-bulk-entry-${entry.providerId}"),
                        )
                    }
                }
            }
        }
        if (!isBalanced) {
            SelectedSourceTuningRows(
                res = res,
                source = source,
                chosenEntry = chosenEntry,
                state = state,
                onOpenModelPicker = onOpenModelPicker,
                onOpenEffortPicker = onOpenEffortPicker,
                onCustomModelChange = onCustomModelChange,
            )
        }
    }
}

@Composable
private fun SelectedSourceTuningRows(
    res: Resources,
    source: ModelSwitchSource,
    chosenEntry: ModelSwitchRuntimeEntry?,
    state: ModelSwitchAllUiState,
    onOpenModelPicker: () -> Unit,
    onOpenEffortPicker: () -> Unit,
    onCustomModelChange: (String) -> Unit,
) {
    val defaultModel = chosenEntry?.defaultModel?.takeIf(String::isNotBlank) ?: source.defaultModel
    val modelDisplay = when {
        state.customModelMode -> state.customModelText.ifBlank { res.getString(R.string.settings_model_bulk_model_custom) }
        state.modelId.isNotBlank() -> state.listedModels.firstOrNull { it.id == state.modelId }?.label ?: state.modelId
        !defaultModel.isNullOrBlank() -> res.getString(R.string.settings_model_bulk_model_default_named, defaultModel)
        else -> res.getString(R.string.settings_model_bulk_model_default)
    }
    val effortDisplay = bulkEffortLabel(res, state.effort)
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("model-bulk-tuning-panel"),
    ) {
        JRow(
            title = stringResource(R.string.settings_model_bulk_model_label),
            value = modelDisplay,
            modifier = Modifier.testTag("model-bulk-model-row"),
            onClick = onOpenModelPicker,
        )
        JRow(
            title = stringResource(R.string.settings_model_bulk_effort_label),
            value = effortDisplay,
            modifier = Modifier.testTag("model-bulk-effort-row"),
            onClick = onOpenEffortPicker,
        )
        if (state.customModelMode) {
            JTextField(
                value = state.customModelText,
                onValueChange = onCustomModelChange,
                placeholder = stringResource(R.string.settings_model_bulk_model_custom_hint),
                singleLine = true,
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.s)
                    .testTag("model-bulk-custom-model-input"),
            )
        }
    }
}

/** The folded "More options" row: one small line names what differs from the defaults and the pinned skips. */
private fun LazyListScope.modelMoreOptionsToggle(
    summary: String,
    open: Boolean,
    onToggle: () -> Unit,
) {
    item("more-options-toggle") {
        JGroupItem(GroupPosition.Single, Modifier.padding(top = Tokens.Space.m)) {
            JRow(
                title = stringResource(R.string.settings_model_bulk_more_options),
                subtitle = summary,
                subtitleLines = 2,
                chevron = false,
                trailing = { FoldCaret(open) },
                modifier = Modifier.foldToggle(open, onToggle).testTag("model-bulk-more-options"),
            )
        }
    }
}

/**
 * Compact Direction Director Pinned Models section:
 * - Collapsed to 1–2 lines when 0 directions are pinned (never lists unpinned directions inline).
 * - Shows ONLY pinned directions as compact single rows (name + source/model + Edit + Follow global).
 * - Opens a lightweight JSheet on demand for adding or editing a single direction pin.
 */
@OptIn(ExperimentalLayoutApi::class)
private fun LazyListScope.modelDirectionPinsSection(
    res: Resources,
    directionPins: List<DirectionModelPinView>,
    pinnableOptions: List<PinnableSourceOption>,
    unpinningId: String?,
    onOpenAdd: () -> Unit,
    onOpenEdit: (DirectionModelPinView) -> Unit,
    onUnpin: (DirectionModelPinView) -> Unit,
) {
    val pinned = directionPins.filter(DirectionModelPinView::pinned)
    val hasUnpinned = directionPins.any { !it.pinned }
    val canAdd = hasUnpinned && pinnableOptions.isNotEmpty()
    val totalRows = 1 + pinned.size

    item("dir-pins-spacer") { Spacer(Modifier.height(Tokens.Space.m)) }

    item("dir-pins-header-card") {
        JGroupItem(GroupPosition.of(0, totalRows)) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.m)
                    .testTag("model-bulk-dir-pins-section"),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    FlowRow(
                        modifier = Modifier.weight(1f),
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        itemVerticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            text = stringResource(R.string.settings_model_bulk_dir_pins_title),
                            style = PersonaTheme.type.headline,
                            color = PersonaTheme.palette.ink,
                        )
                        JTag(
                            text = if (pinned.isEmpty()) {
                                stringResource(R.string.settings_model_bulk_dir_pins_all_global)
                            } else {
                                stringResource(R.string.settings_model_bulk_dir_pins_count, pinned.size)
                            },
                            tone = if (pinned.isEmpty()) Tone.Neutral else Tone.Positive,
                            modifier = Modifier.testTag("model-bulk-dir-pins-status"),
                        )
                    }
                    if (canAdd) {
                        JButton(
                            text = stringResource(R.string.settings_model_bulk_dir_pins_add),
                            onClick = onOpenAdd,
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            modifier = Modifier.testTag("model-bulk-dir-pins-add"),
                        )
                    }
                }
                Text(
                    text = stringResource(R.string.settings_model_bulk_dir_pins_desc),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink2,
                )
                if (directionPins.isEmpty()) {
                    Text(
                        text = stringResource(R.string.settings_model_bulk_dir_pins_empty),
                        style = PersonaTheme.type.caption,
                        color = PersonaTheme.palette.ink3,
                        modifier = Modifier.testTag("model-bulk-dir-pins-empty"),
                    )
                }
            }
        }
    }

    itemsIndexed(pinned, key = { _, dir -> "dir-pin-${dir.directionId}" }) { idx, dir ->
        val pinLabel = dir.pin?.let { formatBulkBinding(res, it) }
            ?: res.getString(R.string.settings_model_bulk_model_default)
        val rowUnpinning = unpinningId == dir.directionId
        JGroupItem(GroupPosition.of(idx + 1, totalRows)) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.s)
                    .testTag("model-bulk-dir-pin-row-${dir.directionId}"),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    Text(
                        text = dir.name,
                        style = PersonaTheme.type.body.copy(fontWeight = FontWeight.Medium),
                        color = PersonaTheme.palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    JButton(
                        text = stringResource(R.string.settings_model_bulk_dir_pins_edit),
                        onClick = { onOpenEdit(dir) },
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Small,
                        enabled = unpinningId == null,
                        modifier = Modifier.testTag("model-bulk-dir-pin-edit-${dir.directionId}"),
                    )
                    JButton(
                        text = stringResource(R.string.settings_model_bulk_dir_pins_unpin),
                        onClick = { onUnpin(dir) },
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Small,
                        loading = rowUnpinning,
                        enabled = unpinningId == null,
                        modifier = Modifier.testTag("model-bulk-dir-pin-unpin-${dir.directionId}"),
                    )
                }
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    JTag(text = pinLabel, tone = Tone.Positive)
                    dir.project?.takeIf(String::isNotBlank)?.let { proj ->
                        JTag(proj, Tone.Neutral)
                    }
                }
            }
        }
    }
}

private fun LazyListScope.modelSwitchOptionsSection(
    res: Resources,
    state: ModelSwitchAllUiState,
    profileLabel: String?,
    onSubPurposes: (Boolean) -> Unit,
    onIncludeTiers: (Boolean) -> Unit,
    onClearRoutines: (Boolean) -> Unit,
) {
    val showTiers = state.mode != ModelSwitchMode.Balanced
    val total = if (showTiers) 3 else 2
    item("options-header") {
        JSectionHeader(stringResource(R.string.settings_model_bulk_options_section))
    }
    item("opt-sub") {
        JGroupItem(GroupPosition.of(0, total)) {
            JSwitchRow(
                title = stringResource(R.string.settings_model_bulk_opt_sub_title),
                subtitle = stringResource(R.string.settings_model_bulk_opt_sub_subtitle),
                checked = state.includeSubPurposes,
                onCheckedChange = onSubPurposes,
                modifier = Modifier.testTag("model-bulk-opt-sub"),
            )
        }
    }
    if (showTiers) {
        item("opt-tiers") {
            val tierSubtitle = profileLabel?.let { res.getString(R.string.settings_model_bulk_opt_tiers_named, it) }
                ?: res.getString(R.string.settings_model_bulk_opt_tiers_none)
            JGroupItem(GroupPosition.of(1, total)) {
                JSwitchRow(
                    title = stringResource(R.string.settings_model_bulk_opt_tiers_title),
                    subtitle = tierSubtitle,
                    checked = state.includeTiers,
                    onCheckedChange = onIncludeTiers,
                    modifier = Modifier.testTag("model-bulk-opt-tiers"),
                )
            }
        }
    }
    item("opt-routines") {
        JGroupItem(GroupPosition.of(total - 1, total)) {
            JSwitchRow(
                title = stringResource(R.string.settings_model_bulk_opt_routines_title, state.overrides.routineOverrides.size),
                subtitle = stringResource(R.string.settings_model_bulk_opt_routines_subtitle),
                checked = state.clearRoutineOverrides,
                onCheckedChange = onClearRoutines,
                modifier = Modifier.testTag("model-bulk-opt-routines"),
            )
        }
    }
}

/**
 * The sticky bar keeps one summary (target, then mode and pinned skips on a short line) beside the button; a tap on
 * the summary opens the full notes above it, so nothing is cut off at the end on a narrow phone.
 */
@Composable
private fun ModelSwitchStickyBottomBar(
    res: Resources,
    state: ModelSwitchAllUiState,
    effectiveSources: ModelSwitchSourcesResponse,
    selectedSource: ModelSwitchSource?,
    activeEntry: ModelSwitchRuntimeEntry?,
    hasActiveProfile: Boolean,
    canPreview: Boolean,
    detailsOpen: Boolean,
    onToggleDetails: () -> Unit,
    onPreview: () -> Unit,
) {
    val allSources = remember(effectiveSources) { effectiveSources.allSources() }
    val pinnedCount = effectiveSources.directionPins.count(DirectionModelPinView::pinned)
    val summaryTitle = if (state.mode == ModelSwitchMode.Balanced) {
        state.balancedSourceIds
            .mapNotNull { id -> allSources.firstOrNull { it.id == id }?.label }
            .joinToString(" + ")
            .ifBlank { res.getString(R.string.settings_model_bulk_balanced_min_hint) }
    } else {
        when {
            selectedSource == null -> res.getString(R.string.settings_model_bulk_sticky_ready)
            activeEntry != null && selectedSource.entries.size > 1 -> "${selectedSource.label} · ${activeEntry.label}"
            else -> selectedSource.label
        }
    }
    val modeShort = when (state.mode) {
        ModelSwitchMode.Immediate -> res.getString(R.string.settings_model_bulk_mode_immediate_short)
        ModelSwitchMode.Balanced -> res.getString(R.string.settings_model_bulk_mode_balanced_short)
        else -> res.getString(R.string.settings_model_bulk_mode_smooth_short)
    }
    val shortLine = buildList {
        add(modeShort)
        if (pinnedCount > 0) add(res.getString(R.string.settings_model_bulk_sticky_pinned_short, pinnedCount))
    }.joinToString(" · ")
    val detailLines = buildList {
        add(
            when (state.mode) {
                ModelSwitchMode.Immediate -> res.getString(R.string.settings_model_bulk_mode_immediate_desc)
                ModelSwitchMode.Balanced -> res.getString(R.string.settings_model_bulk_mode_balanced_desc)
                else -> res.getString(R.string.settings_model_bulk_mode_smooth_desc)
            },
        )
        if (state.mode == ModelSwitchMode.Balanced && !hasActiveProfile) {
            add(res.getString(R.string.settings_model_bulk_sticky_balanced_autocreate))
        }
        if (pinnedCount > 0) add(res.getString(R.string.settings_model_bulk_sticky_pinned_note, pinnedCount))
        add(res.getString(R.string.settings_model_bulk_sticky_details_note))
    }

    JBottomBar(modifier = Modifier.testTag("model-bulk-sticky-bar")) {
        Column(modifier = Modifier.fillMaxWidth()) {
            if (detailsOpen) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(bottom = Tokens.Space.s)
                        .testTag("model-bulk-sticky-details"),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                ) {
                    detailLines.forEach { line ->
                        Text(text = line, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
                    }
                }
            }
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                Column(
                    modifier = Modifier
                        .weight(1f)
                        .clip(PersonaTheme.shapes.controlShape)
                        .foldToggle(detailsOpen, onToggleDetails)
                        .testTag("model-bulk-sticky-summary"),
                ) {
                    Text(
                        text = summaryTitle,
                        style = PersonaTheme.type.label,
                        color = PersonaTheme.palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Text(
                            text = shortLine,
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink2,
                            modifier = Modifier.weight(1f, fill = false),
                        )
                        JIcon(
                            PersonaIcons.disclosure,
                            null,
                            size = Tokens.Space.m,
                            tint = PersonaTheme.palette.ink3,
                            modifier = Modifier.rotate(if (detailsOpen) 90f else -90f),
                            decorative = true,
                        )
                    }
                }
                JButton(
                    text = stringResource(R.string.settings_model_bulk_preview_button),
                    onClick = onPreview,
                    size = JButtonSize.Medium,
                    loading = state.previewBusy,
                    enabled = canPreview && !state.previewBusy,
                    modifier = Modifier.testTag("model-bulk-preview-button"),
                )
            }
        }
    }
}

@Composable
private fun ImmediateBatchStatusCard(
    batch: ModelSwitchBatchStatus,
    modifier: Modifier = Modifier,
) {
    val res = LocalResources.current
    val (statusLabel, tone) = when (batch.state) {
        ModelSwitchBatchState.Completed ->
            res.getString(R.string.settings_model_bulk_batch_completed, batch.done, batch.total) to Tone.Positive
        ModelSwitchBatchState.Failed ->
            res.getString(R.string.settings_model_bulk_batch_failed, batch.failed) to Tone.Danger
        ModelSwitchBatchState.Partial ->
            res.getString(R.string.settings_model_bulk_batch_partial, batch.done, batch.deferredBusy, batch.failed) to Tone.Caution
        else ->
            res.getString(R.string.settings_model_bulk_batch_running, batch.done, batch.total) to Tone.Caution
    }
    JCard(modifier = modifier, padding = Tokens.Space.m) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(
                text = stringResource(R.string.settings_model_bulk_batch_title),
                style = PersonaTheme.type.headline,
                color = PersonaTheme.palette.ink,
                modifier = Modifier.weight(1f),
            )
            Spacer(Modifier.width(Tokens.Space.s))
            JTag(text = statusLabel, tone = tone)
        }
        if (batch.items.isNotEmpty()) {
            Spacer(Modifier.height(Tokens.Space.s))
            batch.items.forEachIndexed { idx, item ->
                if (idx > 0) JDivider()
                val (itemLabel, itemTone) = batchItemBadge(res, item.state)
                Row(
                    modifier = Modifier.fillMaxWidth().padding(vertical = Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    Text(
                        text = item.title,
                        style = PersonaTheme.type.callout,
                        color = PersonaTheme.palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    item.role?.let { role -> pickRoleText(res, role) }?.let { roleText ->
                        JTag(roleText, Tone.Neutral)
                    }
                    JTag(itemLabel, itemTone)
                }
            }
        }
    }
}

@Composable
private fun ModelBulkTuningPickerSheets(
    activePicker: String?,
    selectedSource: ModelSwitchSource?,
    activeEntry: ModelSwitchRuntimeEntry?,
    isApiProvider: Boolean,
    state: ModelSwitchAllUiState,
    onDismiss: () -> Unit,
    onSelectModel: (String) -> Unit,
    onSelectCustomModel: () -> Unit,
    onSelectEffort: (String) -> Unit,
) {
    val res = LocalResources.current
    val defaultModel = activeEntry?.defaultModel?.takeIf(String::isNotBlank) ?: selectedSource?.defaultModel
    when (activePicker) {
        "model" -> JSheet(
            onDismiss = onDismiss,
            title = stringResource(R.string.settings_model_bulk_model_pick_title),
            scrollable = true,
        ) {
            val total = state.listedModels.size + 2
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                val defaultLabel = defaultModel?.takeIf(String::isNotBlank)?.let {
                    res.getString(R.string.settings_model_bulk_model_default_named, it)
                } ?: res.getString(R.string.settings_model_bulk_model_default)
                JGroupItem(GroupPosition.of(0, total)) {
                    JRow(
                        title = defaultLabel,
                        selected = !state.customModelMode && state.modelId.isBlank(),
                        chevron = false,
                        onClick = { onSelectModel("") },
                    )
                }
                state.listedModels.forEachIndexed { idx, option ->
                    JGroupItem(GroupPosition.of(idx + 1, total)) {
                        JRow(
                            title = option.label,
                            selected = !state.customModelMode && state.modelId == option.id,
                            chevron = false,
                            onClick = { onSelectModel(option.id) },
                        )
                    }
                }
                JGroupItem(GroupPosition.of(total - 1, total)) {
                    JRow(
                        title = stringResource(R.string.settings_model_bulk_model_custom),
                        selected = state.customModelMode,
                        chevron = false,
                        onClick = onSelectCustomModel,
                    )
                }
            }
        }
        "effort" -> JSheet(
            onDismiss = onDismiss,
            title = stringResource(R.string.settings_model_bulk_effort_pick_title),
            scrollable = true,
        ) {
            val levels = buildList {
                add("")
                if (isApiProvider) add("off")
                addAll(ModelProfileRules.EFFORT_LEVELS)
            }
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                levels.forEachIndexed { idx, level ->
                    val label = bulkEffortLabel(res, level)
                    JGroupItem(GroupPosition.of(idx, levels.size)) {
                        JRow(
                            title = label,
                            selected = state.effort == level,
                            chevron = false,
                            onClick = { onSelectEffort(level) },
                        )
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun DirectionPinEditorSheet(
    sheet: DirectionPinSheetState,
    unpinnedDirections: List<DirectionModelPinView>,
    pinnableOptions: List<PinnableSourceOption>,
    onDismiss: () -> Unit,
    onSelectDirection: (String, String) -> Unit,
    onSelectProvider: (String) -> Unit,
    onSelectModel: (String) -> Unit,
    onEnableCustomModel: () -> Unit,
    onCustomModelChange: (String) -> Unit,
    onSelectEffort: (String) -> Unit,
    onSave: () -> Unit,
) {
    val res = LocalResources.current
    val selectedOption = pinnableOptions.firstOrNull { it.providerId == sheet.providerId }
    var modelPickerExpanded by remember(sheet.providerId) { mutableStateOf(false) }
    val effortLevels = buildList {
        add("")
        if (selectedOption?.isApi == true) add("off")
        addAll(ModelProfileRules.EFFORT_LEVELS)
    }
    val defaultModelText = selectedOption?.defaultModel?.takeIf(String::isNotBlank)?.let {
        res.getString(R.string.settings_model_bulk_model_default_named, it)
    } ?: res.getString(R.string.settings_model_bulk_model_default)
    val modelDisplay = when {
        sheet.customModelMode -> sheet.customModelText.ifBlank { res.getString(R.string.settings_model_bulk_model_custom) }
        sheet.modelId.isNotBlank() -> sheet.listedModels.firstOrNull { it.id == sheet.modelId }?.label ?: sheet.modelId
        else -> defaultModelText
    }

    JSheet(
        onDismiss = { if (!sheet.saving) onDismiss() },
        title = stringResource(
            if (sheet.isEdit) R.string.settings_model_bulk_dir_pins_sheet_edit_title
            else R.string.settings_model_bulk_dir_pins_sheet_add_title,
        ),
        scrollable = false,
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().testTag("model-bulk-pin-sheet"),
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .weight(1f, fill = false)
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                Text(
                    text = stringResource(R.string.settings_model_bulk_dir_pins_sheet_scope_note),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink2,
                )

                // Direction selector (Add mode picks among unpinned directions; Edit mode locks to the edited direction).
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    Text(
                        text = stringResource(R.string.settings_model_bulk_dir_pins_sheet_dir_label),
                        style = PersonaTheme.type.labelSmall.copy(fontWeight = FontWeight.SemiBold),
                        color = PersonaTheme.palette.ink2,
                    )
                    if (sheet.isEdit) {
                        JTag(text = sheet.directionName, tone = Tone.Positive)
                    } else {
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        ) {
                            unpinnedDirections.forEach { dir ->
                                JChip(
                                    text = dir.name,
                                    selected = dir.directionId == sheet.directionId,
                                    role = Role.RadioButton,
                                    onClick = { onSelectDirection(dir.directionId, dir.name) },
                                    modifier = Modifier.testTag("model-bulk-pin-sheet-dir-${dir.directionId}"),
                                )
                            }
                        }
                    }
                }

                // Pinnable source selector (background-text-only Responses / Chat already filtered out).
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    Text(
                        text = stringResource(R.string.settings_model_bulk_dir_pins_sheet_source_label),
                        style = PersonaTheme.type.labelSmall.copy(fontWeight = FontWeight.SemiBold),
                        color = PersonaTheme.palette.ink2,
                    )
                    if (pinnableOptions.isEmpty()) {
                        Text(
                            text = stringResource(R.string.settings_model_bulk_dir_pins_no_sources),
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink3,
                        )
                    } else {
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        ) {
                            pinnableOptions.forEach { opt ->
                                JChip(
                                    text = opt.label,
                                    selected = opt.providerId == sheet.providerId,
                                    role = Role.RadioButton,
                                    onClick = { onSelectProvider(opt.providerId) },
                                    modifier = Modifier.testTag("model-bulk-pin-sheet-provider-${opt.providerId}"),
                                )
                            }
                        }
                    }
                }

                // Optional model fine-tuning: collapsed to 1 compact row until tapped so the sheet stays lightweight.
                if (sheet.providerId.isNotBlank()) {
                    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                        JGroupItem(GroupPosition.Single) {
                            JRow(
                                title = stringResource(R.string.settings_model_bulk_model_label),
                                value = modelDisplay,
                                onClick = { modelPickerExpanded = !modelPickerExpanded },
                                modifier = Modifier.testTag("model-bulk-pin-sheet-model-row"),
                            )
                        }
                        if (modelPickerExpanded) {
                            val totalRows = sheet.listedModels.size + 2
                            Column(modifier = Modifier.fillMaxWidth().testTag("model-bulk-pin-sheet-model-list")) {
                                JGroupItem(GroupPosition.of(0, totalRows)) {
                                    JRow(
                                        title = defaultModelText,
                                        selected = !sheet.customModelMode && sheet.modelId.isBlank(),
                                        chevron = false,
                                        onClick = {
                                            onSelectModel("")
                                            modelPickerExpanded = false
                                        },
                                    )
                                }
                                sheet.listedModels.forEachIndexed { idx, opt ->
                                    JGroupItem(GroupPosition.of(idx + 1, totalRows)) {
                                        JRow(
                                            title = opt.label,
                                            selected = !sheet.customModelMode && sheet.modelId == opt.id,
                                            chevron = false,
                                            onClick = {
                                                onSelectModel(opt.id)
                                                modelPickerExpanded = false
                                            },
                                        )
                                    }
                                }
                                JGroupItem(GroupPosition.of(totalRows - 1, totalRows)) {
                                    JRow(
                                        title = stringResource(R.string.settings_model_bulk_model_custom),
                                        selected = sheet.customModelMode,
                                        chevron = false,
                                        onClick = {
                                            onEnableCustomModel()
                                            modelPickerExpanded = false
                                        },
                                        modifier = Modifier.testTag("model-bulk-pin-sheet-custom-model-chip"),
                                    )
                                }
                            }
                        }
                        if (sheet.customModelMode) {
                            JTextField(
                                value = sheet.customModelText,
                                onValueChange = onCustomModelChange,
                                placeholder = stringResource(R.string.settings_model_bulk_model_custom_hint),
                                singleLine = true,
                                modifier = Modifier.fillMaxWidth().testTag("model-bulk-pin-sheet-custom-model"),
                            )
                        }
                    }

                    // Optional reasoning effort fine-tuning
                    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                        Text(
                            text = stringResource(R.string.settings_model_bulk_effort_label),
                            style = PersonaTheme.type.labelSmall.copy(fontWeight = FontWeight.SemiBold),
                            color = PersonaTheme.palette.ink2,
                        )
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        ) {
                            effortLevels.forEach { level ->
                                JChip(
                                    text = bulkEffortLabel(res, level),
                                    selected = sheet.effort == level,
                                    role = Role.RadioButton,
                                    onClick = { onSelectEffort(level) },
                                )
                            }
                        }
                    }
                }

                sheet.error?.let { err ->
                    JNotice(err.resolve(res), status = Status.NeedsYou)
                }
            }

            JDivider(modifier = Modifier.padding(vertical = Tokens.Space.s))
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JButton(
                    text = stringResource(R.string.settings_model_bulk_dir_pins_sheet_cancel),
                    onClick = onDismiss,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Medium,
                    enabled = !sheet.saving,
                    modifier = Modifier.weight(1f).testTag("model-bulk-pin-sheet-cancel"),
                )
                JButton(
                    text = stringResource(R.string.settings_model_bulk_dir_pins_sheet_save),
                    onClick = onSave,
                    size = JButtonSize.Medium,
                    loading = sheet.saving,
                    enabled = !sheet.saving && sheet.directionId.isNotBlank() && sheet.providerId.isNotBlank(),
                    modifier = Modifier.weight(1f).testTag("model-bulk-pin-sheet-save"),
                )
            }
        }
    }
}

private fun bulkEffortLabel(res: Resources, level: String): String = when (level) {
    "" -> res.getString(R.string.settings_model_bulk_effort_default)
    "off" -> res.getString(R.string.settings_model_bulk_effort_off)
    else -> effortDisplayLabel(res, level)
}

@Composable
private fun ModelSwitchAllPreviewPage(
    preview: ModelSwitchAllResponse,
    applying: Boolean,
    followDefaults: Boolean,
    onFollowDefaults: (Boolean) -> Unit,
    error: String?,
    onBack: () -> Unit,
    onConfirm: () -> Unit,
) {
    val res = LocalResources.current
    val targetLabel = if (preview.targets.size > 1) {
        preview.targets.joinToString(" + ") { formatBulkBinding(res, it) }
    } else {
        formatBulkBinding(res, preview.target)
    }
    val modeName = when (preview.mode) {
        ModelSwitchMode.Immediate -> stringResource(R.string.settings_model_bulk_mode_immediate)
        ModelSwitchMode.Balanced -> stringResource(R.string.settings_model_bulk_mode_balanced)
        else -> stringResource(R.string.settings_model_bulk_mode_smooth)
    }
    val picks = preview.conversationPicks
    val autoHandoffs = preview.autoHandoffs
    val pinnedSkipped = preview.pinnedDirectionsSkipped
    val changeCount = preview.purposes.size +
        preview.tiers.size +
        (if (preview.willCreateProfile) 1 else 0) +
        preview.routineOverrides.size +
        (if (followDefaults) picks.size else 0) +
        (if (preview.mode == ModelSwitchMode.Immediate) autoHandoffs.size else 0)

    JListPage(
        title = stringResource(R.string.settings_model_bulk_preview_title),
        onBack = onBack,
        bottomBar = {
            JBottomBar {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    JButton(
                        text = stringResource(R.string.settings_model_bulk_edit_button),
                        onClick = onBack,
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Medium,
                        enabled = !applying,
                        modifier = Modifier.weight(1f),
                    )
                    JButton(
                        text = stringResource(R.string.settings_model_bulk_apply_button),
                        onClick = onConfirm,
                        size = JButtonSize.Medium,
                        loading = applying,
                        enabled = !applying && changeCount > 0,
                        modifier = Modifier.weight(1f).testTag("model-bulk-apply-button"),
                    )
                }
            }
        },
    ) {
        item("target") {
            JNotice(
                title = stringResource(R.string.settings_model_bulk_preview_mode_label, modeName),
                text = stringResource(R.string.settings_model_bulk_preview_target, targetLabel),
                modifier = Modifier.padding(top = Tokens.Space.s).testTag("model-bulk-preview-target"),
            )
        }
        if (preview.willCreateProfile) {
            item("autocreate-profile") {
                JNotice(
                    text = stringResource(
                        R.string.settings_model_bulk_preview_autocreate,
                        preview.activeProfileName.orEmpty(),
                    ),
                    status = Status.Unread,
                    modifier = Modifier.padding(top = Tokens.Space.s).testTag("model-bulk-preview-autocreate"),
                )
            }
        }
        if (changeCount == 0) {
            item("nothing") {
                JNotice(
                    stringResource(R.string.settings_model_bulk_preview_nothing),
                    Modifier.padding(top = Tokens.Space.s).testTag("model-bulk-preview-nothing"),
                )
            }
        }
        if (autoHandoffs.isNotEmpty()) {
            item("handoffs-header") {
                JSectionHeader(
                    stringResource(
                        if (preview.mode == ModelSwitchMode.Immediate) {
                            R.string.settings_model_bulk_preview_immediate_handoffs
                        } else {
                            R.string.settings_model_bulk_preview_smooth_handoffs
                        },
                        autoHandoffs.size,
                    ),
                )
            }
            itemsIndexed(autoHandoffs, key = { _, item -> "bulk-h-${item.sessionId}" }) { idx, item ->
                AutoHandoffPreviewRow(item, GroupPosition.of(idx, autoHandoffs.size))
            }
        }
        if (pinnedSkipped.isNotEmpty()) {
            item("pinned-skipped-header") {
                JSectionHeader(stringResource(R.string.settings_model_bulk_preview_pinned_skipped, pinnedSkipped.size))
            }
            itemsIndexed(pinnedSkipped, key = { _, item -> "bulk-pin-skip-${item.directionId}" }) { idx, item ->
                JGroupItem(GroupPosition.of(idx, pinnedSkipped.size)) {
                    JRow(
                        title = item.name,
                        subtitle = formatBulkBinding(res, item.pin),
                        subtitleLines = 2,
                        chevron = false,
                        modifier = Modifier.testTag("model-bulk-pinned-skip-${item.directionId}"),
                        trailing = { JTag(stringResource(R.string.settings_model_bulk_skip_badge), Tone.Positive) },
                    )
                }
            }
            item("pinned-skipped-hint") {
                SettingsCaption(
                    stringResource(R.string.settings_model_bulk_preview_pinned_skipped_hint),
                    Modifier.padding(top = Tokens.Space.xs).testTag("model-bulk-pinned-skipped-hint"),
                )
            }
        }
        if (preview.purposes.isNotEmpty()) {
            item("purposes-header") {
                JSectionHeader(stringResource(R.string.settings_model_bulk_preview_purposes, preview.purposes.size))
            }
            itemsIndexed(preview.purposes, key = { _, item -> "bulk-p-${item.purposeId}" }) { idx, change ->
                val arrow = res.getString(
                    R.string.settings_model_bulk_change_arrow,
                    formatBulkBinding(res, change.before),
                    formatBulkBinding(res, change.after),
                )
                JGroupItem(GroupPosition.of(idx, preview.purposes.size)) {
                    JRow(title = change.name, subtitle = arrow, subtitleLines = 3, chevron = false)
                }
            }
        }
        if (preview.tiers.isNotEmpty()) {
            item("tiers-header") {
                JSectionHeader(stringResource(R.string.settings_model_bulk_preview_tiers, preview.tiers.size))
            }
            itemsIndexed(preview.tiers, key = { _, item -> "bulk-t-${item.tier}" }) { idx, change ->
                val afterText = if (change.afterCandidates.size > 1) {
                    change.afterCandidates.joinToString(" / ") { formatBulkBinding(res, it) }
                } else {
                    formatBulkBinding(res, change.after)
                }
                val arrow = res.getString(
                    R.string.settings_model_bulk_change_arrow,
                    formatBulkBinding(res, change.before),
                    afterText,
                )
                JGroupItem(GroupPosition.of(idx, preview.tiers.size)) {
                    JRow(
                        title = change.tier,
                        subtitle = arrow,
                        subtitleLines = 4,
                        chevron = false,
                        titleAccessory = if (change.balanced) {
                            { JTag(stringResource(R.string.settings_model_bulk_preview_balanced_pool), Tone.Positive) }
                        } else {
                            null
                        },
                    )
                }
            }
        }
        item("picks-header") {
            JSectionHeader(stringResource(R.string.settings_model_bulk_preview_regular_picks, picks.size))
        }
        if (picks.isEmpty()) {
            item("picks-none") {
                SettingsCaption(
                    stringResource(R.string.settings_model_bulk_follow_none),
                    Modifier.testTag("model-bulk-follow-none"),
                )
            }
        } else {
            item("follow-switch") {
                JGroupItem(GroupPosition.Single) {
                    JSwitchRow(
                        title = stringResource(R.string.settings_model_bulk_follow_title),
                        subtitle = if (followDefaults) {
                            stringResource(R.string.settings_model_bulk_follow_on, picks.size)
                        } else {
                            stringResource(R.string.settings_model_bulk_follow_off)
                        },
                        checked = followDefaults,
                        enabled = !applying,
                        onCheckedChange = onFollowDefaults,
                        subtitleLines = Int.MAX_VALUE,
                        titleLines = Int.MAX_VALUE,
                        modifier = Modifier.testTag("model-bulk-follow-switch"),
                    )
                }
            }
            if (followDefaults) {
                itemsIndexed(picks, key = { _, item -> "bulk-c-${item.sessionId}" }) { idx, pick ->
                    ModelPickRow(pick, GroupPosition.of(idx, picks.size), if (idx == 0) Modifier.padding(top = Tokens.Space.s) else Modifier)
                }
                pickNotes(picks)
            } else {
                item("follow-off-note") {
                    SettingsCaption(
                        stringResource(R.string.settings_model_bulk_follow_off_note, picks.size),
                        Modifier.padding(top = Tokens.Space.s).testTag("model-bulk-follow-off-note"),
                    )
                }
            }
        }
        if (preview.routineOverrides.isNotEmpty()) {
            item("routines-header") {
                JSectionHeader(stringResource(R.string.settings_model_bulk_preview_routines, preview.routineOverrides.size))
            }
            itemsIndexed(preview.routineOverrides, key = { _, item -> "bulk-r-${item.taskId}" }) { idx, routine ->
                JGroupItem(GroupPosition.of(idx, preview.routineOverrides.size)) {
                    JRow(title = routine.title, subtitle = formatBulkBinding(res, routine.current), chevron = false)
                }
            }
        }
        if (preview.skipped.isNotEmpty()) {
            item("skipped-header") {
                JSectionHeader(stringResource(R.string.settings_model_bulk_preview_skipped, preview.skipped.size))
            }
            itemsIndexed(preview.skipped, key = { idx, item -> "bulk-s-${item.purposeId ?: item.tier ?: item.name}-$idx" }) { idx, skipped ->
                val warn = skipped.code != "already_matches"
                JGroupItem(GroupPosition.of(idx, preview.skipped.size)) {
                    JRow(
                        title = skipped.name,
                        subtitle = skipped.reason,
                        subtitleLines = 4,
                        chevron = false,
                        modifier = Modifier.testTag("model-bulk-skipped-row-${skipped.purposeId ?: skipped.tier ?: idx}"),
                        trailing = {
                            JTag(
                                text = stringResource(
                                    if (warn) R.string.settings_model_bulk_skip_badge else R.string.settings_model_bulk_same_badge,
                                ),
                                status = if (warn) Status.NeedsYou else null,
                            )
                        },
                    )
                }
            }
        }
        if (preview.rollbackAvailable) {
            item("rollback-note") {
                SettingsCaption(stringResource(R.string.settings_model_bulk_rollback_note), Modifier.padding(top = Tokens.Space.s))
            }
            if (followDefaults && picks.isNotEmpty()) {
                item("follow-undo-scope") {
                    SettingsCaption(
                        stringResource(R.string.settings_model_bulk_follow_undo_scope),
                        Modifier.padding(top = Tokens.Space.xs).testTag("model-bulk-follow-undo-scope"),
                    )
                }
            }
        }
        if (!error.isNullOrBlank()) {
            item("apply-error") {
                JNotice(error, Modifier.padding(top = Tokens.Space.m), status = Status.NeedsYou)
            }
        }
    }
}

@Composable
private fun AutoHandoffPreviewRow(
    item: ModelSwitchAutoHandoffItem,
    position: GroupPosition,
) {
    val res = LocalResources.current
    val arrow = res.getString(
        R.string.settings_model_bulk_change_arrow,
        formatBulkBinding(res, item.current),
        formatBulkBinding(res, item.target),
    )
    val (badgeText, badgeTone) = when {
        item.immediate && item.busy ->
            stringResource(R.string.settings_model_bulk_auto_handoff_busy_badge) to Tone.Caution
        item.immediate ->
            stringResource(R.string.settings_model_bulk_auto_handoff_now_badge) to Tone.Positive
        !item.hadLock ->
            stringResource(R.string.settings_model_bulk_auto_handoff_unlocked_badge) to Tone.Caution
        else ->
            stringResource(R.string.settings_model_bulk_follow_engine_badge) to Tone.Caution
    }
    JGroupItem(position) {
        JRow(
            title = item.title,
            subtitle = arrow,
            subtitleLines = 3,
            chevron = false,
            modifier = Modifier.testTag("model-bulk-handoff-${item.sessionId}"),
            titleAccessory = item.role?.let { role -> pickRoleText(res, role) }?.let { text -> { JTag(text) } },
            trailing = { JTag(badgeText, badgeTone) },
        )
    }
}

@Composable
internal fun ModelResetOverridesPage(
    bulkModel: ModelSwitchAllModel,
    onBack: () -> Unit,
    onResetDone: (ModelResetOverridesResponse) -> Unit,
) {
    val state by bulkModel.state.collectAsState()
    val res = LocalResources.current
    val scope = rememberCoroutineScope()

    LaunchedEffect(bulkModel) {
        bulkModel.loadResetPreview()
    }

    val preview = state.resetPreview
    val selectedCount = (if (state.resetPicks) preview?.conversationPicks?.size ?: 0 else 0) +
        (if (state.resetRoutines) preview?.routineOverrides?.size ?: 0 else 0)

    JListPage(title = stringResource(R.string.settings_model_bulk_reset_page_title), onBack = onBack) {
        item("intro") {
            SettingsCaption(stringResource(R.string.settings_model_bulk_reset_intro), Modifier.padding(top = Tokens.Space.s))
        }
        if (preview == null && state.resetBusy) {
            item("loading") { JLoading() }
        } else if (preview != null && preview.conversationPicks.isEmpty() && preview.routineOverrides.isEmpty()) {
            item("empty") {
                JNotice(
                    stringResource(R.string.settings_model_bulk_reset_empty),
                    Modifier.padding(top = Tokens.Space.m).testTag("model-bulk-reset-empty"),
                )
            }
        } else if (preview != null) {
            if (preview.conversationPicks.isNotEmpty()) {
                item("picks-toggle") {
                    JSectionHeader(stringResource(R.string.settings_model_bulk_preview_picks, preview.conversationPicks.size))
                }
                item("picks-switch") {
                    JGroupItem(GroupPosition.Single) {
                        JSwitchRow(
                            title = stringResource(R.string.settings_model_bulk_opt_picks_title, preview.conversationPicks.size),
                            checked = state.resetPicks,
                            onCheckedChange = { bulkModel.setResetPicks(it) },
                            modifier = Modifier.testTag("model-bulk-reset-picks-switch"),
                        )
                    }
                }
                itemsIndexed(preview.conversationPicks, key = { _, item -> "rp-${item.sessionId}" }) { idx, pick ->
                    ModelPickRow(pick, GroupPosition.of(idx, preview.conversationPicks.size))
                }
                pickNotes(preview.conversationPicks)
            }
            if (preview.routineOverrides.isNotEmpty()) {
                item("routines-toggle") {
                    JSectionHeader(stringResource(R.string.settings_model_bulk_preview_routines, preview.routineOverrides.size))
                }
                item("routines-switch") {
                    JGroupItem(GroupPosition.Single) {
                        JSwitchRow(
                            title = stringResource(R.string.settings_model_bulk_opt_routines_title, preview.routineOverrides.size),
                            checked = state.resetRoutines,
                            onCheckedChange = { bulkModel.setResetRoutines(it) },
                            modifier = Modifier.testTag("model-bulk-reset-routines-switch"),
                        )
                    }
                }
                itemsIndexed(preview.routineOverrides, key = { _, item -> "rr-${item.taskId}" }) { idx, routine ->
                    JGroupItem(GroupPosition.of(idx, preview.routineOverrides.size)) {
                        JRow(title = routine.title, subtitle = formatBulkBinding(res, routine.current), chevron = false)
                    }
                }
            }
            state.resetError?.let { err ->
                item("reset-error") {
                    JNotice(err.resolve(res), Modifier.padding(top = Tokens.Space.m), status = Status.NeedsYou)
                }
            }
            item("confirm") {
                JButton(
                    text = stringResource(R.string.settings_model_bulk_reset_button),
                    onClick = {
                        scope.launch {
                            val result = bulkModel.applyResetOverrides()
                            if (result != null) onResetDone(result)
                        }
                    },
                    loading = state.resetBusy,
                    enabled = !state.resetBusy && selectedCount > 0,
                    modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.l).testTag("model-bulk-reset-confirm-button"),
                )
            }
        }
    }
}

@Composable
private fun ModelPickRow(pick: ModelConversationPickOverride, position: GroupPosition, modifier: Modifier = Modifier) {
    val res = LocalResources.current
    val lines = listOfNotNull(formatBulkBinding(res, pick.current), pickMeta(res, pick))
    JGroupItem(position, modifier) {
        JRow(
            title = pick.title,
            subtitle = lines.joinToString("\n"),
            subtitleLines = 3,
            chevron = false,
            modifier = Modifier.testTag("model-bulk-pick-${pick.sessionId}"),
            titleAccessory = pick.role?.let { role -> pickRoleText(res, role) }?.let { text -> { JTag(text) } },
            trailing = when {
                pick.otherEngine -> {
                    { JTag(stringResource(R.string.settings_model_bulk_follow_engine_badge), status = Status.NeedsYou) }
                }
                pick.launcherChange -> {
                    { JTag(stringResource(R.string.settings_model_bulk_follow_launcher_badge)) }
                }
                else -> null
            },
        )
    }
}

private fun LazyListScope.pickNotes(picks: List<ModelConversationPickOverride>) {
    if (picks.any { it.launcherChange }) {
        item("follow-launcher-hint") {
            SettingsCaption(
                stringResource(R.string.settings_model_bulk_follow_launcher_hint),
                Modifier.padding(top = Tokens.Space.s).testTag("model-bulk-follow-launcher-hint"),
            )
        }
    }
    if (picks.any { it.otherEngine }) {
        item("follow-engine-hint") {
            SettingsCaption(
                stringResource(R.string.settings_model_bulk_follow_engine_hint),
                Modifier.padding(top = Tokens.Space.s).testTag("model-bulk-follow-engine-hint"),
            )
        }
    }
}

private fun sourceHealthBadge(res: Resources, health: ModelSwitchHealth): Pair<String, Tone>? {
    val st = health.state?.trim().orEmpty()
    val kind = health.kind?.trim().orEmpty()
    return when {
        st == "ok" -> res.getString(R.string.settings_model_bulk_health_ok) to Tone.Positive
        st == "not_logged_in" || kind == "not_logged_in" ->
            res.getString(R.string.settings_model_bulk_health_not_logged_in) to Tone.Neutral
        kind == "usage_limit" -> {
            val reset = formatResetClock(health.resetsAt)
            val label = if (reset.isNotEmpty()) {
                res.getString(R.string.settings_model_bulk_health_usage_limit_reset, reset)
            } else {
                res.getString(R.string.settings_model_bulk_health_usage_limit)
            }
            label to Tone.Caution
        }
        st == "repairing" -> res.getString(R.string.settings_model_bulk_health_repairing) to Tone.Caution
        st == "failing" || st == "blocked" -> res.getString(R.string.settings_model_bulk_health_failing) to Tone.Danger
        else -> null
    }
}

private fun batchItemBadge(res: Resources, state: String): Pair<String, Tone> = when (state) {
    ModelSwitchBatchItemState.HandedOff ->
        res.getString(R.string.settings_model_bulk_batch_item_handed_off) to Tone.Positive
    ModelSwitchBatchItemState.DeferredBusy ->
        res.getString(R.string.settings_model_bulk_batch_item_deferred_busy) to Tone.Caution
    ModelSwitchBatchItemState.Failed ->
        res.getString(R.string.settings_model_bulk_batch_item_failed) to Tone.Danger
    ModelSwitchBatchItemState.Running, "switching" ->
        res.getString(R.string.settings_model_bulk_batch_item_running) to Tone.Caution
    ModelSwitchBatchItemState.Skipped, "skipped_pinned" ->
        res.getString(R.string.settings_model_bulk_batch_item_skipped) to Tone.Neutral
    else ->
        res.getString(R.string.settings_model_bulk_batch_item_pending) to Tone.Neutral
}

private fun formatAppliedSummary(res: Resources, result: ModelSwitchAllResponse): String =
    if (result.targets.size > 1) {
        result.targets.joinToString(" + ") { it.providerName?.takeIf(String::isNotBlank) ?: it.provider.orEmpty() }
    } else {
        formatBulkBinding(res, result.target)
    }

internal fun pickRoleText(res: Resources, role: String): String? = when (role) {
    "main" -> res.getString(R.string.settings_model_bulk_role_main)
    "supervisor" -> res.getString(R.string.settings_model_bulk_role_supervisor)
    "background" -> res.getString(R.string.settings_model_bulk_role_background)
    else -> null
}

internal fun pickMeta(res: Resources, pick: ModelConversationPickOverride, now: Instant = Instant.now()): String? {
    val source = when (pick.source) {
        "app" -> R.string.settings_model_bulk_pick_source_app
        "start" -> R.string.settings_model_bulk_pick_source_start
        "tier" -> R.string.settings_model_bulk_pick_source_tier
        "switch" -> R.string.settings_model_bulk_pick_source_switch
        "chat" -> R.string.settings_model_bulk_pick_source_chat
        "last_good" -> R.string.settings_model_bulk_pick_source_last_good
        else -> null
    }?.let(res::getString)
    val time = pick.pickedAt?.takeIf { it.isNotBlank() }?.let { SentText.ago(res, it, now) }?.takeIf { it != "—" }
    return when {
        source != null && time != null -> res.getString(R.string.settings_model_bulk_pick_meta, source, time)
        else -> source ?: time
    }
}

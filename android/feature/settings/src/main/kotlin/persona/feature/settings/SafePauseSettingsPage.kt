package persona.feature.settings

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import persona.core.contracts.api.SafePauseController
import persona.core.contracts.api.SafePauseGrantState
import persona.core.contracts.api.SafePauseStatus
import persona.core.contracts.api.SafePauseSwitch
import persona.core.contracts.api.SafePauseTapAction
import persona.core.contracts.api.TcpAdbRestoreOutcome
import persona.core.contracts.api.WirelessAdbPauseOutcome
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JListPage
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rowPadding
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens

/** Each switch's title and subtitle on the page, in the order a pause turns them off. */
private val switchRows: List<Triple<SafePauseSwitch, Int, Int>> = listOf(
    Triple(SafePauseSwitch.Accessibility, R.string.settings_safe_pause_switch_accessibility, R.string.settings_safe_pause_switch_accessibility_subtitle),
    Triple(SafePauseSwitch.WirelessDebugging, R.string.settings_safe_pause_switch_wireless, R.string.settings_safe_pause_switch_wireless_subtitle),
    Triple(SafePauseSwitch.UsbDebugging, R.string.settings_safe_pause_switch_usb, R.string.settings_safe_pause_switch_usb_subtitle),
    Triple(SafePauseSwitch.DeveloperOptions, R.string.settings_safe_pause_switch_developer, R.string.settings_safe_pause_switch_developer_subtitle),
)

@StringRes
internal fun safePauseSwitchName(switch: SafePauseSwitch): Int = switchRows.first { it.first == switch }.second

/**
 * Banking / Privacy Safe Pause settings page.
 *
 * Whether Persona may write system settings (and a one-tap grant when it may not), which switches a pause turns off
 * with each one's current state, and one button that does what a tap on the tile or the widget does: pause, or
 * restore when paused.
 */
@Composable
internal fun SafePauseSettingsPage(
    controller: SafePauseController?,
    onBack: () -> Unit,
) {
    val status by (controller?.status ?: kotlinx.coroutines.flow.MutableStateFlow(SafePauseStatus()))
        .collectAsState()
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) {
        controller?.refresh()
    }
    val packageName = LocalContext.current.packageName
    val recorded = status.paused && status.pauseRecorded

    JListPage(title = stringResource(R.string.settings_safe_pause_title), onBack = onBack) {
        item("safe-pause-notice") {
            when {
                recorded && status.switchesPaused.isEmpty() -> JNotice(
                    text = stringResource(R.string.settings_safe_pause_paused_nothing),
                    title = stringResource(R.string.settings_safe_pause_status_paused),
                    status = Status.Idle,
                    icon = PersonaIcons.privacy,
                    modifier = Modifier.testTag("safe-pause-paused-notice"),
                )
                recorded -> {
                    val names = status.switchesPaused.sortedBy { it.ordinal }
                        .map { stringResource(safePauseSwitchName(it)) }
                        .joinToString(stringResource(R.string.settings_safe_pause_list_separator))
                    JNotice(
                        text = stringResource(R.string.settings_safe_pause_paused_switches, names),
                        title = stringResource(R.string.settings_safe_pause_status_paused),
                        status = Status.Idle,
                        icon = PersonaIcons.privacy,
                        modifier = Modifier.testTag("safe-pause-paused-notice"),
                    )
                }
                status.paused -> JNotice(
                    text = stringResource(R.string.settings_safe_pause_paused_banner),
                    title = stringResource(R.string.settings_safe_pause_status_paused),
                    status = Status.Idle,
                    icon = PersonaIcons.privacy,
                    modifier = Modifier.testTag("safe-pause-paused-notice"),
                )
                else -> JNotice(
                    text = stringResource(R.string.settings_safe_pause_intro),
                    icon = PersonaIcons.privacy,
                )
            }
        }
        if (status.paused && status.switchesLeftOn.isNotEmpty()) {
            item("safe-pause-left-on") {
                val names = status.switchesLeftOn.sortedBy { it.ordinal }
                    .map { stringResource(safePauseSwitchName(it)) }
                    .joinToString(stringResource(R.string.settings_safe_pause_list_separator))
                JNotice(
                    text = stringResource(
                        if (status.canWriteSecureSettings) R.string.settings_safe_pause_left_on_fix_refused
                        else R.string.settings_safe_pause_left_on_fix_grant,
                        names,
                    ),
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.settings_safe_pause_action_dev_options),
                    onAction = { controller?.openDeveloperOptions() },
                    modifier = Modifier
                        .padding(top = Tokens.Space.s)
                        .testTag("safe-pause-left-on-notice"),
                )
            }
        }
        if (!status.paused && status.tcpAdbRestore != TcpAdbRestoreOutcome.NotNeeded) {
            item("safe-pause-tcp-adb") {
                val manual = status.tcpAdbRestore == TcpAdbRestoreOutcome.ManualRequired
                JNotice(
                    text = stringResource(
                        if (manual) R.string.settings_safe_pause_tcp_adb_manual else R.string.settings_safe_pause_tcp_adb_restored,
                        status.tcpAdbPort,
                    ),
                    status = if (manual) Status.NeedsYou else Status.Idle,
                    modifier = Modifier
                        .padding(top = Tokens.Space.s)
                        .testTag("safe-pause-tcp-adb-notice"),
                )
            }
        }
        item("safe-pause-action") {
            val restore = status.tapAction == SafePauseTapAction.Restore
            JButton(
                text = stringResource(
                    when {
                        !restore -> R.string.settings_safe_pause_action_pause
                        status.restoreOpensSettings -> R.string.settings_safe_pause_action_restore_in_settings
                        else -> R.string.settings_safe_pause_action_restore
                    },
                ),
                onClick = { controller?.tap() },
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(top = Tokens.Space.m)
                    .testTag(if (restore) "safe-pause-restore-button" else "safe-pause-button"),
                kind = if (restore) JButtonKind.Secondary else JButtonKind.Primary,
                enabled = controller != null,
                icon = PersonaIcons.privacy,
            )
        }

        item("safe-pause-permission-header") {
            JSectionHeader(stringResource(R.string.settings_safe_pause_permission_header))
        }
        item("safe-pause-permission") {
            JGroupItem(GroupPosition.of(0, 1)) {
                JRow(
                    title = stringResource(R.string.settings_safe_pause_permission_title),
                    subtitle = stringResource(
                        if (status.canWriteSecureSettings) R.string.settings_safe_pause_permission_granted_subtitle
                        else R.string.settings_safe_pause_permission_missing_subtitle,
                    ),
                    subtitleLines = Int.MAX_VALUE,
                    leadingIcon = PersonaIcons.settings,
                    value = stringResource(
                        if (status.canWriteSecureSettings) R.string.settings_safe_pause_permission_granted
                        else R.string.settings_safe_pause_permission_missing,
                    ),
                    chevron = false,
                    modifier = Modifier.testTag("safe-pause-permission-row"),
                )
            }
        }
        if (!status.canWriteSecureSettings) {
            item("safe-pause-grant") {
                val busy = status.grantState == SafePauseGrantState.Granting ||
                    status.grantState == SafePauseGrantState.AwaitingApproval
                JButton(
                    text = stringResource(R.string.settings_safe_pause_grant),
                    onClick = { controller?.grantWriteSecureSettings() },
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(top = Tokens.Space.s)
                        .testTag("safe-pause-grant-button"),
                    kind = JButtonKind.Secondary,
                    enabled = controller != null && !busy,
                    loading = busy,
                    loadingText = stringResource(R.string.settings_safe_pause_granting),
                )
            }
            val grantNote = when (status.grantState) {
                SafePauseGrantState.Idle, SafePauseGrantState.Granting -> null
                SafePauseGrantState.AwaitingApproval -> R.string.settings_safe_pause_grant_awaiting
                SafePauseGrantState.FailedNoLocalAdb -> R.string.settings_safe_pause_grant_failed_no_adb
                SafePauseGrantState.FailedNotApproved -> R.string.settings_safe_pause_grant_failed_not_approved
                SafePauseGrantState.FailedNotGranted -> R.string.settings_safe_pause_grant_failed_not_granted
            }
            if (grantNote != null) {
                item("safe-pause-grant-note") {
                    JNotice(
                        text = stringResource(grantNote, packageName),
                        status = if (status.grantState == SafePauseGrantState.AwaitingApproval) Status.Working else Status.NeedsYou,
                        modifier = Modifier
                            .padding(top = Tokens.Space.s)
                            .testTag("safe-pause-grant-note"),
                    )
                }
            }
        }

        item("safe-pause-switches-header") {
            JSectionHeader(stringResource(R.string.settings_safe_pause_switches_header))
        }
        switchRows.forEachIndexed { index, (switch, titleRes, subtitleRes) ->
            item("safe-pause-switch-${switch.name}") {
                JGroupItem(GroupPosition.of(index, switchRows.size)) {
                    val now = stringResource(
                        if (switch in status.switchesOn) R.string.settings_safe_pause_switch_now_on
                        else R.string.settings_safe_pause_switch_now_off,
                    )
                    JSwitchRow(
                        title = stringResource(titleRes),
                        subtitle = stringResource(R.string.settings_safe_pause_switch_subtitle, stringResource(subtitleRes), now),
                        checked = switch in status.pauseSwitches,
                        onCheckedChange = { enabled -> controller?.setPauseSwitch(switch, enabled) },
                        enabled = controller != null && !status.paused,
                        modifier = Modifier.testTag("safe-pause-switch-${switch.name}"),
                        subtitleLines = Int.MAX_VALUE,
                        titleLines = 2,
                    )
                }
            }
        }
        if (status.paused && !recorded) {
            val adbHintRes = when (status.wirelessAdbOutcome) {
                WirelessAdbPauseOutcome.DisabledViaSecureSettings,
                WirelessAdbPauseOutcome.DisabledViaLoopbackAdb,
                -> R.string.settings_safe_pause_adb_hint_disabled.takeUnless { status.canWriteSecureSettings }
                WirelessAdbPauseOutcome.ManualRequired ->
                    R.string.settings_safe_pause_adb_hint_manual
                WirelessAdbPauseOutcome.AlreadyOff,
                WirelessAdbPauseOutcome.NotAttempted,
                -> null
            }
            if (adbHintRes != null) {
                item("safe-pause-adb-hint") {
                    JNotice(
                        text = stringResource(adbHintRes),
                        status = if (status.wirelessAdbOutcome == WirelessAdbPauseOutcome.ManualRequired) {
                            Status.NeedsYou
                        } else {
                            Status.Idle
                        },
                        modifier = Modifier
                            .padding(top = Tokens.Space.s)
                            .testTag("safe-pause-adb-hint"),
                    )
                }
            }
            item("safe-pause-dev-options") {
                JButton(
                    text = stringResource(R.string.settings_safe_pause_action_dev_options),
                    onClick = { controller?.openDeveloperOptions() },
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(top = Tokens.Space.s)
                        .testTag("safe-pause-dev-options-button"),
                    kind = JButtonKind.Secondary,
                    enabled = controller != null,
                )
            }
        }

        item("safe-pause-services-header") {
            JSectionHeader(stringResource(R.string.settings_safe_pause_services_header))
        }
        item("safe-pause-phone-control") {
            JGroupItem(GroupPosition.of(0, 2)) {
                JRow(
                    title = stringResource(R.string.settings_safe_pause_service_phone_control),
                    subtitle = stringResource(R.string.settings_safe_pause_service_phone_control_subtitle),
                    leadingIcon = PersonaIcons.privacy,
                    value = stringResource(
                        if (status.phoneControlAccessibilityEnabled) R.string.settings_safe_pause_service_on
                        else R.string.settings_safe_pause_service_off,
                    ),
                    chevron = false,
                )
            }
        }
        item("safe-pause-capsule-keeper") {
            JGroupItem(GroupPosition.of(1, 2)) {
                JRow(
                    title = stringResource(R.string.settings_safe_pause_service_capsule_keeper),
                    subtitle = stringResource(R.string.settings_safe_pause_service_capsule_keeper_subtitle),
                    leadingIcon = PersonaIcons.backgroundMonitor,
                    value = stringResource(
                        if (status.capsuleKeeperAccessibilityEnabled) R.string.settings_safe_pause_service_on
                        else R.string.settings_safe_pause_service_off,
                    ),
                    chevron = false,
                )
            }
        }
        item("safe-pause-tile-tip") {
            SettingsCaption(
                stringResource(R.string.settings_safe_pause_tile_tip),
                Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.m),
            )
        }
    }
}

import { t } from "../../i18n";
import { Button, Dialog, Pill } from "../../ui/atoms";
import { Segmented } from "../assistant/parts";
import { Row } from "./SettingsParts";

/** Every autonomy policy value the hub knows, in ascending autonomy order. */
export const ORCHESTRATION_POLICIES = ["guided", "model_led", "autonomous"] as const;
export type OrchestrationPolicy = (typeof ORCHESTRATION_POLICIES)[number];

/** The two tiers this personal build offers: Default (guided) and Autonomous. The hub still keeps model_led; a hub
 *  that reports it is shown as it is, with both tiers one click away. */
export const PERSONAL_ORCHESTRATION_POLICIES = ["guided", "autonomous"] as const satisfies readonly OrchestrationPolicy[];

export function isKnownOrchestrationPolicy(value: string): value is OrchestrationPolicy {
  return (ORCHESTRATION_POLICIES as readonly string[]).includes(value);
}

function tierHint(value: string): string {
  if (value === "model_led") return t("settings-assistantsettings.orchestration_policy_model_led_legacy");
  if (isKnownOrchestrationPolicy(value)) {
    return t(`settings-assistantsettings.orchestration_policy_desc_${value}`);
  }
  return t("settings-assistantsettings.orchestration_policy_hint");
}

/**
 * Shared two-tier autonomy selector (Default / Autonomous) used by both Settings v2 AutomationPage and legacy
 * AssistantSettings. A value outside the two (model_led, or one from a newer hub) shows as a pill and selects neither.
 */
export function OrchestrationPolicyRow({
  value,
  disabled,
  onSelect,
}: {
  value: string;
  disabled?: boolean;
  onSelect: (policy: OrchestrationPolicy) => void;
}) {
  const offered = (PERSONAL_ORCHESTRATION_POLICIES as readonly string[]).includes(value);
  const current = value === "model_led" ? `${t("settings-assistantsettings.orchestration_policy_model_led")} (model_led)` : value;
  return (
    <Row
      anchor="orchestration-policy"
      label={t("settings-assistantsettings.orchestration_policy")}
      hint={tierHint(value)}
      wrapHint
      wrapLabel
      stackOnNarrow
    >
      <div className="flex flex-wrap items-center gap-2">
        {!offered && <Pill data-orchestration-policy-current={value}>{current}</Pill>}
        <Segmented<string>
          label={t("settings-assistantsettings.orchestration_policy")}
          testId="orchestration-policy-segmented"
          value={offered ? value : ""}
          disabled={disabled}
          compact
          wrap
          options={PERSONAL_ORCHESTRATION_POLICIES.map((policy) => ({
            v: policy,
            label: t(`settings-assistantsettings.orchestration_policy_${policy}`),
            testId: `orchestration-policy-${policy}`,
          }))}
          onChange={(next) => {
            if (isKnownOrchestrationPolicy(next)) onSelect(next);
          }}
        />
      </div>
    </Row>
  );
}

/**
 * Explicit second-step confirmation dialog shown before escalating to Full Autonomy (`autonomous`).
 * Submits only when confirmed; downgrades never open this dialog.
 */
export function AutonomousConfirmDialog({
  open,
  busy,
  onCancel,
  onConfirm,
}: {
  open: boolean;
  busy?: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  return (
    <Dialog
      open={open}
      onClose={() => {
        if (!busy) onCancel();
      }}
      title={t("settings-assistantsettings.autonomous_confirm_title")}
      width={480}
      footer={
        <div className="flex flex-wrap items-center justify-end gap-2">
          <Button tone="quiet" disabled={busy} onClick={onCancel}>
            {t("common.cancel")}
          </Button>
          <Button
            tone="primary"
            busy={busy}
            disabled={busy}
            testId="autonomous-confirm-submit"
            onClick={onConfirm}
          >
            {t("settings-assistantsettings.autonomous_confirm_action")}
          </Button>
        </div>
      }
    >
      <div className="space-y-3" data-autonomous-confirm-dialog="">
        <p className="text-meta leading-relaxed text-ink-2">
          {t("settings-assistantsettings.autonomous_confirm_intro")}
        </p>
        <ul className="list-disc space-y-2 rounded-card border border-line bg-inset py-3 pr-3.5 pl-7 text-submeta leading-relaxed text-ink-2">
          <li>{t("settings-assistantsettings.autonomous_confirm_boundary_physical")}</li>
          <li>{t("settings-assistantsettings.autonomous_confirm_boundary_owner_only")}</li>
          <li>{t("settings-assistantsettings.autonomous_confirm_boundary_downgrade")}</li>
        </ul>
      </div>
    </Dialog>
  );
}

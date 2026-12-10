import { t } from "../../i18n";
import { Pill, Row, Switch } from "./SettingsParts";

/** The three prompt-slimming switches the hub keeps as their own settings (assistant.prompt_runtime_slim,
 *  assistant.prompt_context_dedup, assistant.prompt_worker_slim). The hub reports each one's effective value:
 *  under Autonomous it is always on (the tier turns them on without changing what you set), otherwise what you set. */
export const PROMPT_SLIM_FIELDS = ["prompt_runtime_slim", "prompt_context_dedup", "prompt_worker_slim"] as const;
export type PromptSlimField = (typeof PROMPT_SLIM_FIELDS)[number];
export type PromptSlimInfo = Partial<Record<PromptSlimField, boolean>> & { orchestration_policy?: string };

const ANCHORS: Record<PromptSlimField, string> = {
  prompt_runtime_slim: "prompt-runtime-slim",
  prompt_context_dedup: "prompt-context-dedup",
  prompt_worker_slim: "prompt-worker-slim",
};

/** True when the hub reports at least one of the switches (an older hub leaves them out, and they stay hidden). */
export function hasPromptSlim(info: PromptSlimInfo | null | undefined): boolean {
  return PROMPT_SLIM_FIELDS.some((field) => typeof info?.[field] === "boolean");
}

/**
 * The switches under the orchestration tier, shared by Settings v2 AutomationPage and legacy AssistantSettings. Under
 * Autonomous they read on and are disabled, labelled "Enabled with Autonomous", and never write; otherwise each one
 * saves only its own field through onChange.
 */
export function PromptSlimRows({
  info,
  disabled,
  busyField,
  onChange,
}: {
  info: PromptSlimInfo;
  disabled?: boolean;
  busyField?: string | null;
  onChange: (field: PromptSlimField, on: boolean) => void;
}) {
  const autonomous = info.orchestration_policy === "autonomous";
  return (
    <>
      {PROMPT_SLIM_FIELDS.map((field) => {
        const value = info[field];
        if (typeof value !== "boolean") return null;
        const label = t(`settings-assistantsettings.${field}`);
        const hint = t(`settings-assistantsettings.${field}_hint`);
        const locked = t("settings-assistantsettings.prompt_slim_with_autonomous");
        // On a narrow screen the pill would squeeze the label, so the note leads the hint there instead.
        return (
          <Row
            key={field}
            anchor={ANCHORS[field]}
            label={label}
            hint={autonomous ? <><span className="sm:hidden" data-prompt-slim-note="">{locked} · </span>{hint}</> : hint}
            wrapHint
          >
            <div className="flex items-center gap-2" data-prompt-slim={field} data-locked={autonomous ? "autonomous" : undefined}>
              {autonomous && <Pill size="sm" className="max-sm:hidden">{locked}</Pill>}
              <Switch
                on={autonomous || value}
                disabled={autonomous || disabled || busyField === field}
                title={autonomous ? locked : undefined}
                onChange={(on) => {
                  if (!autonomous) onChange(field, on);
                }}
                label={label}
              />
            </div>
          </Row>
        );
      })}
    </>
  );
}

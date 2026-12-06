import { useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import { ApiError, errorText } from "../../lib/api";
import { ALL_EFFORTS, providerModels, type AgentModel } from "../../lib/launcher-models";
import {
  bulkConversationBatch,
  conversationKey,
  conversationSelectable,
  formatBindingSummary,
  modelOverrides,
  resetModelOverrides,
  restoreBulkConversations,
  switchAllModels,
  type ModelBulkConversationChange,
  type ModelBulkConversationsReport,
  type ModelOverridesSummary,
  type ModelResetOverridesResponse,
  type ModelSwitchAllRequest,
  type ModelSwitchAllResponse,
} from "../../lib/model-bulk";
import { modelProviderTitle, type ModelProvider } from "../../lib/model-config";
import { rollbackModelProfile } from "../../lib/model-profiles";
import { effortTitle } from "../../lib/session-actions";
import { onHubEvent } from "../../lib/store";
import { Button, Dialog, toast } from "../../ui/atoms";
import { Pill, settingsInputClass } from "./SettingsParts";

const CUSTOM_MODEL_SENTINEL = "__custom__";

export interface ModelSwitchAllCardProps {
  manager?: string;
  providers: ModelProvider[];
  activeProfileName?: string;
  onChanged: () => void;
}

export function ModelSwitchAllCard({ manager, providers, activeProfileName, onChanged }: ModelSwitchAllCardProps) {
  const selectableProviders = useMemo(
    () => providers.filter((p) => !p.hidden && p.kind !== "plugin"),
    [providers],
  );
  const [supported, setSupported] = useState<boolean | null>(null);
  const [overrides, setOverrides] = useState<ModelOverridesSummary>({ conversation_picks: [], routine_overrides: [] });
  const [providerId, setProviderId] = useState("");
  const [modelMode, setModelMode] = useState<string>("");
  const [customModel, setCustomModel] = useState("");
  const [effort, setEffort] = useState("");
  const [includeSubPurposes, setIncludeSubPurposes] = useState(true);
  const [includeTiers, setIncludeTiers] = useState(Boolean(activeProfileName));
  const [clearPicks, setClearPicks] = useState(false);
  const [clearRoutines, setClearRoutines] = useState(false);
  const [listedModels, setListedModels] = useState<{ provider: string; items: { id: string; label: string }[]; loading: boolean }>({
    provider: "",
    items: [],
    loading: false,
  });
  const [preview, setPreview] = useState<ModelSwitchAllResponse | null>(null);
  const [previewBusy, setPreviewBusy] = useState(false);
  const [applyBusy, setApplyBusy] = useState(false);
  const [error, setError] = useState("");
  // Conversations the person unticked in the preview, by conversationKey.
  const [excluded, setExcluded] = useState<ReadonlySet<string>>(new Set());
  // The master switch for the main and resident supervisor conversations. Off by default: switching a live
  // conversation can hand it over to a new launcher, a heavier step the person turns on themselves.
  const [switchConversations, setSwitchConversations] = useState(false);
  const [result, setResult] = useState<ModelBulkConversationsReport | null>(null);
  const [resultBusy, setResultBusy] = useState(false);
  const [resultError, setResultError] = useState("");

  const [resetPreview, setResetPreview] = useState<ModelResetOverridesResponse | null>(null);
  const [resetBusy, setResetBusy] = useState(false);
  const [resetPicks, setResetPicks] = useState(true);
  const [resetRoutines, setResetRoutines] = useState(true);
  const [resetError, setResetError] = useState("");

  const activeTouched = useRef(false);
  useEffect(() => {
    if (!activeTouched.current) setIncludeTiers(Boolean(activeProfileName));
  }, [activeProfileName]);

  useEffect(() => {
    if (selectableProviders.length === 0) return;
    if (!providerId || !selectableProviders.some((p) => p.id === providerId)) {
      setProviderId(selectableProviders[0].id);
      setModelMode("");
      setCustomModel("");
      setEffort("");
    }
  }, [selectableProviders, providerId]);

  const loadOverrides = async (signal?: AbortSignal) => {
    try {
      const res = await modelOverrides(manager, signal);
      if (signal?.aborted) return;
      if (res === null) {
        setSupported(false);
        return;
      }
      setSupported(true);
      // A partial answer (a hub or a stub without one of the lists) counts as empty lists, never a crash.
      setOverrides({
        conversation_picks: Array.isArray(res.conversation_picks) ? res.conversation_picks : [],
        routine_overrides: Array.isArray(res.routine_overrides) ? res.routine_overrides : [],
      });
    } catch (e) {
      if (signal?.aborted) return;
      if (e instanceof ApiError && e.status === 404) {
        setSupported(false);
      }
    }
  };

  useEffect(() => {
    setSupported(null);
    const ac = new AbortController();
    void loadOverrides(ac.signal);
    return () => ac.abort();
  }, [manager]);

  useEffect(() => {
    if (!supported) return;
    return onHubEvent("model_profile", () => {
      void loadOverrides();
    });
  }, [supported, manager]);

  const selectedProvider = useMemo(
    () => selectableProviders.find((p) => p.id === providerId),
    [selectableProviders, providerId],
  );

  useEffect(() => {
    if (!supported || !selectedProvider) return;
    if (selectedProvider.kind === "api") {
      const items = (selectedProvider.models ?? []).map((m) => ({
        id: m.id,
        label: m.name && m.name !== m.id ? `${m.name} (${m.id})` : m.id,
      }));
      setListedModels({ provider: selectedProvider.id, items, loading: false });
      return;
    }
    const ac = new AbortController();
    setListedModels({ provider: selectedProvider.id, items: [], loading: true });
    void providerModels(selectedProvider.id, { manager, signal: ac.signal })
      .then((res) => {
        if (ac.signal.aborted) return;
        const items = (res?.models ?? []).map((m: AgentModel) => ({
          id: m.id,
          label: m.name && m.name !== m.id ? `${m.name} (${m.id})` : m.id,
        }));
        setListedModels({ provider: selectedProvider.id, items, loading: false });
      })
      .catch(() => {
        if (!ac.signal.aborted) setListedModels({ provider: selectedProvider.id, items: [], loading: false });
      });
    return () => ac.abort();
  }, [supported, selectedProvider?.id, selectedProvider?.kind, manager]);

  if (!supported || selectableProviders.length === 0) return null;

  const chosenModel = modelMode === CUSTOM_MODEL_SENTINEL ? customModel.trim() : modelMode;
  const effortOptions = selectedProvider?.kind === "api" ? ["off", ...ALL_EFFORTS] : ALL_EFFORTS;
  const totalOverrides = overrides.conversation_picks.length + overrides.routine_overrides.length;

  const buildRequest = (dryRun: boolean): ModelSwitchAllRequest => {
    const req: ModelSwitchAllRequest = {
      provider: providerId,
      model: chosenModel || undefined,
      effort: effort || undefined,
      include_sub_purposes: includeSubPurposes,
      include_tiers: includeTiers,
      clear_conversation_picks: clearPicks,
      clear_routine_overrides: clearRoutines,
      dry_run: dryRun,
    };
    // Only a hub whose preview listed conversations is told about them: an older one rejects unknown fields.
    if (!dryRun && preview?.conversations_supported && switchConversations) {
      req.include_conversations = true;
      const out = (preview.conversations ?? []).filter((c) => excluded.has(conversationKey(c)));
      if (out.length > 0) {
        req.exclude_conversations = out.map((c) => ({ machine_id: c.machine_id, session_id: c.session_id }));
      }
    }
    return req;
  };

  const openPreview = async () => {
    if (!providerId || previewBusy) return;
    setPreviewBusy(true);
    setError("");
    try {
      const res = await switchAllModels(buildRequest(true), manager);
      setExcluded(new Set());
      setSwitchConversations(false);
      setPreview(res);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setPreviewBusy(false);
    }
  };

  const confirmSwitch = async () => {
    if (!preview || applyBusy) return;
    setApplyBusy(true);
    setError("");
    try {
      const res = await switchAllModels(buildRequest(false), manager);
      setPreview(null);
      onChanged();
      void loadOverrides();
      if (res.conversation_batch_id) {
        setResultError("");
        setResult({
          batch_id: res.conversation_batch_id,
          settled: Boolean(res.conversations_settled),
          conversations: (res.conversations ?? []).filter((c) => c.outcome !== "unchanged"),
        });
      }
      const changedTotal = res.purposes.length + res.tiers.length;
      const clearedTotal = res.conversation_picks.length + res.routine_overrides.length;
      const message =
        changedTotal === 0 && clearedTotal === 0 && res.conversation_batch_id
          ? t("settings-modelconfiguration.bulk_conversations_started")
          : changedTotal > 0 && clearedTotal > 0
          ? t("settings-modelconfiguration.bulk_applied_with_overrides", { changed: changedTotal, cleared: clearedTotal })
          : changedTotal > 0
            ? t("settings-modelconfiguration.bulk_applied", { count: changedTotal })
            : t("settings-modelconfiguration.bulk_overrides_cleared", { count: clearedTotal });
      let undone = false;
      toast(
        message,
        "ok",
        res.rollback_available
          ? {
              label: t("settings-modelconfiguration.undo"),
              run: () => {
                if (undone) return;
                undone = true;
                void rollbackModelProfile(manager)
                  .then(() => {
                    onChanged();
                    void loadOverrides();
                    toast(t("settings-modelconfiguration.bulk_rolled_back"), "ok");
                  })
                  .catch((e) => {
                    undone = false;
                    toast(errorText(e), "error");
                  });
              },
            }
          : undefined,
      );
    } catch (e) {
      setError(errorText(e));
    } finally {
      setApplyBusy(false);
    }
  };

  const openResetDialog = async () => {
    setResetBusy(true);
    setResetError("");
    try {
      const res = await resetModelOverrides(
        { clear_conversation_picks: true, clear_routine_overrides: true, dry_run: true },
        manager,
      );
      setResetPicks(res.conversation_picks.length > 0);
      setResetRoutines(res.routine_overrides.length > 0);
      setResetPreview(res);
    } catch (e) {
      toast(errorText(e), "error");
    } finally {
      setResetBusy(false);
    }
  };

  const confirmResetOverrides = async () => {
    if (!resetPreview || resetBusy) return;
    setResetBusy(true);
    setResetError("");
    try {
      const res = await resetModelOverrides(
        { clear_conversation_picks: resetPicks, clear_routine_overrides: resetRoutines, dry_run: false },
        manager,
      );
      setResetPreview(null);
      onChanged();
      void loadOverrides();
      const count = res.conversation_picks.length + res.routine_overrides.length;
      toast(t("settings-modelconfiguration.bulk_overrides_cleared", { count }), "ok");
    } catch (e) {
      setResetError(errorText(e));
    } finally {
      setResetBusy(false);
    }
  };

  const previewConversations = preview?.conversations ?? [];
  const selectableConversations = previewConversations.filter(conversationSelectable);
  const selectedConversations = switchConversations
    ? selectableConversations.filter((c) => !excluded.has(conversationKey(c))).length
    : 0;
  const showConversationToggle = Boolean(preview?.conversations_supported) && selectableConversations.length > 0;
  const previewChangeCount = preview
    ? preview.purposes.length +
      preview.tiers.length +
      preview.conversation_picks.length +
      preview.routine_overrides.length +
      selectedConversations
    : 0;
  const toggleConversation = (c: ModelBulkConversationChange, on: boolean) => {
    setExcluded((prev) => {
      const next = new Set(prev);
      if (on) next.delete(conversationKey(c));
      else next.add(conversationKey(c));
      return next;
    });
  };
  const refreshResult = async () => {
    if (!result?.batch_id || resultBusy) return;
    setResultBusy(true);
    setResultError("");
    try {
      const next = await bulkConversationBatch(result.batch_id, manager);
      setResult(mergeConversationReport(result, next));
    } catch (e) {
      setResultError(errorText(e));
    } finally {
      setResultBusy(false);
    }
  };
  const restoreResult = async () => {
    if (!result?.batch_id || resultBusy) return;
    setResultBusy(true);
    setResultError("");
    try {
      const next = await restoreBulkConversations(result.batch_id, manager);
      setResult(mergeConversationReport(result, next));
      toast(t("settings-modelconfiguration.bulk_result_restoring"), "ok");
    } catch (e) {
      setResultError(errorText(e));
    } finally {
      setResultBusy(false);
    }
  };
  const resetSelectedCount =
    (resetPicks ? resetPreview?.conversation_picks.length ?? 0 : 0) +
    (resetRoutines ? resetPreview?.routine_overrides.length ?? 0 : 0);
  const fmt = (b?: { provider?: string; provider_name?: string; model?: string; effort?: string }) =>
    formatBindingSummary(b, effortTitle, t("settings-modelconfiguration.provider_default"));

  return (
    <div data-testid="model-switch-all-card" className="mb-4 rounded-card bg-surface px-3.5 py-3 shadow-card">
      <div className="mb-2 flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 flex-1">
          <h3 className="text-label font-semibold text-ink">{t("settings-modelconfiguration.bulk_title")}</h3>
          <p className="mt-0.5 text-submeta leading-relaxed text-ink-3">{t("settings-modelconfiguration.bulk_hint")}</p>
        </div>
        <Button
          tone="quiet"
          size="sm"
          testId="reset-overrides-btn"
          busy={resetBusy && !resetPreview}
          onClick={() => void openResetDialog()}
        >
          {totalOverrides > 0
            ? t("settings-modelconfiguration.bulk_reset_overrides_count", { count: totalOverrides })
            : t("settings-modelconfiguration.bulk_reset_overrides")}
        </Button>
      </div>

      <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
        <label className="flex flex-col gap-1">
          <span className="text-submeta font-medium text-ink-2">{t("settings-modelconfiguration.model_provider")}</span>
          <select
            aria-label={t("settings-modelconfiguration.model_provider")}
            data-testid="switch-all-provider"
            value={providerId}
            onChange={(e) => {
              setProviderId(e.target.value);
              setModelMode("");
              setCustomModel("");
              setEffort("");
              setError("");
            }}
            className={settingsInputClass}
          >
            {selectableProviders.map((p) => (
              <option key={p.id} value={p.id}>
                {modelProviderTitle(p)}
                {p.kind === "api" ? ` (${t("settings-modelconfiguration.bulk_kind_api")})` : ""}
              </option>
            ))}
          </select>
        </label>

        <label className="flex flex-col gap-1">
          <span className="text-submeta font-medium text-ink-2">{t("settings-modelconfiguration.specific_model")}</span>
          <select
            aria-label={t("settings-modelconfiguration.specific_model")}
            data-testid="switch-all-model"
            value={modelMode}
            onChange={(e) => setModelMode(e.target.value)}
            className={settingsInputClass}
          >
            <option value="">
              {selectedProvider?.model
                ? t("settings-modelconfiguration.bulk_provider_default_named", { model: selectedProvider.model })
                : t("settings-modelconfiguration.provider_default")}
            </option>
            {listedModels.provider === providerId &&
              listedModels.items.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.label}
                </option>
              ))}
            <option value={CUSTOM_MODEL_SENTINEL}>{t("settings-modelconfiguration.api_model_other")}</option>
          </select>
        </label>

        <label className="flex flex-col gap-1">
          <span className="text-submeta font-medium text-ink-2">{t("settings-modelconfiguration.effort")}</span>
          <select
            aria-label={t("settings-modelconfiguration.effort")}
            data-testid="switch-all-effort"
            value={effort}
            onChange={(e) => setEffort(e.target.value)}
            className={settingsInputClass}
          >
            <option value="">{t("settings-modelconfiguration.follow_default")}</option>
            {effortOptions.map((level) => (
              <option key={level} value={level}>
                {level === "off" ? t("settings-modelconfiguration.api_effort_off") : effortTitle(level)}
              </option>
            ))}
          </select>
        </label>
      </div>

      {modelMode === CUSTOM_MODEL_SENTINEL && (
        <div className="mt-2">
          <input
            type="text"
            value={customModel}
            onChange={(e) => setCustomModel(e.target.value)}
            placeholder={t("settings-modelconfiguration.api_model_id")}
            aria-label={t("settings-modelconfiguration.api_model_id")}
            data-testid="switch-all-custom-model"
            className={settingsInputClass}
          />
        </div>
      )}

      <div className="mt-3 flex flex-col gap-1.5 text-submeta text-ink-2">
        <label className="flex cursor-pointer items-center gap-2">
          <input
            type="checkbox"
            data-testid="switch-all-opt-sub"
            checked={includeSubPurposes}
            onChange={(e) => setIncludeSubPurposes(e.target.checked)}
          />
          <span>{t("settings-modelconfiguration.bulk_opt_sub_purposes")}</span>
        </label>
        <label className="flex cursor-pointer items-center gap-2">
          <input
            type="checkbox"
            data-testid="switch-all-opt-tiers"
            checked={includeTiers}
            onChange={(e) => {
              activeTouched.current = true;
              setIncludeTiers(e.target.checked);
            }}
          />
          <span>
            {activeProfileName
              ? t("settings-modelconfiguration.bulk_opt_tiers_named", { profile: activeProfileName })
              : t("settings-modelconfiguration.bulk_opt_tiers")}
          </span>
        </label>
        <label className="flex cursor-pointer items-center gap-2">
          <input
            type="checkbox"
            data-testid="switch-all-opt-picks"
            checked={clearPicks}
            onChange={(e) => setClearPicks(e.target.checked)}
          />
          <span>
            {t("settings-modelconfiguration.bulk_opt_clear_picks", { count: overrides.conversation_picks.length })}
          </span>
        </label>
        <label className="flex cursor-pointer items-center gap-2">
          <input
            type="checkbox"
            data-testid="switch-all-opt-routines"
            checked={clearRoutines}
            onChange={(e) => setClearRoutines(e.target.checked)}
          />
          <span>
            {t("settings-modelconfiguration.bulk_opt_clear_routines", { count: overrides.routine_overrides.length })}
          </span>
        </label>
      </div>

      {error && (
        <p role="alert" className="mt-2 text-submeta text-red">
          {error}
        </p>
      )}

      <div className="mt-3 flex items-center justify-between gap-2">
        <span className="text-submeta text-ink-3">{t("settings-modelconfiguration.bulk_next_turn_note")}</span>
        <Button
          tone="primary"
          size="sm"
          testId="switch-all-preview-btn"
          busy={previewBusy}
          disabled={!providerId || previewBusy}
          onClick={() => void openPreview()}
        >
          {t("settings-modelconfiguration.bulk_preview_action")}
        </Button>
      </div>

      <Dialog
        open={Boolean(preview)}
        onClose={() => !applyBusy && setPreview(null)}
        title={t("settings-modelconfiguration.bulk_preview_title")}
        width={520}
        footer={
          <div className="flex items-center justify-end gap-2">
            <Button tone="quiet" disabled={applyBusy} onClick={() => setPreview(null)}>
              {t("settings-modelconfiguration.bulk_cancel")}
            </Button>
            <Button
              tone="primary"
              testId="switch-all-confirm-btn"
              busy={applyBusy}
              disabled={applyBusy || previewChangeCount === 0}
              onClick={() => void confirmSwitch()}
            >
              {t("settings-modelconfiguration.bulk_confirm_action")}
            </Button>
          </div>
        }
      >
        {preview && (
          <div className="flex flex-col gap-3 text-label">
            <div className="rounded-control bg-inset px-3 py-2">
              <div className="text-submeta text-ink-3">{t("settings-modelconfiguration.bulk_target_label")}</div>
              <div className="font-medium text-ink" data-testid="switch-all-preview-target">
                {fmt(preview.target)}
              </div>
            </div>

            {previewChangeCount === 0 && (
              <p className="text-submeta text-ink-3" data-testid="switch-all-no-changes">
                {t("settings-modelconfiguration.bulk_nothing_to_change")}
              </p>
            )}

            {preview.purposes.length > 0 && (
              <div data-testid="switch-all-preview-purposes">
                <div className="mb-1 text-submeta font-semibold text-ink-2">
                  {t("settings-modelconfiguration.bulk_section_purposes", { count: preview.purposes.length })}
                </div>
                <div className="divide-y divide-line rounded-control bg-inset px-3">
                  {preview.purposes.map((item) => (
                    <div key={item.purpose_id} className="py-2">
                      <div className="flex items-center gap-1.5 font-medium text-ink">
                        <span>{item.name}</span>
                        {item.sub_purpose && <Pill>{t("settings-modelconfiguration.bulk_sub_badge")}</Pill>}
                      </div>
                      <div className="mt-0.5 text-submeta text-ink-3">
                        {fmt(item.before)} → <span className="text-ink">{fmt(item.after)}</span>
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {preview.tiers.length > 0 && (
              <div data-testid="switch-all-preview-tiers">
                <div className="mb-1 text-submeta font-semibold text-ink-2">
                  {t("settings-modelconfiguration.bulk_section_tiers", {
                    count: preview.tiers.length,
                    profile: preview.active_profile_name || preview.active_profile_id || "",
                  })}
                </div>
                <div className="divide-y divide-line rounded-control bg-inset px-3">
                  {preview.tiers.map((item) => (
                    <div key={item.tier} className="py-2">
                      <div className="font-medium text-ink">{item.tier}</div>
                      <div className="mt-0.5 text-submeta text-ink-3">
                        {fmt(item.before)} → <span className="text-ink">{fmt(item.after)}</span>
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {preview.conversation_picks.length > 0 && (
              <div data-testid="switch-all-preview-picks">
                <div className="mb-1 text-submeta font-semibold text-ink-2">
                  {t("settings-modelconfiguration.bulk_section_picks", { count: preview.conversation_picks.length })}
                </div>
                <div className="divide-y divide-line rounded-control bg-inset px-3">
                  {preview.conversation_picks.map((item) => (
                    <div key={item.session_id} className="py-2">
                      <div className="font-medium text-ink">{item.title}</div>
                      <div className="text-submeta text-ink-3">{fmt(item.current)}</div>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {preview.routine_overrides.length > 0 && (
              <div data-testid="switch-all-preview-routines">
                <div className="mb-1 text-submeta font-semibold text-ink-2">
                  {t("settings-modelconfiguration.bulk_section_routines", { count: preview.routine_overrides.length })}
                </div>
                <div className="divide-y divide-line rounded-control bg-inset px-3">
                  {preview.routine_overrides.map((item) => (
                    <div key={item.task_id} className="py-2">
                      <div className="font-medium text-ink">{item.title}</div>
                      <div className="text-submeta text-ink-3">{fmt(item.current)}</div>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {preview.conversations_supported && (
              <div data-testid="switch-all-preview-conversations">
                <div className="mb-1 text-submeta font-semibold text-ink-2">
                  {t("settings-modelconfiguration.bulk_section_conversations", { count: previewConversations.length })}
                </div>
                {/* The master switch sits right under the heading: off folds the list away, on opens it below. */}
                {showConversationToggle && (
                  <label
                    data-testid="switch-all-conversations-toggle"
                    className="mb-1.5 flex cursor-pointer items-start gap-2 rounded-control border border-line bg-surface px-3 py-2"
                  >
                    <input
                      type="checkbox"
                      className="mt-0.5"
                      data-testid="switch-all-conversations-toggle-input"
                      checked={switchConversations}
                      disabled={applyBusy}
                      onChange={(e) => setSwitchConversations(e.target.checked)}
                    />
                    <span className="min-w-0">
                      <span className="block text-label font-medium text-ink">
                        {t("settings-modelconfiguration.bulk_conversations_toggle")}
                      </span>
                      <span className="block text-submeta text-ink-3" data-testid="switch-all-conversations-toggle-hint">
                        {switchConversations
                          ? t("settings-modelconfiguration.bulk_conversations_toggle_on", { count: selectedConversations })
                          : t("settings-modelconfiguration.bulk_conversations_toggle_off")}
                      </span>
                    </span>
                  </label>
                )}
                {showConversationToggle && !switchConversations ? (
                  <p className="text-submeta text-ink-2" data-testid="switch-all-conversations-off">
                    {t("settings-modelconfiguration.bulk_conversations_off_note", { count: selectableConversations.length })}
                  </p>
                ) : previewConversations.length > 0 ? (
                  <>
                    <p className="mb-1.5 text-submeta text-ink-3">{t("settings-modelconfiguration.bulk_conversations_hint")}</p>
                    <div className="divide-y divide-line rounded-control bg-inset px-3">
                      {previewConversations.map((item) => (
                        <ConversationRow
                          key={conversationKey(item)}
                          item={item}
                          fmt={fmt}
                          checked={conversationSelectable(item) ? !excluded.has(conversationKey(item)) : undefined}
                          onToggle={(on) => toggleConversation(item, on)}
                        />
                      ))}
                    </div>
                  </>
                ) : (
                  <p className="text-submeta text-ink-3">{t("settings-modelconfiguration.bulk_conversations_none")}</p>
                )}
                <p className="mt-1.5 text-submeta text-ink-3" data-testid="switch-all-agents-untouched">
                  {t("settings-modelconfiguration.bulk_conversations_agents_untouched", { count: preview.active_agents ?? 0 })}
                </p>
              </div>
            )}

            {preview.skipped.length > 0 && (
              <div data-testid="switch-all-preview-skipped">
                <div className="mb-1 text-submeta font-semibold text-ink-2">
                  {t("settings-modelconfiguration.bulk_section_skipped", { count: preview.skipped.length })}
                </div>
                <div className="divide-y divide-line rounded-control bg-inset px-3">
                  {preview.skipped.map((item, idx) => {
                    const warn = item.code !== "already_matches";
                    return (
                      <div key={`${item.purpose_id || item.tier || item.name}-${idx}`} className="py-2">
                        <div className="flex items-center justify-between gap-2">
                          <span className="font-medium text-ink">{item.name}</span>
                          <Pill tone={warn ? "orange" : undefined}>
                            {warn
                              ? t("settings-modelconfiguration.bulk_skip_badge")
                              : t("settings-modelconfiguration.bulk_same_badge")}
                          </Pill>
                        </div>
                        <div className={`mt-0.5 text-submeta ${warn ? "text-orange" : "text-ink-3"}`}>{item.reason}</div>
                      </div>
                    );
                  })}
                </div>
              </div>
            )}

            {preview.rollback_available && (
              <p className="text-submeta text-ink-3">{t("settings-modelconfiguration.bulk_rollback_hint")}</p>
            )}
            {selectedConversations > 0 && (
              <p className="text-submeta text-ink-3" data-testid="switch-all-undo-scope">
                {t("settings-modelconfiguration.bulk_conversations_undo_scope")}
              </p>
            )}
          </div>
        )}
      </Dialog>

      <Dialog
        open={Boolean(result)}
        onClose={() => !resultBusy && setResult(null)}
        title={t("settings-modelconfiguration.bulk_result_title")}
        width={520}
        footer={
          <>
            <Button
              tone="quiet"
              testId="switch-all-result-restore"
              busy={resultBusy}
              disabled={resultBusy || !result?.batch_id || Boolean(result?.restore_of)}
              onClick={() => void restoreResult()}
            >
              {t("settings-modelconfiguration.bulk_result_restore")}
            </Button>
            {!result?.settled && (
              <Button tone="quiet" testId="switch-all-result-refresh" disabled={resultBusy} onClick={() => void refreshResult()}>
                {t("settings-modelconfiguration.bulk_result_refresh")}
              </Button>
            )}
            <Button tone="primary" disabled={resultBusy} onClick={() => setResult(null)}>
              {t("settings-modelconfiguration.bulk_result_close")}
            </Button>
          </>
        }
      >
        {result && (
          <div className="flex flex-col gap-3 text-label" data-testid="switch-all-result">
            {result.restore_of && (
              <p className="text-submeta text-ink-2">{t("settings-modelconfiguration.bulk_result_restoring")}</p>
            )}
            <div className="divide-y divide-line rounded-control bg-inset px-3">
              {result.conversations.map((item) => (
                <ConversationRow key={conversationKey(item)} item={item} fmt={fmt} />
              ))}
            </div>
            {!result.settled && (
              <p className="text-submeta text-ink-3">{t("settings-modelconfiguration.bulk_result_pending")}</p>
            )}
            <p className="text-submeta text-ink-3" data-testid="switch-all-result-undo-scope">
              {t("settings-modelconfiguration.bulk_conversations_undo_scope")}
            </p>
            {resultError && (
              <p role="alert" className="text-submeta text-red">
                {resultError}
              </p>
            )}
          </div>
        )}
      </Dialog>

      <Dialog
        open={Boolean(resetPreview)}
        onClose={() => !resetBusy && setResetPreview(null)}
        title={t("settings-modelconfiguration.bulk_reset_dialog_title")}
        width={480}
        footer={
          <>
            <Button tone="quiet" disabled={resetBusy} onClick={() => setResetPreview(null)}>
              {t("settings-modelconfiguration.bulk_cancel")}
            </Button>
            <Button
              tone="primary"
              testId="reset-overrides-confirm-btn"
              busy={resetBusy}
              disabled={resetBusy || resetSelectedCount === 0}
              onClick={() => void confirmResetOverrides()}
            >
              {t("settings-modelconfiguration.bulk_reset_confirm_action")}
            </Button>
          </>
        }
      >
        {resetPreview && (
          <div className="flex flex-col gap-3 text-label">
            <p className="text-submeta text-ink-3">{t("settings-modelconfiguration.bulk_reset_dialog_hint")}</p>
            {resetPreview.conversation_picks.length === 0 && resetPreview.routine_overrides.length === 0 ? (
              <p className="text-submeta text-ink-2" data-testid="reset-overrides-empty">
                {t("settings-modelconfiguration.bulk_reset_none")}
              </p>
            ) : (
              <>
                {resetPreview.conversation_picks.length > 0 && (
                  <div className="rounded-control bg-inset px-3 py-2">
                    <label className="flex cursor-pointer items-center gap-2 font-medium text-ink">
                      <input
                        type="checkbox"
                        data-testid="reset-dialog-picks"
                        checked={resetPicks}
                        onChange={(e) => setResetPicks(e.target.checked)}
                      />
                      <span>
                        {t("settings-modelconfiguration.bulk_section_picks", {
                          count: resetPreview.conversation_picks.length,
                        })}
                      </span>
                    </label>
                    <div className="mt-1.5 divide-y divide-line">
                      {resetPreview.conversation_picks.map((item) => (
                        <div key={item.session_id} className="py-1.5">
                          <div className="text-label text-ink">{item.title}</div>
                          <div className="text-submeta text-ink-3">{fmt(item.current)}</div>
                        </div>
                      ))}
                    </div>
                  </div>
                )}
                {resetPreview.routine_overrides.length > 0 && (
                  <div className="rounded-control bg-inset px-3 py-2">
                    <label className="flex cursor-pointer items-center gap-2 font-medium text-ink">
                      <input
                        type="checkbox"
                        data-testid="reset-dialog-routines"
                        checked={resetRoutines}
                        onChange={(e) => setResetRoutines(e.target.checked)}
                      />
                      <span>
                        {t("settings-modelconfiguration.bulk_section_routines", {
                          count: resetPreview.routine_overrides.length,
                        })}
                      </span>
                    </label>
                    <div className="mt-1.5 divide-y divide-line">
                      {resetPreview.routine_overrides.map((item) => (
                        <div key={item.task_id} className="py-1.5">
                          <div className="text-label text-ink">{item.title}</div>
                          <div className="text-submeta text-ink-3">{fmt(item.current)}</div>
                        </div>
                      ))}
                    </div>
                  </div>
                )}
              </>
            )}
            {resetError && (
              <p role="alert" className="text-submeta text-red">
                {resetError}
              </p>
            )}
          </div>
        )}
      </Dialog>
    </div>
  );
}

/** next keeps each conversation's role and title from prev: a batch report names conversations it carried. */
function mergeConversationReport(
  prev: ModelBulkConversationsReport,
  next: ModelBulkConversationsReport,
): ModelBulkConversationsReport {
  const known = new Map(prev.conversations.map((c) => [conversationKey(c), c]));
  return {
    ...next,
    // A status poll of a restore keeps saying which batch it restores.
    restore_of: next.restore_of || prev.restore_of,
    conversations: next.conversations.map((c) => {
      const was = known.get(conversationKey(c));
      return was ? { ...c, role: c.role || was.role, title: c.title || was.title } : c;
    }),
  };
}

const OUTCOME_KEYS: Record<ModelBulkConversationChange["outcome"], string> = {
  ready: "settings-modelconfiguration.bulk_conv_outcome_ready",
  queued: "settings-modelconfiguration.bulk_conv_outcome_queued",
  switching: "settings-modelconfiguration.bulk_conv_outcome_switching",
  switched: "settings-modelconfiguration.bulk_conv_outcome_switched",
  refused: "settings-modelconfiguration.bulk_conv_outcome_refused",
  unchanged: "settings-modelconfiguration.bulk_conv_outcome_unchanged",
  excluded: "settings-modelconfiguration.bulk_conv_outcome_excluded",
  skipped: "settings-modelconfiguration.bulk_conv_outcome_skipped",
};

function levelHint(item: ModelBulkConversationChange): string {
  if (item.level === "handoff") {
    return item.launcher_change
      ? t("settings-modelconfiguration.bulk_conv_handoff_launcher")
      : t("settings-modelconfiguration.bulk_conv_handoff");
  }
  if (item.level === "resume") return t("settings-modelconfiguration.bulk_conv_resume");
  if (item.level === "live") return t("settings-modelconfiguration.bulk_conv_live");
  return "";
}

/** One main or supervisor conversation: current → target, how it switches, and its outcome or reason. */
function ConversationRow({
  item,
  fmt,
  checked,
  onToggle,
}: {
  item: ModelBulkConversationChange;
  fmt: (b?: ModelBulkConversationChange["before"]) => string;
  checked?: boolean;
  onToggle?: (on: boolean) => void;
}) {
  const warn = item.outcome === "refused" || item.outcome === "skipped";
  const outcome = item.outcome === "excluded" && checked ? "ready" : item.outcome;
  const moving = outcome !== "unchanged" && outcome !== "skipped" && outcome !== "excluded";
  const hint = moving && outcome !== "refused" ? levelHint(item) : "";
  const role =
    item.role === "main"
      ? t("settings-modelconfiguration.bulk_role_main")
      : t("settings-modelconfiguration.bulk_role_supervisor");
  return (
    <div className="py-2" data-testid={`switch-all-conversation-${item.session_id}`}>
      <div className="flex items-center justify-between gap-2">
        <label className="flex min-w-0 cursor-pointer items-center gap-2 font-medium text-ink">
          {checked !== undefined && (
            <input
              type="checkbox"
              aria-label={item.title}
              data-testid={`switch-all-conversation-toggle-${item.session_id}`}
              checked={checked}
              onChange={(e) => onToggle?.(e.target.checked)}
            />
          )}
          <span className="truncate">{item.title}</span>
          <Pill>{role}</Pill>
          {moving && item.launcher_change && <Pill tone="orange">{t("settings-modelconfiguration.bulk_conv_launcher_badge")}</Pill>}
        </label>
        <Pill tone={warn ? "orange" : undefined}>{t(OUTCOME_KEYS[outcome])}</Pill>
      </div>
      <div className="mt-0.5 text-submeta text-ink-3">
        {moving ? (
          <>
            {fmt(item.before)} → <span className="text-ink">{fmt(item.after)}</span>
          </>
        ) : (
          fmt(item.before)
        )}
      </div>
      {hint && <div className="mt-0.5 text-submeta text-ink-3">{hint}</div>}
      {item.reason && <div className={`mt-0.5 text-submeta ${warn ? "text-orange" : "text-ink-3"}`}>{item.reason}</div>}
    </div>
  );
}

import { useEffect, useMemo, useRef, useState } from "react";
import { formatDate, t } from "../../i18n";
import { ApiError, errorText } from "../../lib/api";
import { ago } from "../../lib/format";
import { ALL_EFFORTS, providerModels, type AgentModel } from "../../lib/launcher-models";
import {
  deleteDirectionModelPin,
  fallbackSwitchSources,
  formatBindingSummary,
  modelOverrides,
  modelSwitchBatch,
  modelSwitchSources,
  putDirectionModelPin,
  resetModelOverrides,
  switchAllModels,
  type DirectionModelPinView,
  type ModelConversationPickOverride,
  type ModelConversationRole,
  type ModelOverridesSummary,
  type ModelPickSource,
  type ModelResetOverridesResponse,
  type ModelSwitchAllResponse,
  type ModelSwitchBatchStatus,
  type ModelSwitchHealth,
  type ModelSwitchMode,
  type ModelSwitchRuntimeEntry,
  type ModelSwitchSource,
  type ModelSwitchSourcesResponse,
} from "../../lib/model-bulk";
import type { ModelProvider } from "../../lib/model-config";
import { rollbackModelProfile } from "../../lib/model-profiles";
import { effortTitle } from "../../lib/session-actions";
import { onHubEvent } from "../../lib/store";
import { Button, Dialog, toast } from "../../ui/atoms";
import { Pill, settingsInputClass } from "./SettingsParts";

const CUSTOM_MODEL_SENTINEL = "__custom__";

interface PinEditorState {
  mode: "add" | "edit";
  directionId: string;
  provider: string;
  model: string;
}

export interface ModelSwitchAllCardProps {
  manager?: string;
  providers: ModelProvider[];
  activeProfileName?: string;
  onChanged: () => void;
}

function formatResetClock(iso?: string): string {
  if (!iso) return "";
  return formatDate(iso, { hour: "2-digit", minute: "2-digit" });
}

function healthBadge(health: ModelSwitchHealth): { tone?: "green" | "orange" | "red"; label: string } | null {
  if (!health?.state) return null;
  if (health.state === "ok") {
    return { tone: "green", label: t("settings-modelconfiguration.bulk_health_ok") };
  }
  if (health.state === "not_logged_in" || health.kind === "not_logged_in") {
    return { tone: undefined, label: t("settings-modelconfiguration.bulk_health_not_logged_in") };
  }
  if (health.kind === "usage_limit") {
    const reset = formatResetClock(health.resets_at);
    return {
      tone: "orange",
      label: reset
        ? t("settings-modelconfiguration.bulk_health_usage_limit_reset", { time: reset })
        : t("settings-modelconfiguration.bulk_health_usage_limit"),
    };
  }
  if (health.state === "repairing") {
    return { tone: "orange", label: t("settings-modelconfiguration.bulk_health_repairing") };
  }
  if (health.state === "failing" || health.state === "blocked") {
    return { tone: "red", label: t("settings-modelconfiguration.bulk_health_failing") };
  }
  return null;
}

function roleLabel(role?: ModelConversationRole): string {
  if (role === "main") return t("settings-modelconfiguration.bulk_role_main");
  if (role === "background") return t("settings-modelconfiguration.bulk_role_background");
  if (role === "supervisor") return t("settings-modelconfiguration.bulk_role_supervisor");
  return "";
}

function entryForSource(source: ModelSwitchSource, selectedEntryMap: Record<string, string>): ModelSwitchRuntimeEntry | undefined {
  if (!source.entries || source.entries.length === 0) return undefined;
  const chosen = selectedEntryMap[source.id];
  if (chosen) {
    const found = source.entries.find((e) => e.provider_id === chosen);
    if (found) return found;
  }
  return source.entries.find((e) => e.provider_id === source.provider_id) ?? source.entries[0];
}

function effectiveProviderFor(source: ModelSwitchSource, selectedEntryMap: Record<string, string>): string {
  return entryForSource(source, selectedEntryMap)?.provider_id || source.provider_id;
}

export function ModelSwitchAllCard({ manager, providers, activeProfileName, onChanged }: ModelSwitchAllCardProps) {
  const [supported, setSupported] = useState<boolean | null>(null);
  const [sourcesData, setSourcesData] = useState<ModelSwitchSourcesResponse | null>(null);
  const [overrides, setOverrides] = useState<ModelOverridesSummary>({ conversation_picks: [], routine_overrides: [] });

  const [mode, setMode] = useState<ModelSwitchMode>("smooth");
  const [selectedSourceId, setSelectedSourceId] = useState<string>("");
  const [balancedSourceIds, setBalancedSourceIds] = useState<string[]>([]);
  const [selectedEntryBySource, setSelectedEntryBySource] = useState<Record<string, string>>({});

  const [modelMode, setModelMode] = useState<string>("");
  const [customModel, setCustomModel] = useState("");
  const [effort, setEffort] = useState("");
  const [includeSubPurposes, setIncludeSubPurposes] = useState(true);
  const [includeTiers, setIncludeTiers] = useState(Boolean(activeProfileName));
  const [keepBalanced, setKeepBalanced] = useState(false);
  const [followDefaults, setFollowDefaults] = useState(true);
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

  const [lastUndo, setLastUndo] = useState<{ rollbackId?: string; summary: string } | null>(null);
  const [undoBusy, setUndoBusy] = useState(false);
  const [activeBatch, setActiveBatch] = useState<ModelSwitchBatchStatus | null>(null);

  // Direction lead pinned model editing state
  // One inline editor at a time: "add" picks an unpinned direction, "edit" locks the direction it was opened on.
  const [pinEditor, setPinEditor] = useState<PinEditorState | null>(null);
  const [pinBusyId, setPinBusyId] = useState<string | null>(null);

  const [resetPreview, setResetPreview] = useState<ModelResetOverridesResponse | null>(null);
  const [resetBusy, setResetBusy] = useState(false);
  const [resetPicks, setResetPicks] = useState(true);
  const [resetRoutines, setResetRoutines] = useState(true);
  const [resetError, setResetError] = useState("");

  const activeTouched = useRef(false);
  useEffect(() => {
    if (!activeTouched.current) setIncludeTiers(Boolean(activeProfileName));
  }, [activeProfileName]);

  const fallbackData = useMemo(
    () =>
      fallbackSwitchSources(providers, {
        native: t("settings-modelconfiguration.bulk_group_native"),
        managed: t("settings-modelconfiguration.bulk_group_managed"),
        direct: t("settings-modelconfiguration.bulk_group_direct"),
      }),
    [providers],
  );

  const effectiveSources = sourcesData ?? fallbackData;
  const allSources = useMemo(
    () => effectiveSources.groups.flatMap((g) => g.sources),
    [effectiveSources],
  );
  const selectableSources = useMemo(
    () => allSources.filter((s) => s.selectable),
    [allSources],
  );
  const pinnableOptions = useMemo(() => {
    const out: { provider_id: string; label: string; default_model?: string }[] = [];
    const seen = new Set<string>();
    for (const s of allSources) {
      if (!s.selectable) continue;
      if (s.entries && s.entries.length > 0) {
        for (const e of s.entries) {
          if (!e.selectable || !e.supports_pin || e.capability === "background_only" || seen.has(e.provider_id)) continue;
          seen.add(e.provider_id);
          const label = s.entries.length > 1 ? `${s.label} · ${e.label}` : s.label;
          out.push({ provider_id: e.provider_id, label, default_model: e.default_model });
        }
        continue;
      }
      if (!s.supports_pin || s.capability === "background_only" || seen.has(s.provider_id)) continue;
      seen.add(s.provider_id);
      out.push({ provider_id: s.provider_id, label: s.label, default_model: s.default_model });
    }
    return out;
  }, [allSources]);

  const loadAll = async (signal?: AbortSignal) => {
    try {
      const [ov, src] = await Promise.all([
        modelOverrides(manager, signal),
        modelSwitchSources(manager, signal).catch(() => null),
      ]);
      if (signal?.aborted) return;
      if (ov === null && src === null) {
        setSupported(false);
        return;
      }
      setSupported(true);
      if (ov) {
        setOverrides({
          conversation_picks: Array.isArray(ov.conversation_picks) ? ov.conversation_picks : [],
          routine_overrides: Array.isArray(ov.routine_overrides) ? ov.routine_overrides : [],
        });
      }
      if (src) {
        setSourcesData({
          groups: Array.isArray(src.groups) ? src.groups : [],
          active_profile_id: src.active_profile_id,
          active_profile_name: src.active_profile_name,
          balanced_active: src.balanced_active,
          balanced_sources: Array.isArray(src.balanced_sources) ? src.balanced_sources : [],
          direction_pins: Array.isArray(src.direction_pins) ? src.direction_pins : [],
        });
      }
    } catch (e) {
      if (signal?.aborted) return;
      if (e instanceof ApiError && e.status === 404) {
        setSupported(false);
      }
    }
  };

  useEffect(() => {
    setSupported(null);
    setSourcesData(null);
    const ac = new AbortController();
    void loadAll(ac.signal);
    return () => ac.abort();
  }, [manager]);

  useEffect(() => {
    if (!supported) return;
    return onHubEvent("model_profile", () => {
      void loadAll();
    });
  }, [supported, manager]);

  // Keep single selection valid.
  useEffect(() => {
    if (selectableSources.length === 0) return;
    if (!selectedSourceId || !selectableSources.some((s) => s.id === selectedSourceId)) {
      const preferred = selectableSources.find((s) => s.current_default) ?? selectableSources[0];
      setSelectedSourceId(preferred.id);
      setModelMode("");
      setCustomModel("");
      setEffort("");
    }
  }, [selectableSources, selectedSourceId]);

  // Keep balanced multi-selection valid & pre-seed with active balanced sources or top 2 selectable sources.
  useEffect(() => {
    const validIds = new Set(selectableSources.map((s) => s.id));
    setBalancedSourceIds((prev) => {
      const kept = prev.filter((id) => validIds.has(id));
      if (kept.length > 0) return kept;
      if (effectiveSources.balanced_sources && effectiveSources.balanced_sources.length >= 2) {
        const matched = selectableSources
          .filter((s) => effectiveSources.balanced_sources?.includes(s.provider_id))
          .slice(0, 3)
          .map((s) => s.id);
        if (matched.length >= 2) return matched;
      }
      return selectableSources.slice(0, Math.min(2, selectableSources.length)).map((s) => s.id);
    });
  }, [selectableSources, effectiveSources.balanced_sources]);

  // Poll active immediate batch while running.
  useEffect(() => {
    if (!activeBatch || activeBatch.state !== "running") return;
    const ac = new AbortController();
    const timer = window.setInterval(() => {
      void modelSwitchBatch(activeBatch.batch_id, manager, ac.signal)
        .then((next) => {
          if (!ac.signal.aborted) setActiveBatch(next);
        })
        .catch(() => {
          // Keep last status on transient network hiccup.
        });
    }, 1500);
    return () => {
      ac.abort();
      window.clearInterval(timer);
    };
  }, [activeBatch?.batch_id, activeBatch?.state, manager]);

  const selectedSource = useMemo(
    () => allSources.find((s) => s.id === selectedSourceId),
    [allSources, selectedSourceId],
  );
  const activeProviderId = selectedSource ? effectiveProviderFor(selectedSource, selectedEntryBySource) : "";
  const activeEntry = selectedSource ? entryForSource(selectedSource, selectedEntryBySource) : undefined;
  const activeProviderObj = useMemo(
    () => providers.find((p) => p.id === activeProviderId),
    [providers, activeProviderId],
  );

  // Load provider models for single-source tuning.
  useEffect(() => {
    if (!supported || !activeProviderId || mode === "balanced") return;
    const staticModels = activeEntry?.models ?? selectedSource?.models ?? activeProviderObj?.models;
    if (activeProviderObj?.kind === "api" || (activeEntry?.api && activeEntry.api !== "")) {
      const items = (staticModels ?? []).map((m) => ({
        id: m.id,
        label: m.name && m.name !== m.id ? `${m.name} (${m.id})` : m.id,
      }));
      setListedModels({ provider: activeProviderId, items, loading: false });
      return;
    }
    const ac = new AbortController();
    setListedModels({ provider: activeProviderId, items: [], loading: true });
    void providerModels(activeProviderId, { manager, signal: ac.signal })
      .then((res) => {
        if (ac.signal.aborted) return;
        const items = (res?.models ?? []).map((m: AgentModel) => ({
          id: m.id,
          label: m.name && m.name !== m.id ? `${m.name} (${m.id})` : m.id,
        }));
        setListedModels({ provider: activeProviderId, items, loading: false });
      })
      .catch(() => {
        if (!ac.signal.aborted) setListedModels({ provider: activeProviderId, items: [], loading: false });
      });
    return () => ac.abort();
  }, [supported, activeProviderId, activeProviderObj?.kind, activeEntry?.api, mode, manager]);

  if (!supported || allSources.length === 0) return null;

  const chosenModel = modelMode === CUSTOM_MODEL_SENTINEL ? customModel.trim() : modelMode;
  const effortOptions = activeProviderObj?.kind === "api" ? ["off", ...ALL_EFFORTS] : ALL_EFFORTS;
  const totalOverrides = overrides.conversation_picks.length + overrides.routine_overrides.length;
  const directionPins = effectiveSources.direction_pins ?? [];
  const pinnedDirections = directionPins.filter((d) => d.pinned);
  const pinnedCount = pinnedDirections.length;
  const unpinnedDirections = directionPins.filter((d) => !d.pinned);
  const profileLabel = activeProfileName || effectiveSources.active_profile_name;

  const canPreview =
    mode === "balanced"
      ? balancedSourceIds.length >= 2 && balancedSourceIds.length <= 3
      : Boolean(activeProviderId && selectedSource?.selectable);

  const toggleBalancedSource = (sourceId: string) => {
    setPreview(null);
    setError("");
    setBalancedSourceIds((prev) => {
      if (prev.includes(sourceId)) return prev.filter((id) => id !== sourceId);
      if (prev.length >= 3) return prev;
      return [...prev, sourceId];
    });
  };

  const buildRequest = (dryRun: boolean) => {
    if (mode === "balanced") {
      const targets = balancedSourceIds
        .map((id) => allSources.find((s) => s.id === id))
        .filter((s): s is ModelSwitchSource => Boolean(s))
        .map((s) => ({
          provider: effectiveProviderFor(s, selectedEntryBySource),
          model: entryForSource(s, selectedEntryBySource)?.default_model || s.default_model || undefined,
        }));
      return {
        mode,
        sources: targets,
        include_sub_purposes: includeSubPurposes,
        include_tiers: true,
        clear_conversation_picks: dryRun || followDefaults,
        clear_routine_overrides: clearRoutines,
        dry_run: dryRun,
      };
    }
    return {
      mode,
      provider: activeProviderId,
      model: chosenModel || undefined,
      effort: effort || undefined,
      include_sub_purposes: includeSubPurposes,
      include_tiers: includeTiers,
      clear_conversation_picks: dryRun || followDefaults,
      clear_routine_overrides: clearRoutines,
      dry_run: dryRun,
      ...(includeTiers && keepBalanced ? { tiers_mode: "keep_balanced" as const } : {}),
    };
  };

  const openPreview = async () => {
    if (!canPreview || previewBusy) return;
    setPreviewBusy(true);
    setError("");
    try {
      const res = await switchAllModels(buildRequest(true), manager);
      setFollowDefaults(true);
      setPreview(res);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setPreviewBusy(false);
    }
  };

  const runUndo = async (rollbackId?: string) => {
    if (undoBusy) return;
    setUndoBusy(true);
    try {
      await rollbackModelProfile(manager, undefined, rollbackId);
      setLastUndo(null);
      setActiveBatch(null);
      onChanged();
      void loadAll();
      toast(t("settings-modelconfiguration.bulk_rolled_back"), "ok");
    } catch (e) {
      toast(errorText(e), "error");
    } finally {
      setUndoBusy(false);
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
      void loadAll();
      if (res.batch) {
        setActiveBatch(res.batch);
      } else {
        setActiveBatch(null);
      }
      const changedTotal =
        res.purposes.length +
        res.tiers.length +
        (res.created_profile_id ? 1 : 0) +
        (res.left_saved_balanced_profile ? 1 : 0);
      const clearedTotal = res.conversation_picks.length + res.routine_overrides.length;
      const summaryLabel =
        res.targets && res.targets.length > 1
          ? res.targets.map((x) => x.provider_name || x.provider).join(" + ")
          : fmt(res.target);
      if (res.rollback_available) {
        setLastUndo({ rollbackId: res.rollback_id, summary: summaryLabel });
      }
      const message =
        changedTotal > 0 && clearedTotal > 0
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
                void runUndo(res.rollback_id);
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

  const firstPinnableProvider = (preferred?: string) =>
    preferred && pinnableOptions.some((o) => o.provider_id === preferred)
      ? preferred
      : pinnableOptions[0]?.provider_id ?? "";

  const openAddPin = () => {
    const first = directionPins.find((d) => !d.pinned);
    if (!first) return;
    setPinEditor({ mode: "add", directionId: first.direction_id, provider: firstPinnableProvider(), model: "" });
  };

  const openEditPin = (dir: DirectionModelPinView) => {
    setPinEditor({
      mode: "edit",
      directionId: dir.direction_id,
      provider: firstPinnableProvider(dir.pin?.provider),
      model: dir.pin?.model ?? "",
    });
  };

  const saveDirectionPin = async () => {
    const draft = pinEditor;
    if (!draft || !draft.provider || !draft.directionId || pinBusyId) return;
    const dir = directionPins.find((d) => d.direction_id === draft.directionId);
    if (!dir) return;
    const model = draft.model.trim();
    setPinBusyId(dir.direction_id);
    setError("");
    try {
      const res = await putDirectionModelPin(
        dir.direction_id,
        { provider: draft.provider, model: model || undefined },
        manager,
      );
      setPinEditor(null);
      setPreview(null);
      onChanged();
      void loadAll();
      const targetText = fmt(res.direction.pin);
      toast(
        res.handoff_state === "deferred_busy"
          ? t("settings-modelconfiguration.bulk_direction_pin_saved_busy", { name: dir.name, target: targetText })
          : t("settings-modelconfiguration.bulk_direction_pin_saved", { name: dir.name, target: targetText }),
        "ok",
      );
    } catch (e) {
      toast(errorText(e), "error");
    } finally {
      setPinBusyId(null);
    }
  };

  const clearDirectionPin = async (dir: DirectionModelPinView) => {
    if (pinBusyId) return;
    setPinBusyId(dir.direction_id);
    try {
      await deleteDirectionModelPin(dir.direction_id, manager);
      setPinEditor((cur) => (cur?.directionId === dir.direction_id ? null : cur));
      setPreview(null);
      onChanged();
      void loadAll();
      toast(t("settings-modelconfiguration.bulk_direction_pin_cleared", { name: dir.name }), "ok");
    } catch (e) {
      toast(errorText(e), "error");
    } finally {
      setPinBusyId(null);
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
      void loadAll();
      const count = res.conversation_picks.length + res.routine_overrides.length;
      toast(t("settings-modelconfiguration.bulk_overrides_cleared", { count }), "ok");
    } catch (e) {
      setResetError(errorText(e));
    } finally {
      setResetBusy(false);
    }
  };

  const fmt = (b?: { provider?: string; provider_name?: string; model?: string; effort?: string }) =>
    formatBindingSummary(b, effortTitle, t("settings-modelconfiguration.provider_default"));

  const renderPinEditor = (draft: PinEditorState) => {
    const busy = pinBusyId === draft.directionId;
    const dir = directionPins.find((d) => d.direction_id === draft.directionId);
    const update = (patch: Partial<PinEditorState>) => setPinEditor((cur) => (cur ? { ...cur, ...patch } : cur));
    return (
      <div key={`pin-editor-${draft.mode}`} data-testid="direction-pin-editor" className="flex flex-col gap-1.5 px-3 py-2">
        <div className="grid grid-cols-1 items-center gap-2 sm:grid-cols-[minmax(0,0.9fr)_minmax(0,1.2fr)_minmax(0,1fr)_auto]">
          {draft.mode === "add" ? (
            <select
              aria-label={t("settings-modelconfiguration.bulk_direction_pin_direction")}
              data-testid="direction-pin-direction-select"
              value={draft.directionId}
              disabled={busy}
              onChange={(e) => update({ directionId: e.target.value })}
              className={settingsInputClass}
            >
              {unpinnedDirections.map((d) => (
                <option key={d.direction_id} value={d.direction_id}>
                  {d.name}
                </option>
              ))}
            </select>
          ) : (
            <span className="truncate text-label font-medium text-ink" data-testid="direction-pin-editor-name">
              {dir?.name}
            </span>
          )}
          <select
            aria-label={t("settings-modelconfiguration.model_provider")}
            data-testid="direction-pin-source-select"
            value={draft.provider}
            disabled={busy || pinnableOptions.length === 0}
            onChange={(e) => update({ provider: e.target.value })}
            className={settingsInputClass}
          >
            {pinnableOptions.map((opt) => (
              <option key={opt.provider_id} value={opt.provider_id}>
                {opt.label}
              </option>
            ))}
          </select>
          <input
            type="text"
            aria-label={t("settings-modelconfiguration.specific_model")}
            data-testid="direction-pin-model-input"
            value={draft.model}
            disabled={busy}
            placeholder={t("settings-modelconfiguration.bulk_direction_pin_model_placeholder")}
            onChange={(e) => update({ model: e.target.value })}
            className={settingsInputClass}
          />
          <div className="flex items-center justify-end gap-1">
            <Button
              tone="quiet"
              size="sm"
              testId="direction-pin-cancel"
              disabled={busy}
              onClick={() => setPinEditor(null)}
            >
              {t("common.cancel")}
            </Button>
            <Button
              tone="secondary"
              size="sm"
              testId="direction-pin-save"
              busy={busy}
              disabled={!draft.provider || !draft.directionId || Boolean(pinBusyId)}
              onClick={() => void saveDirectionPin()}
            >
              {t("common.save")}
            </Button>
          </div>
        </div>
        <p className="text-submeta text-ink-3">{t("settings-modelconfiguration.bulk_direction_pin_bg_note")}</p>
      </div>
    );
  };

  const previewPicks = preview?.conversation_picks ?? [];
  const previewAutoHandoffs = preview?.auto_handoffs ?? [];
  const previewPinnedSkipped = preview?.pinned_directions_skipped ?? [];
  const followCount = followDefaults ? previewPicks.length : 0;
  const previewChangeCount = preview
    ? preview.purposes.length +
      preview.tiers.length +
      (preview.will_create_profile ? 1 : 0) +
      (preview.left_saved_balanced_profile ? 1 : 0) +
      followCount +
      preview.routine_overrides.length +
      (preview.mode === "immediate" ? previewAutoHandoffs.length : 0)
    : 0;
  const resetSelectedCount =
    (resetPicks ? resetPreview?.conversation_picks.length ?? 0 : 0) +
    (resetRoutines ? resetPreview?.routine_overrides.length ?? 0 : 0);

  const stickySummaryText =
    mode === "balanced"
      ? balancedSourceIds
          .map((id) => allSources.find((s) => s.id === id)?.label)
          .filter(Boolean)
          .join(" + ") || t("settings-modelconfiguration.bulk_balanced_min_hint")
      : selectedSource
        ? activeEntry && (selectedSource.entries?.length ?? 0) > 1
          ? `${selectedSource.label} · ${activeEntry.label}`
          : selectedSource.label
        : t("settings-modelconfiguration.bulk_sticky_ready");

  const modes: { id: ModelSwitchMode; title: string; desc: string }[] = [
    {
      id: "smooth",
      title: t("settings-modelconfiguration.bulk_mode_smooth"),
      desc: t("settings-modelconfiguration.bulk_mode_smooth_desc"),
    },
    {
      id: "immediate",
      title: t("settings-modelconfiguration.bulk_mode_immediate"),
      desc: t("settings-modelconfiguration.bulk_mode_immediate_desc"),
    },
    {
      id: "balanced",
      title: t("settings-modelconfiguration.bulk_mode_balanced"),
      desc: t("settings-modelconfiguration.bulk_mode_balanced_desc"),
    },
  ];

  return (
    <div data-testid="model-switch-all-card" className="mb-4 rounded-card bg-surface shadow-card">
      <div className="px-3.5 pt-3.5 pb-3">
        {/* Header */}
        <div className="mb-3 flex flex-wrap items-start justify-between gap-2">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <h3 className="text-label font-semibold text-ink">{t("settings-modelconfiguration.bulk_title")}</h3>
              {effectiveSources.balanced_active && (
                <Pill tone="accent">{t("settings-modelconfiguration.bulk_balanced_active_badge")}</Pill>
              )}
            </div>
            <p className="mt-0.5 text-submeta leading-relaxed text-ink-3">
              {t("settings-modelconfiguration.bulk_hint")}
            </p>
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

        {/* One-click undo banner */}
        {lastUndo && (
          <div
            data-testid="switch-all-undo-banner"
            className="mb-3 flex flex-wrap items-center justify-between gap-2 rounded-control border border-line bg-inset px-3 py-2"
          >
            <span className="text-submeta text-ink">
              {t("settings-modelconfiguration.bulk_undo_banner", { summary: lastUndo.summary })}
            </span>
            <Button
              tone="quiet"
              size="sm"
              testId="switch-all-undo-btn"
              busy={undoBusy}
              onClick={() => void runUndo(lastUndo.rollbackId)}
            >
              {t("settings-modelconfiguration.bulk_undo_action")}
            </Button>
          </div>
        )}

        {/* Live immediate handoff batch progress */}
        {activeBatch && (
          <div
            data-testid="switch-all-batch-status"
            className="mb-3 rounded-control border border-line bg-inset px-3 py-2.5"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-submeta font-semibold text-ink">
                {t("settings-modelconfiguration.bulk_batch_title")}
              </span>
              <Pill
                tone={
                  activeBatch.state === "completed"
                    ? "green"
                    : activeBatch.state === "failed"
                      ? "red"
                      : "orange"
                }
              >
                {activeBatch.state === "running"
                  ? t("settings-modelconfiguration.bulk_batch_running", {
                      done: activeBatch.done,
                      total: activeBatch.total,
                    })
                  : activeBatch.state === "completed"
                    ? t("settings-modelconfiguration.bulk_batch_completed", {
                        done: activeBatch.done,
                        total: activeBatch.total,
                      })
                    : activeBatch.state === "failed"
                      ? t("settings-modelconfiguration.bulk_batch_failed", { failed: activeBatch.failed })
                      : t("settings-modelconfiguration.bulk_batch_partial", {
                          done: activeBatch.done,
                          deferred: activeBatch.deferred_busy,
                          failed: activeBatch.failed,
                        })}
              </Pill>
            </div>
            <div className="mt-1.5 divide-y divide-line">
              {activeBatch.items.map((item) => (
                <div key={item.session_id} className="flex items-center justify-between gap-2 py-1 text-submeta">
                  <div className="flex min-w-0 items-center gap-1.5">
                    <span className="truncate font-medium text-ink">{item.title}</span>
                    {item.role && <Pill size="sm">{roleLabel(item.role)}</Pill>}
                  </div>
                  <Pill
                    size="sm"
                    tone={
                      item.state === "handed_off"
                        ? "green"
                        : item.state === "deferred_busy"
                          ? "orange"
                          : item.state === "failed"
                            ? "red"
                            : undefined
                    }
                  >
                    {t(BATCH_ITEM_STATE_KEYS[item.state] ?? "settings-modelconfiguration.bulk_batch_item_pending")}
                  </Pill>
                </div>
              ))}
            </div>
          </div>
        )}

        {/* Step 1: Switch mode selector */}
        <div className="mb-3">
          <div className="mb-1.5 text-submeta font-semibold text-ink-2">
            {t("settings-modelconfiguration.bulk_step_mode")}
          </div>
          <div role="radiogroup" aria-label={t("settings-modelconfiguration.bulk_step_mode")} className="grid grid-cols-1 gap-2 sm:grid-cols-3">
            {modes.map((m) => {
              const active = mode === m.id;
              return (
                <button
                  key={m.id}
                  type="button"
                  role="radio"
                  aria-checked={active}
                  data-testid={`switch-mode-${m.id}`}
                  onClick={() => {
                    setMode(m.id);
                    setPreview(null);
                    setError("");
                  }}
                  className={`flex flex-col rounded-control border px-3 py-2 text-left transition-colors ${
                    active
                      ? "border-accent bg-accent-tint/40 text-ink"
                      : "border-line bg-inset text-ink-2 hover:bg-hover"
                  }`}
                >
                  <span className="text-label font-semibold text-ink">{m.title}</span>
                  <span className="mt-0.5 text-submeta leading-snug text-ink-3">{m.desc}</span>
                </button>
              );
            })}
          </div>
        </div>

        {/* Step 2: Three grouped model sources */}
        <div className="mb-3">
          <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
            <span className="text-submeta font-semibold text-ink-2">
              {mode === "balanced"
                ? t("settings-modelconfiguration.bulk_step_sources_balanced", { count: balancedSourceIds.length })
                : t("settings-modelconfiguration.bulk_step_sources")}
            </span>
            {mode === "balanced" && balancedSourceIds.length < 2 && (
              <span className="text-submeta text-orange">
                {t("settings-modelconfiguration.bulk_balanced_min_hint")}
              </span>
            )}
          </div>

          <div className="flex flex-col gap-2.5">
            {effectiveSources.groups
              .filter((g) => g.sources.length > 0)
              .map((group) => (
                <div key={group.kind} data-testid={`switch-group-${group.kind}`} className="rounded-control border border-line bg-inset p-2.5">
                  <div className="mb-1.5 flex flex-wrap items-baseline justify-between gap-1">
                    <span className="text-submeta font-semibold text-ink">{group.label}</span>
                    {group.hint && <span className="text-submeta text-ink-3">{group.hint}</span>}
                  </div>
                  <div className="flex flex-col gap-1.5">
                    {group.sources.map((src) => {
                      const isBalanced = mode === "balanced";
                      const isSelected = isBalanced
                        ? balancedSourceIds.includes(src.id)
                        : selectedSourceId === src.id;
                      const maxReached = isBalanced && !isSelected && balancedSourceIds.length >= 3;
                      const disabled = !src.selectable || maxReached;
                      const hBadge = healthBadge(src.health);
                      const chosenEntry = entryForSource(src, selectedEntryBySource);

                      return (
                        <div
                          key={src.id}
                          data-testid={`switch-source-${src.id}`}
                          aria-disabled={!src.selectable}
                          className={`rounded-control border px-2.5 py-2 transition-colors ${
                            !src.selectable
                              ? "border-line bg-surface/60 opacity-65"
                              : isSelected
                                ? "border-accent bg-surface"
                                : "border-line bg-surface hover:bg-hover"
                          }`}
                        >
                          <div className="flex items-start gap-2">
                            <input
                              type={isBalanced ? "checkbox" : "radio"}
                              name={isBalanced ? undefined : "model-switch-source"}
                              data-testid={`switch-source-input-${src.id}`}
                              checked={isSelected}
                              disabled={disabled}
                              onChange={() => {
                                if (!src.selectable) return;
                                if (isBalanced) {
                                  toggleBalancedSource(src.id);
                                } else {
                                  setSelectedSourceId(src.id);
                                  setModelMode("");
                                  setCustomModel("");
                                  setEffort("");
                                  setPreview(null);
                                  setError("");
                                }
                              }}
                              className="mt-1 shrink-0"
                            />
                            <div className="min-w-0 flex-1">
                              <div className="flex flex-wrap items-center gap-1.5">
                                <span className="text-label font-medium text-ink">{src.label}</span>
                                {src.current_default && (
                                  <Pill size="sm" tone="accent">
                                    {t("settings-modelconfiguration.bulk_current_default_badge")}
                                  </Pill>
                                )}
                                <Pill
                                  size="sm"
                                  tone={src.capability === "background_only" ? "orange" : undefined}
                                >
                                  {src.capability === "background_only"
                                    ? t("settings-modelconfiguration.bulk_cap_background_only")
                                    : src.capability === "conversation"
                                      ? t("settings-modelconfiguration.bulk_cap_conversation")
                                      : t("settings-modelconfiguration.bulk_cap_all_purposes")}
                                </Pill>
                                {hBadge && <Pill size="sm" tone={hBadge.tone}>{hBadge.label}</Pill>}
                                {src.extension_sync && (
                                  <Pill
                                    size="sm"
                                    tone={
                                      src.extension_sync.health_state === "cached_degraded"
                                        ? "orange"
                                        : src.extension_sync.mode === "detached"
                                          ? undefined
                                          : "green"
                                    }
                                  >
                                    {src.extension_sync.health_state === "cached_degraded"
                                      ? t("settings-modelconfiguration.bulk_ext_degraded")
                                      : src.extension_sync.mode === "detached"
                                        ? t("settings-modelconfiguration.bulk_ext_detached")
                                        : t("settings-modelconfiguration.bulk_ext_live")}
                                  </Pill>
                                )}
                                {isBalanced && !src.has_window_quota && src.selectable && (
                                  <Pill size="sm">{t("settings-modelconfiguration.bulk_quota_payg_badge")}</Pill>
                                )}
                              </div>

                              {/* Machines & 5h/7d quota windows */}
                              <div className="mt-1 flex flex-wrap items-center gap-1.5 text-submeta text-ink-3">
                                {src.machines && src.machines.length > 0 && (
                                  <span>{src.machines.map((m) => m.machine_name).join(" · ")}</span>
                                )}
                                {src.quota_windows && src.quota_windows.length > 0 && (
                                  <span className="flex flex-wrap items-center gap-1">
                                    {src.quota_windows.map((w, idx) => {
                                      const resetClock = formatResetClock(w.resets_at);
                                      return (
                                        <span
                                          key={`${w.label}-${idx}`}
                                          title={
                                            resetClock
                                              ? t("settings-modelconfiguration.bulk_quota_reset_hint", { time: resetClock })
                                              : undefined
                                          }
                                          className="rounded-control bg-inset px-1.5 py-0.5 text-ink-2"
                                        >
                                          {t("settings-modelconfiguration.bulk_quota_left", {
                                            label: w.label,
                                            percent: Math.round(w.remaining_percent),
                                          })}
                                          {resetClock ? ` (${resetClock})` : ""}
                                        </span>
                                      );
                                    })}
                                  </span>
                                )}
                                {!src.selectable && src.disabled_reason && (
                                  <span className="text-ink-3">{src.disabled_reason}</span>
                                )}
                                {src.subtitle && (!src.entries || src.entries.length <= 1) && (
                                  <span>{src.subtitle}</span>
                                )}
                              </div>

                              {/* Managed channel -> grouped runtime entry chips */}
                              {src.entries && src.entries.length > 1 && (
                                <div className="mt-1.5 flex flex-wrap items-center gap-1">
                                  <span className="text-submeta text-ink-3">
                                    {t("settings-modelconfiguration.bulk_entry_picker_label")}
                                  </span>
                                  {src.entries.map((entry) => {
                                    const activeEnt = chosenEntry?.provider_id === entry.provider_id;
                                    return (
                                      <button
                                        key={entry.provider_id}
                                        type="button"
                                        disabled={!entry.selectable}
                                        data-testid={`switch-entry-${entry.provider_id}`}
                                        onClick={() => {
                                          setSelectedEntryBySource((prev) => ({
                                            ...prev,
                                            [src.id]: entry.provider_id,
                                          }));
                                          if (!isBalanced && src.selectable) {
                                            setSelectedSourceId(src.id);
                                          }
                                          setPreview(null);
                                        }}
                                        className={`rounded-control border px-2 py-0.5 text-submeta transition-colors ${
                                          activeEnt
                                            ? "border-accent bg-accent-tint/50 font-medium text-ink"
                                            : "border-line bg-inset text-ink-2 hover:bg-hover"
                                        } disabled:opacity-50`}
                                      >
                                        {entry.label}
                                      </button>
                                    );
                                  })}
                                </div>
                              )}
                            </div>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                </div>
              ))}
          </div>
        </div>

        {/* Optional model & effort tuning (single-source modes) */}
        {mode !== "balanced" && selectedSource && selectedSource.selectable && (
          <div className="mb-3 rounded-control border border-line bg-inset p-2.5">
            <div className="mb-1.5 text-submeta font-medium text-ink-2">
              {t("settings-modelconfiguration.bulk_model_tuning")}
            </div>
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <label className="flex flex-col gap-1">
                <span className="text-submeta text-ink-3">{t("settings-modelconfiguration.specific_model")}</span>
                <select
                  aria-label={t("settings-modelconfiguration.specific_model")}
                  data-testid="switch-all-model"
                  value={modelMode}
                  onChange={(e) => {
                    setModelMode(e.target.value);
                    setPreview(null);
                  }}
                  className={settingsInputClass}
                >
                  <option value="">
                    {(activeEntry?.default_model || selectedSource.default_model)
                      ? t("settings-modelconfiguration.bulk_provider_default_named", {
                          model: activeEntry?.default_model || selectedSource.default_model || "",
                        })
                      : t("settings-modelconfiguration.provider_default")}
                  </option>
                  {listedModels.provider === activeProviderId &&
                    listedModels.items.map((m) => (
                      <option key={m.id} value={m.id}>
                        {m.label}
                      </option>
                    ))}
                  <option value={CUSTOM_MODEL_SENTINEL}>{t("settings-modelconfiguration.api_model_other")}</option>
                </select>
              </label>

              <label className="flex flex-col gap-1">
                <span className="text-submeta text-ink-3">{t("settings-modelconfiguration.effort")}</span>
                <select
                  aria-label={t("settings-modelconfiguration.effort")}
                  data-testid="switch-all-effort"
                  value={effort}
                  onChange={(e) => {
                    setEffort(e.target.value);
                    setPreview(null);
                  }}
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
                  onChange={(e) => {
                    setCustomModel(e.target.value);
                    setPreview(null);
                  }}
                  placeholder={t("settings-modelconfiguration.api_model_id")}
                  aria-label={t("settings-modelconfiguration.api_model_id")}
                  data-testid="switch-all-custom-model"
                  className={settingsInputClass}
                />
              </div>
            )}
          </div>
        )}

        {/* Scope checkboxes */}
        <div className="mb-3 flex flex-col gap-1.5 text-submeta text-ink-2">
          <label className="flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              data-testid="switch-all-opt-sub"
              checked={includeSubPurposes}
              onChange={(e) => {
                setIncludeSubPurposes(e.target.checked);
                setPreview(null);
              }}
            />
            <span>{t("settings-modelconfiguration.bulk_opt_sub_purposes")}</span>
          </label>
          {mode !== "balanced" && (
            <label className="flex cursor-pointer items-center gap-2">
              <input
                type="checkbox"
                data-testid="switch-all-opt-tiers"
                checked={includeTiers}
                onChange={(e) => {
                  activeTouched.current = true;
                  setIncludeTiers(e.target.checked);
                  setPreview(null);
                }}
              />
              <span>
                {profileLabel
                  ? t("settings-modelconfiguration.bulk_opt_tiers_named", { profile: profileLabel })
                  : t("settings-modelconfiguration.bulk_opt_tiers")}
              </span>
            </label>
          )}
          {mode !== "balanced" && includeTiers && (
            <label className="ml-6 flex cursor-pointer items-center gap-2">
              <input
                type="checkbox"
                data-testid="switch-all-opt-keep-balanced"
                checked={keepBalanced}
                onChange={(e) => {
                  setKeepBalanced(e.target.checked);
                  setPreview(null);
                }}
              />
              <span>{t("settings-modelconfiguration.bulk_opt_keep_balanced")}</span>
            </label>
          )}
          <label className="flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              data-testid="switch-all-opt-routines"
              checked={clearRoutines}
              onChange={(e) => {
                setClearRoutines(e.target.checked);
                setPreview(null);
              }}
            />
            <span>
              {t("settings-modelconfiguration.bulk_opt_clear_routines", {
                count: overrides.routine_overrides.length,
              })}
            </span>
          </label>
        </div>

        {/* Direction lead pinned models: a header line, then only the pinned directions, one line each.
            Unpinned directions are never listed; "Add pin" opens one inline editor on demand. */}
        <div
          data-testid="direction-pins-section"
          className="mb-3 rounded-control border border-line bg-inset px-3 py-2"
        >
          <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
            <div className="flex min-w-0 flex-wrap items-center gap-1.5">
              <h4 className="text-label font-semibold text-ink">
                {t("settings-modelconfiguration.bulk_direction_pins_title")}
              </h4>
              {directionPins.length > 0 && (
                <span data-testid="direction-pins-status">
                  {pinnedCount > 0 ? (
                    <Pill tone="accent">
                      {t("settings-modelconfiguration.bulk_direction_pinned_count", { count: pinnedCount })}
                    </Pill>
                  ) : (
                    <Pill>{t("settings-modelconfiguration.bulk_direction_all_follow_global")}</Pill>
                  )}
                </span>
              )}
            </div>
            {unpinnedDirections.length > 0 && (
              <Button
                tone="quiet"
                size="sm"
                icon="plus"
                testId="direction-pins-add"
                disabled={Boolean(pinBusyId) || pinEditor !== null || pinnableOptions.length === 0}
                onClick={openAddPin}
              >
                {t("settings-modelconfiguration.bulk_direction_add_pin")}
              </Button>
            )}
          </div>
          <p className="mt-0.5 text-submeta leading-snug text-ink-3" data-testid={directionPins.length === 0 ? "direction-pins-empty" : undefined}>
            {directionPins.length === 0
              ? t("settings-modelconfiguration.bulk_direction_pins_empty")
              : t("settings-modelconfiguration.bulk_direction_pins_desc")}
          </p>

          {(pinnedCount > 0 || pinEditor) && (
            <div className="mt-2 divide-y divide-line rounded-control border border-line bg-surface">
              {pinnedDirections.map((dir) =>
                pinEditor?.mode === "edit" && pinEditor.directionId === dir.direction_id ? (
                  renderPinEditor(pinEditor)
                ) : (
                  <div
                    key={dir.direction_id}
                    data-testid={`direction-pin-row-${dir.direction_id}`}
                    className="flex min-h-9 flex-wrap items-center justify-between gap-x-2 gap-y-1 px-3 py-1"
                  >
                    <div className="flex min-w-0 items-center gap-1.5">
                      <span className="truncate text-label font-medium text-ink" title={dir.project || undefined}>
                        {dir.name}
                      </span>
                      <Pill size="sm" tone="accent">{fmt(dir.pin)}</Pill>
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      <Button
                        tone="quiet"
                        size="sm"
                        testId={`direction-pin-edit-${dir.direction_id}`}
                        disabled={Boolean(pinBusyId) || pinEditor !== null}
                        onClick={() => openEditPin(dir)}
                      >
                        {t("settings-modelconfiguration.bulk_direction_edit_pin")}
                      </Button>
                      <Button
                        tone="quiet"
                        size="sm"
                        testId={`direction-unpin-${dir.direction_id}`}
                        busy={pinBusyId === dir.direction_id}
                        disabled={Boolean(pinBusyId)}
                        onClick={() => void clearDirectionPin(dir)}
                      >
                        {t("settings-modelconfiguration.bulk_direction_unpin_action")}
                      </Button>
                    </div>
                  </div>
                ),
              )}
              {pinEditor?.mode === "add" && renderPinEditor(pinEditor)}
            </div>
          )}
        </div>

        {error && (
          <p role="alert" className="mb-2 text-submeta text-red">
            {error}
          </p>
        )}

        {/* Inline Preview Panel (Step 3 details) */}
        {preview && (
          <div
            data-testid="switch-all-preview-panel"
            className="mb-3 flex flex-col gap-3 rounded-control border border-accent/50 bg-inset p-3 text-label"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <div className="text-submeta text-ink-3">{t("settings-modelconfiguration.bulk_target_label")}</div>
                <div className="font-semibold text-ink" data-testid="switch-all-preview-target">
                  {preview.targets && preview.targets.length > 1
                    ? preview.targets.map((x) => fmt(x)).join(" + ")
                    : fmt(preview.target)}
                </div>
              </div>
              {preview.mode && (
                <Pill tone="accent">
                  {preview.mode === "immediate"
                    ? t("settings-modelconfiguration.bulk_mode_immediate")
                    : preview.mode === "balanced"
                      ? t("settings-modelconfiguration.bulk_mode_balanced")
                      : t("settings-modelconfiguration.bulk_mode_smooth")}
                </Pill>
              )}
            </div>

            {preview.will_create_profile && (
              <div
                data-testid="switch-all-preview-autocreate"
                className="rounded-control border border-line bg-surface px-3 py-2 text-submeta text-ink"
              >
                {t("settings-modelconfiguration.bulk_balanced_will_create", {
                  profile: preview.active_profile_name || "",
                })}
              </div>
            )}

            {preview.saved_balanced_profile_id && (
              <div
                data-testid="switch-all-preview-saved-balanced"
                className="rounded-control border border-line bg-surface px-3 py-2 text-submeta text-ink"
              >
                {preview.saved_balanced_profile_new
                  ? t("settings-modelconfiguration.bulk_saved_balanced_new", {
                      profile: preview.saved_balanced_profile_name || preview.saved_balanced_profile_id,
                    })
                  : t("settings-modelconfiguration.bulk_saved_balanced_update", {
                      profile: preview.saved_balanced_profile_name || preview.saved_balanced_profile_id,
                    })}
              </div>
            )}

            {preview.left_saved_balanced_profile && (
              <div
                data-testid="switch-all-preview-left-saved-balanced"
                className="rounded-control border border-line bg-surface px-3 py-2 text-submeta text-ink"
              >
                {t("settings-modelconfiguration.bulk_left_saved_balanced", {
                  profile: preview.active_profile_name || preview.active_profile_id || "",
                })}
              </div>
            )}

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
                <div className="divide-y divide-line rounded-control bg-surface px-3">
                  {preview.purposes.map((item) => (
                    <div key={item.purpose_id} className="py-2">
                      <div className="flex items-center gap-1.5 font-medium text-ink">
                        <span>{item.name}</span>
                        {item.sub_purpose && <Pill size="sm">{t("settings-modelconfiguration.bulk_sub_badge")}</Pill>}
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
                <div className="divide-y divide-line rounded-control bg-surface px-3">
                  {preview.tiers.map((item) => (
                    <div key={item.tier} className="py-2">
                      <div className="flex flex-wrap items-center gap-1.5 font-medium text-ink">
                        <span>{item.tier}</span>
                        {item.balanced && (
                          <Pill size="sm" tone="accent">
                            {t("settings-modelconfiguration.bulk_balanced_pool_label")}
                          </Pill>
                        )}
                      </div>
                      <div className="mt-0.5 text-submeta text-ink-3">
                        {fmt(item.before)} →{" "}
                        <span className="text-ink">
                          {item.after_candidates && item.after_candidates.length > 1
                            ? item.after_candidates.map((c) => fmt(c)).join(" / ")
                            : fmt(item.after)}
                        </span>
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {/* Resident conversations that will cross-engine auto-handoff (including originally unlocked!) */}
            {previewAutoHandoffs.length > 0 && (
              <div data-testid="switch-all-preview-handoffs">
                <div className="mb-1 text-submeta font-semibold text-ink-2">
                  {t("settings-modelconfiguration.bulk_section_auto_handoffs", {
                    count: previewAutoHandoffs.length,
                  })}
                </div>
                <div className="divide-y divide-line rounded-control bg-surface px-3">
                  {previewAutoHandoffs.map((item) => (
                    <div
                      key={item.session_id}
                      data-testid={`switch-all-handoff-${item.session_id}`}
                      className="py-2"
                    >
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="font-medium text-ink">{item.title}</span>
                        {item.role && <Pill size="sm">{roleLabel(item.role)}</Pill>}
                        {item.immediate ? (
                          <Pill size="sm" tone={item.busy ? "orange" : "accent"}>
                            {item.busy
                              ? t("settings-modelconfiguration.bulk_auto_handoff_busy_badge")
                              : t("settings-modelconfiguration.bulk_auto_handoff_now_badge")}
                          </Pill>
                        ) : (
                          <Pill size="sm" tone="orange">
                            {!item.had_lock
                              ? t("settings-modelconfiguration.bulk_auto_handoff_unlocked_badge")
                              : t("settings-modelconfiguration.bulk_follow_engine_badge")}
                          </Pill>
                        )}
                      </div>
                      <div className="mt-0.5 text-submeta text-ink-3">
                        {fmt(item.current)} → <span className="text-ink">{fmt(item.target)}</span>
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {/* Pinned direction leads automatically skipped */}
            {previewPinnedSkipped.length > 0 && (
              <div data-testid="switch-all-preview-pinned-skipped">
                <div className="mb-1 text-submeta font-semibold text-ink-2">
                  {t("settings-modelconfiguration.bulk_section_pinned_skipped", {
                    count: previewPinnedSkipped.length,
                  })}
                </div>
                <div className="divide-y divide-line rounded-control bg-surface px-3">
                  {previewPinnedSkipped.map((item) => (
                    <div
                      key={item.direction_id}
                      data-testid={`switch-all-pinned-skip-${item.direction_id}`}
                      className="flex flex-wrap items-center justify-between gap-2 py-2"
                    >
                      <span className="font-medium text-ink">{item.name}</span>
                      <Pill size="sm" tone="accent">
                        {t("settings-modelconfiguration.bulk_direction_pinned_badge")} · {fmt(item.pin)}
                      </Pill>
                    </div>
                  ))}
                </div>
                <p className="mt-1 text-submeta text-ink-3">
                  {t("settings-modelconfiguration.bulk_pinned_skipped_hint")}
                </p>
              </div>
            )}

            {/* Ordinary single-conversation picks */}
            <div data-testid="switch-all-preview-picks">
              <div className="mb-1 text-submeta font-semibold text-ink-2">
                {t("settings-modelconfiguration.bulk_section_picks", { count: previewPicks.length })}
              </div>
              {previewPicks.length === 0 ? (
                <p className="text-submeta text-ink-3" data-testid="switch-all-follow-none">
                  {t("settings-modelconfiguration.bulk_follow_none")}
                </p>
              ) : (
                <>
                  <label
                    data-testid="switch-all-follow-toggle"
                    className="mb-1.5 flex cursor-pointer items-start gap-2 rounded-control border border-line bg-surface px-3 py-2"
                  >
                    <input
                      type="checkbox"
                      className="mt-0.5"
                      data-testid="switch-all-follow-toggle-input"
                      checked={followDefaults}
                      disabled={applyBusy}
                      onChange={(e) => setFollowDefaults(e.target.checked)}
                    />
                    <span className="min-w-0">
                      <span className="block text-label font-medium text-ink">
                        {t("settings-modelconfiguration.bulk_follow_toggle")}
                      </span>
                      <span className="block text-submeta text-ink-3" data-testid="switch-all-follow-toggle-hint">
                        {followDefaults
                          ? t("settings-modelconfiguration.bulk_follow_toggle_on", { count: previewPicks.length })
                          : t("settings-modelconfiguration.bulk_follow_toggle_off")}
                      </span>
                    </span>
                  </label>
                  {followDefaults ? (
                    <>
                      <PickList picks={previewPicks} fmt={fmt} />
                      <PickNotes picks={previewPicks} />
                    </>
                  ) : (
                    <p className="text-submeta text-ink-2" data-testid="switch-all-follow-off">
                      {t("settings-modelconfiguration.bulk_follow_off_note", { count: previewPicks.length })}
                    </p>
                  )}
                </>
              )}
            </div>

            {preview.routine_overrides.length > 0 && (
              <div data-testid="switch-all-preview-routines">
                <div className="mb-1 text-submeta font-semibold text-ink-2">
                  {t("settings-modelconfiguration.bulk_section_routines", {
                    count: preview.routine_overrides.length,
                  })}
                </div>
                <div className="divide-y divide-line rounded-control bg-surface px-3">
                  {preview.routine_overrides.map((item) => (
                    <div key={item.task_id} className="py-2">
                      <div className="font-medium text-ink">{item.title}</div>
                      <div className="text-submeta text-ink-3">{fmt(item.current)}</div>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {preview.skipped.length > 0 && (
              <div data-testid="switch-all-preview-skipped">
                <div className="mb-1 text-submeta font-semibold text-ink-2">
                  {t("settings-modelconfiguration.bulk_section_skipped", { count: preview.skipped.length })}
                </div>
                <div className="divide-y divide-line rounded-control bg-surface px-3">
                  {preview.skipped.map((item, idx) => {
                    const warn = item.code !== "already_matches";
                    return (
                      <div key={`${item.purpose_id || item.tier || item.name}-${idx}`} className="py-2">
                        <div className="flex items-center justify-between gap-2">
                          <span className="font-medium text-ink">{item.name}</span>
                          <Pill size="sm" tone={warn ? "orange" : undefined}>
                            {warn
                              ? t("settings-modelconfiguration.bulk_skip_badge")
                              : t("settings-modelconfiguration.bulk_same_badge")}
                          </Pill>
                        </div>
                        <div className={`mt-0.5 text-submeta ${warn ? "text-orange" : "text-ink-3"}`}>
                          {item.reason}
                        </div>
                      </div>
                    );
                  })}
                </div>
              </div>
            )}

            {preview.rollback_available && (
              <p className="text-submeta text-ink-3">{t("settings-modelconfiguration.bulk_rollback_hint")}</p>
            )}
          </div>
        )}
      </div>

      {/* Step 3: Sticky bottom preview & confirm bar */}
      <div
        data-testid="switch-all-sticky-bar"
        className="sticky bottom-0 z-10 flex flex-wrap items-center justify-between gap-2 rounded-b-card border-t border-line bg-surface/95 px-3.5 py-2.5 backdrop-blur"
      >
        <div className="min-w-0 flex-1">
          <div className="truncate text-label font-medium text-ink">{stickySummaryText}</div>
          <div className="flex flex-wrap items-center gap-2 text-submeta text-ink-3">
            <span>{t("settings-modelconfiguration.bulk_next_turn_note")}</span>
            {pinnedCount > 0 && (
              <span className="text-accent-ink">
                {t("settings-modelconfiguration.bulk_sticky_pinned_note", { count: pinnedCount })}
              </span>
            )}
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {preview ? (
            <>
              <Button tone="quiet" size="sm" disabled={applyBusy} onClick={() => setPreview(null)}>
                {t("settings-modelconfiguration.bulk_cancel")}
              </Button>
              <Button
                tone="primary"
                size="sm"
                testId="switch-all-confirm-btn"
                busy={applyBusy}
                disabled={applyBusy || previewChangeCount === 0}
                onClick={() => void confirmSwitch()}
              >
                {t("settings-modelconfiguration.bulk_confirm_action")}
              </Button>
            </>
          ) : (
            <Button
              tone="primary"
              size="sm"
              testId="switch-all-preview-btn"
              busy={previewBusy}
              disabled={!canPreview || previewBusy}
              onClick={() => void openPreview()}
            >
              {t("settings-modelconfiguration.bulk_preview_action")}
            </Button>
          )}
        </div>
      </div>

      {/* Reset Overrides Dialog */}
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
                    <div className="mt-1.5">
                      <PickList picks={resetPreview.conversation_picks} fmt={fmt} plain />
                      <PickNotes picks={resetPreview.conversation_picks} />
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

const BATCH_ITEM_STATE_KEYS: Record<string, string> = {
  pending: "settings-modelconfiguration.bulk_batch_item_pending",
  switching: "settings-modelconfiguration.bulk_batch_item_switching",
  handed_off: "settings-modelconfiguration.bulk_batch_item_handed_off",
  deferred_busy: "settings-modelconfiguration.bulk_batch_item_deferred_busy",
  skipped_pinned: "settings-modelconfiguration.bulk_batch_item_skipped_pinned",
  failed: "settings-modelconfiguration.bulk_batch_item_failed",
};

const PICK_SOURCES: Record<ModelPickSource, string> = {
  app: "settings-modelconfiguration.bulk_pick_source_app",
  start: "settings-modelconfiguration.bulk_pick_source_start",
  tier: "settings-modelconfiguration.bulk_pick_source_tier",
  switch: "settings-modelconfiguration.bulk_pick_source_switch",
  chat: "settings-modelconfiguration.bulk_pick_source_chat",
  last_good: "settings-modelconfiguration.bulk_pick_source_last_good",
};

function pickMeta(p: ModelConversationPickOverride): string {
  const source = p.source && PICK_SOURCES[p.source] ? t(PICK_SOURCES[p.source]) : "";
  const time = p.picked_at ? ago(p.picked_at) : "";
  if (source && time) return t("settings-modelconfiguration.bulk_pick_meta", { source, time });
  return source || time;
}

function PickList({
  picks,
  fmt,
  plain,
}: {
  picks: ModelConversationPickOverride[];
  fmt: (b?: ModelConversationPickOverride["current"]) => string;
  plain?: boolean;
}) {
  return (
    <div className={plain ? "divide-y divide-line" : "divide-y divide-line rounded-control bg-surface px-3"}>
      {picks.map((item) => {
        const meta = pickMeta(item);
        return (
          <div key={item.session_id} className="py-2" data-testid={`switch-all-pick-${item.session_id}`}>
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="font-medium text-ink">{item.title}</span>
              {item.role && <Pill size="sm">{roleLabel(item.role)}</Pill>}
              {item.launcher_change && (
                <Pill size="sm">{t("settings-modelconfiguration.bulk_follow_launcher_badge")}</Pill>
              )}
              {item.other_engine && (
                <Pill size="sm" tone="orange">
                  {t("settings-modelconfiguration.bulk_follow_engine_badge")}
                </Pill>
              )}
            </div>
            <div className="text-submeta text-ink-3">{fmt(item.current)}</div>
            {meta && <div className="text-submeta text-ink-3">{meta}</div>}
          </div>
        );
      })}
    </div>
  );
}

function PickNotes({ picks }: { picks: ModelConversationPickOverride[] }) {
  return (
    <>
      {picks.some((p) => p.launcher_change) && (
        <p className="mt-1.5 text-submeta text-ink-3" data-testid="switch-all-follow-launcher-hint">
          {t("settings-modelconfiguration.bulk_follow_launcher_hint")}
        </p>
      )}
      {picks.some((p) => p.other_engine) && (
        <p className="mt-1.5 text-submeta text-orange" data-testid="switch-all-follow-engine-hint">
          {t("settings-modelconfiguration.bulk_follow_engine_hint")}
        </p>
      )}
    </>
  );
}

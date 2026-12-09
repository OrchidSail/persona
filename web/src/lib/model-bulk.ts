import { api, ApiError } from "./api";
import { MANAGER_HEADER } from "./manager-choice";
import type { ModelProvider } from "./model-config";

export type ModelBulkSkipCode =
  | "already_matches"
  | "incompatible"
  | "read_only"
  | "triage_in_use"
  | "no_active_profile"
  | "launcher_required"
  | "invalid_model"
  | "balanced_kept";

/** What a single-model switch does to the active profile's balanced pool tiers; absent is "all". */
export type ModelSwitchTiersMode = "all" | "keep_balanced";

export type ModelSwitchMode = "smooth" | "immediate" | "balanced";
export type ModelSwitchGroupKind = "native" | "managed" | "direct";
export type ModelSwitchCapability = "all_purposes" | "background_only" | "conversation";
export type ModelSwitchBatchItemState =
  | "pending"
  | "running"
  | "handed_off"
  | "deferred_busy"
  | "failed"
  | "skipped";

export interface ModelBindingSummary {
  provider?: string;
  provider_name?: string;
  model?: string;
  effort?: string;
}

export interface ModelSwitchQuotaWindow {
  label: string;
  window_minutes?: number;
  used_percent: number;
  remaining_percent: number;
  resets_at?: string;
  model?: string;
}

export interface ModelSwitchHealth {
  state?: "ok" | "not_logged_in" | "failing" | "repairing" | "blocked" | "";
  kind?: string;
  error?: string;
  checked_at?: string;
  resets_at?: string;
  stale?: boolean;
}

export interface ModelSwitchMachineEntry {
  machine_id: string;
  machine_name: string;
  online: boolean;
  health: ModelSwitchHealth;
}

export interface ModelSwitchExtensionSync {
  extension_id?: string;
  mode?: string;
  health_state?: "healthy" | "cached_degraded" | string;
  degraded_reason?: string;
  last_synced_at?: string;
}

export interface ModelSwitchRuntimeEntry {
  provider_id: string;
  runtime?: string;
  api?: string;
  label: string;
  default_model?: string;
  models?: { id: string; name?: string }[];
  capability: ModelSwitchCapability;
  health: ModelSwitchHealth;
  selectable: boolean;
  disabled_reason?: string;
  supports_pin: boolean;
}

export interface ModelSwitchSource {
  id: string;
  group: ModelSwitchGroupKind;
  provider_id: string;
  channel_name?: string;
  label: string;
  subtitle?: string;
  runtime?: string;
  api?: string;
  default_model?: string;
  models?: { id: string; name?: string }[];
  capability: ModelSwitchCapability;
  health: ModelSwitchHealth;
  quota_windows?: ModelSwitchQuotaWindow[];
  quota_stale?: boolean;
  has_window_quota: boolean;
  machines?: ModelSwitchMachineEntry[];
  extension_sync?: ModelSwitchExtensionSync;
  entries?: ModelSwitchRuntimeEntry[];
  selectable: boolean;
  disabled_reason?: string;
  supports_pin: boolean;
  current_default?: boolean;
}

export interface ModelSwitchSourceGroup {
  kind: ModelSwitchGroupKind;
  label: string;
  hint: string;
  sources: ModelSwitchSource[];
}

export interface DirectionModelPinView {
  direction_id: string;
  machine_id?: string;
  name: string;
  project?: string;
  pinned: boolean;
  pin?: ModelBindingSummary;
  current: ModelBindingSummary;
  updated_at?: string;
}

export interface ModelSwitchSourcesResponse {
  groups: ModelSwitchSourceGroup[];
  active_profile_id?: string;
  active_profile_name?: string;
  balanced_active?: boolean;
  balanced_sources?: string[];
  direction_pins: DirectionModelPinView[];
}

export interface DirectionModelPinsResponse {
  directions: DirectionModelPinView[];
}

export interface DirectionModelPinPutRequest {
  provider: string;
  model?: string;
  effort?: string;
}

export interface DirectionModelPinPutResponse {
  direction: DirectionModelPinView;
  handoff_state?: "none" | "started" | "deferred_busy" | string;
  operation_id?: string;
}

export interface DirectionModelPinUpdate {
  direction_id: string;
  clear?: boolean;
  provider?: string;
  model?: string;
  effort?: string;
}

export interface PinnedDirectionSkipped {
  direction_id: string;
  name: string;
  pin: ModelBindingSummary;
}

export interface ModelSwitchTarget {
  provider: string;
  model?: string;
  effort?: string;
}

export interface ModelSwitchAllRequest {
  mode?: ModelSwitchMode;
  provider?: string;
  model?: string;
  effort?: string;
  sources?: ModelSwitchTarget[];
  include_sub_purposes: boolean;
  include_tiers: boolean;
  clear_conversation_picks: boolean;
  clear_routine_overrides: boolean;
  dry_run: boolean;
  direction_pin_updates?: DirectionModelPinUpdate[];
  tiers_mode?: ModelSwitchTiersMode;
}

export interface ModelBulkPurposeChange {
  purpose_id: string;
  name: string;
  sub_purpose?: boolean;
  before: ModelBindingSummary;
  after: ModelBindingSummary;
}

export interface ModelBulkTierChange {
  tier: string;
  before: ModelBindingSummary;
  after: ModelBindingSummary;
  after_candidates?: ModelBindingSummary[];
  candidate_policy?: string;
  balanced?: boolean;
}

export interface ModelBulkSkippedItem {
  purpose_id?: string;
  tier?: string;
  name: string;
  sub_purpose?: boolean;
  code: ModelBulkSkipCode;
  reason: string;
}

/** What a conversation with its own model is to the assistant; absent for any other conversation. */
export type ModelConversationRole = "main" | "supervisor" | "background";

/** How a conversation came to have its own model; absent when the hub did not record it. */
export type ModelPickSource = "app" | "start" | "tier" | "switch" | "chat" | "last_good";

export interface ModelConversationPickOverride {
  session_id: string;
  machine_id?: string;
  title: string;
  current: ModelBindingSummary;
  logical?: boolean;
  role?: ModelConversationRole;
  source?: ModelPickSource;
  picked_at?: string;
  launcher_change?: boolean;
  other_engine?: boolean;
}

export interface ModelSwitchAutoHandoffItem {
  session_id: string;
  machine_id?: string;
  title: string;
  role?: ModelConversationRole;
  current: ModelBindingSummary;
  target: ModelBindingSummary;
  other_engine: boolean;
  had_lock?: boolean;
  immediate?: boolean;
  busy?: boolean;
}

export interface ModelRoutineOverride {
  task_id: string;
  title: string;
  current: ModelBindingSummary;
}

export interface ModelOverridesSummary {
  conversation_picks: ModelConversationPickOverride[];
  routine_overrides: ModelRoutineOverride[];
}

export interface ModelSwitchBatchItem {
  session_id: string;
  machine_id?: string;
  title: string;
  role?: ModelConversationRole;
  state: ModelSwitchBatchItemState;
  operation_id?: string;
  error?: string;
  fallback?: string;
  updated_at?: string;
}

export interface ModelSwitchBatchStatus {
  batch_id: string;
  mode: ModelSwitchMode;
  state: "running" | "completed" | "partial" | "failed" | string;
  target: ModelBindingSummary;
  total: number;
  done: number;
  deferred_busy: number;
  failed: number;
  items: ModelSwitchBatchItem[];
  created_at: string;
  updated_at: string;
  completed_at?: string;
}

export interface ModelSwitchAllResponse {
  mode?: ModelSwitchMode;
  dry_run: boolean;
  applied: boolean;
  target: ModelBindingSummary;
  targets?: ModelBindingSummary[];
  active_profile_id?: string;
  active_profile_name?: string;
  will_create_profile?: boolean;
  created_profile_id?: string;
  purposes: ModelBulkPurposeChange[];
  tiers: ModelBulkTierChange[];
  skipped: ModelBulkSkippedItem[];
  conversation_picks: ModelConversationPickOverride[];
  auto_handoffs?: ModelSwitchAutoHandoffItem[];
  pinned_directions_skipped?: PinnedDirectionSkipped[];
  routine_overrides: ModelRoutineOverride[];
  batch_id?: string;
  batch?: ModelSwitchBatchStatus;
  rollback_available: boolean;
  rollback_id?: string;
  tiers_mode?: ModelSwitchTiersMode;
  /** The one saved balanced plan the switch keeps (will keep) the balanced pool it replaces in. */
  saved_balanced_profile_id?: string;
  saved_balanced_profile_name?: string;
  saved_balanced_profile_new?: boolean;
  /** The saved balanced plan was in use: it stays, and the switch goes to active_profile_id. */
  left_saved_balanced_profile?: boolean;
}

export interface ModelResetOverridesRequest {
  clear_conversation_picks: boolean;
  clear_routine_overrides: boolean;
  dry_run: boolean;
}

export interface ModelResetOverridesResponse {
  dry_run: boolean;
  applied: boolean;
  conversation_picks: ModelConversationPickOverride[];
  routine_overrides: ModelRoutineOverride[];
}

const managerHeaders = (manager?: string) => (manager ? { [MANAGER_HEADER]: manager } : undefined);

/** Fetches the unified 3-group model switch sources, or null on an older hub (404). */
export async function modelSwitchSources(
  manager?: string,
  signal?: AbortSignal,
): Promise<ModelSwitchSourcesResponse | null> {
  try {
    return await api<ModelSwitchSourcesResponse>("/model-config/switch-sources", {
      headers: managerHeaders(manager),
      signal,
      dedupe: false,
    });
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) return null;
    throw e;
  }
}

/** Fetches live progress of an immediate switch batch. */
export function modelSwitchBatch(
  batchId: string,
  manager?: string,
  signal?: AbortSignal,
): Promise<ModelSwitchBatchStatus> {
  return api<ModelSwitchBatchStatus>(`/model-config/switch-batches/${encodeURIComponent(batchId)}`, {
    headers: managerHeaders(manager),
    signal,
    dedupe: false,
  });
}

/** Fetches all resident direction leads and their independent pinned model state. */
export function directionModelPins(manager?: string, signal?: AbortSignal): Promise<DirectionModelPinsResponse> {
  return api<DirectionModelPinsResponse>("/model-config/direction-pins", {
    headers: managerHeaders(manager),
    signal,
    dedupe: false,
  });
}

/** Pins a resident direction lead (both lead conversation and its coding agents) to a dedicated model source. */
export function putDirectionModelPin(
  directionId: string,
  req: DirectionModelPinPutRequest,
  manager?: string,
): Promise<DirectionModelPinPutResponse> {
  return api<DirectionModelPinPutResponse>(`/model-config/direction-pins/${encodeURIComponent(directionId)}`, {
    method: "PUT",
    body: JSON.stringify(req),
    headers: managerHeaders(manager),
  });
}

/** Removes a resident direction lead's model pin so it follows global defaults again. */
export function deleteDirectionModelPin(
  directionId: string,
  manager?: string,
): Promise<DirectionModelPinPutResponse> {
  return api<DirectionModelPinPutResponse>(`/model-config/direction-pins/${encodeURIComponent(directionId)}`, {
    method: "DELETE",
    headers: managerHeaders(manager),
  });
}

/** Returns current locked conversation picks & scheduled task overrides, or null on an older hub (404). */
export async function modelOverrides(manager?: string, signal?: AbortSignal): Promise<ModelOverridesSummary | null> {
  try {
    return await api<ModelOverridesSummary>("/model-config/overrides", {
      headers: managerHeaders(manager),
      signal,
      dedupe: false,
    });
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) return null;
    throw e;
  }
}

export function switchAllModels(req: ModelSwitchAllRequest, manager?: string): Promise<ModelSwitchAllResponse> {
  return api<ModelSwitchAllResponse>("/model-config/switch-all", {
    method: "POST",
    body: JSON.stringify(req),
    headers: managerHeaders(manager),
  });
}

export function resetModelOverrides(
  req: ModelResetOverridesRequest,
  manager?: string,
): Promise<ModelResetOverridesResponse> {
  return api<ModelResetOverridesResponse>("/model-config/reset-overrides", {
    method: "POST",
    body: JSON.stringify(req),
    headers: managerHeaders(manager),
  });
}

export function formatBindingSummary(
  binding: ModelBindingSummary | undefined,
  effortLabel: (effort: string) => string,
  emptyLabel: string,
): string {
  if (!binding) return emptyLabel;
  const parts = [
    binding.provider_name || binding.provider,
    binding.model,
    binding.effort ? effortLabel(binding.effort) : "",
  ].filter(Boolean);
  return parts.join(" · ") || emptyLabel;
}

const NATIVE_NAMES = new Set(["claude", "codex", "agy", "pi", "omp", "traex"]);

/** Fallback grouping when an older hub lacks GET /api/v1/model-config/switch-sources. */
export function fallbackSwitchSources(
  providers: ModelProvider[],
  labels: { native: string; managed: string; direct: string },
): ModelSwitchSourcesResponse {
  const native: ModelSwitchSource[] = [];
  const managed: ModelSwitchSource[] = [];
  const direct: ModelSwitchSource[] = [];
  for (const p of providers) {
    if (p.hidden || p.kind === "plugin" || p.source === "desktop") continue;
    const launcherName = p.id.startsWith("launcher.") ? p.id.slice("launcher.".length) : "";
    if (p.kind === "api") {
      const isMessages = !p.api || p.api === "messages";
      direct.push({
        id: `direct:${p.id}`,
        group: "direct",
        provider_id: p.id,
        label: p.name || launcherName || p.id,
        api: p.api,
        default_model: p.model,
        models: p.models,
        capability: isMessages ? "all_purposes" : "background_only",
        health: {},
        has_window_quota: false,
        selectable: true,
        supports_pin: isMessages,
      });
    } else if (launcherName && p.source !== "persona" && NATIVE_NAMES.has(launcherName)) {
      native.push({
        id: `native:${launcherName}`,
        group: "native",
        provider_id: p.id,
        label: p.name || launcherName,
        runtime: p.agent || launcherName,
        default_model: p.model,
        models: p.models,
        capability: "all_purposes",
        health: {},
        has_window_quota: false,
        selectable: true,
        supports_pin: true,
      });
    } else {
      managed.push({
        id: `managed:${launcherName || p.id}`,
        group: "managed",
        provider_id: p.id,
        label: p.name || launcherName || p.id,
        runtime: p.agent,
        default_model: p.model,
        models: p.models,
        capability: "all_purposes",
        health: {},
        has_window_quota: false,
        selectable: true,
        supports_pin: true,
      });
    }
  }
  return {
    groups: [
      { kind: "native", label: labels.native, hint: "", sources: native },
      { kind: "managed", label: labels.managed, hint: "", sources: managed },
      { kind: "direct", label: labels.direct, hint: "", sources: direct },
    ],
    direction_pins: [],
  };
}

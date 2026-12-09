// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import type { ModelSwitchSourcesResponse } from "../../lib/model-bulk";
import type { ModelProvider } from "../../lib/model-config";
import { ModelSwitchAllCard } from "./ModelSwitchAllCard";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const providers: ModelProvider[] = [
  { id: "launcher.claude", name: "Claude Code", kind: "launcher", agent: "claude", model: "claude-sonnet-4-6" },
  { id: "launcher.codex", name: "Codex", kind: "launcher", agent: "codex", model: "gpt-5.4" },
  { id: "launcher.agy", name: "Antigravity", kind: "launcher", agent: "agy" },
  { id: "launcher.gw-claude", name: "Work Gateway (Claude)", kind: "launcher", agent: "claude", model: "claude-opus-4-6" },
  { id: "launcher.gw-codex", name: "Work Gateway (Codex)", kind: "launcher", agent: "codex", model: "gpt-5.4" },
  { id: "launcher.direct-anthropic", name: "Anthropic Direct", kind: "api", api: "messages", model: "claude-sonnet-4-6" },
  { id: "launcher.openai-resp", name: "OpenAI Responses", kind: "api", api: "responses", model: "gpt-4.1" },
];

const richSources: ModelSwitchSourcesResponse = {
  active_profile_id: "work",
  active_profile_name: "Work",
  balanced_active: false,
  groups: [
    {
      kind: "native",
      label: "Local logins",
      hint: "Official tools signed in on your computers",
      sources: [
        {
          id: "native:claude",
          group: "native",
          label: "Claude Code",
          provider_id: "launcher.claude",
          runtime: "claude",
          default_model: "claude-sonnet-4-6",
          capability: "all_purposes",
          supports_pin: true,
          selectable: true,
          current_default: true,
          has_window_quota: true,
          health: { state: "ok" },
          machines: [{ machine_id: "m1", machine_name: "Studio Mac", online: true, health: { state: "ok" } }],
          quota_windows: [
            { label: "5h", used_percent: 22, remaining_percent: 78, resets_at: "2026-12-06T15:00:00Z" },
            { label: "7d", used_percent: 38, remaining_percent: 62, resets_at: "2026-12-10T00:00:00Z" },
          ],
        },
        {
          id: "native:codex",
          group: "native",
          label: "Codex",
          provider_id: "launcher.codex",
          runtime: "codex",
          default_model: "gpt-5.4",
          capability: "all_purposes",
          supports_pin: true,
          selectable: true,
          has_window_quota: true,
          health: { state: "blocked", kind: "usage_limit", resets_at: "2026-12-06T16:30:00Z" },
          machines: [
            {
              machine_id: "m1",
              machine_name: "Studio Mac",
              online: true,
              health: { state: "blocked", kind: "usage_limit", resets_at: "2026-12-06T16:30:00Z" },
            },
          ],
          quota_windows: [{ label: "5h", used_percent: 100, remaining_percent: 0, resets_at: "2026-12-06T16:30:00Z" }],
        },
        {
          id: "native:agy",
          group: "native",
          label: "Antigravity",
          provider_id: "launcher.agy",
          runtime: "agy",
          capability: "all_purposes",
          supports_pin: true,
          selectable: false,
          has_window_quota: false,
          disabled_reason: "Sign in on this computer before selecting it.",
          health: { state: "not_logged_in", kind: "not_logged_in" },
          machines: [
            {
              machine_id: "m1",
              machine_name: "Studio Mac",
              online: true,
              health: { state: "not_logged_in", kind: "not_logged_in" },
            },
          ],
        },
      ],
    },
    {
      kind: "managed",
      label: "Managed gateways",
      hint: "Channels and aliases managed in Persona",
      sources: [
        {
          id: "managed:work-gw",
          group: "managed",
          label: "Work Gateway",
          channel_name: "work-gw",
          provider_id: "launcher.gw-claude",
          default_model: "claude-opus-4-6",
          capability: "all_purposes",
          supports_pin: true,
          selectable: true,
          has_window_quota: true,
          health: { state: "ok" },
          extension_sync: { mode: "managed", extension_id: "ext.gw", health_state: "live" },
          entries: [
            {
              provider_id: "launcher.gw-claude",
              label: "Claude Code",
              runtime: "claude",
              default_model: "claude-opus-4-6",
              capability: "all_purposes",
              health: { state: "ok" },
              supports_pin: true,
              selectable: true,
            },
            {
              provider_id: "launcher.gw-codex",
              label: "Codex",
              runtime: "codex",
              default_model: "gpt-5.4",
              capability: "all_purposes",
              health: { state: "ok" },
              supports_pin: true,
              selectable: true,
            },
          ],
        },
      ],
    },
    {
      kind: "direct",
      label: "Direct API & extensions",
      hint: "HTTP API endpoints and external providers",
      sources: [
        {
          id: "direct:direct-anthropic",
          group: "direct",
          label: "Anthropic Direct",
          provider_id: "launcher.direct-anthropic",
          api: "messages",
          default_model: "claude-sonnet-4-6",
          capability: "all_purposes",
          supports_pin: true,
          selectable: true,
          has_window_quota: false,
          health: { state: "ok" },
        },
        {
          id: "direct:openai-resp",
          group: "direct",
          label: "OpenAI Responses",
          provider_id: "launcher.openai-resp",
          api: "responses",
          default_model: "gpt-4.1",
          capability: "background_only",
          supports_pin: false,
          selectable: true,
          has_window_quota: false,
          health: { state: "ok" },
        },
      ],
    },
  ],
  direction_pins: [
    {
      direction_id: "dir-infra",
      name: "Core Infra",
      project: "persona",
      pinned: true,
      pin: { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-opus-4-6" },
      current: { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-opus-4-6" },
    },
    {
      direction_id: "dir-mobile",
      name: "Mobile App",
      project: "persona",
      pinned: false,
      current: { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-sonnet-4-6" },
    },
  ],
};

const json = (value: unknown, status = 200) =>
  new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

beforeEach(async () => {
  await initI18n("en");
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

describe("ModelSwitchAllCard", () => {
  it("hides gracefully when an older hub returns 404 for both overrides and switch-sources", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async () => json({ error: "not found" }, 404));

    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} onChanged={vi.fn()} />);
    });
    await flush();

    expect(host.querySelector('[data-testid="model-switch-all-card"]')).toBeNull();
  });

  it("falls back to client grouping when /switch-sources returns 404 and overrides returns empty object", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = String(input);
      if (url.includes("/model-config/overrides")) return json({});
      return json({ error: "not found" }, 404);
    });

    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} onChanged={vi.fn()} />);
    });
    await flush();

    expect(host.querySelector('[data-testid="model-switch-all-card"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="switch-group-native"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="switch-group-direct"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="reset-overrides-btn"]')?.textContent).toBe("Follow defaults again");
  });

  it("renders three groups with health, quota, not_logged_in disabled state, and background-only restrictions", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = String(input);
      if (url.includes("/model-config/switch-sources")) return json(richSources);
      if (url.includes("/model-config/overrides")) return json({ conversation_picks: [], routine_overrides: [] });
      if (url.includes("/models")) return json({ models: [] });
      return json({ error: "not found" }, 404);
    });

    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} activeProfileName="Work" onChanged={vi.fn()} />);
    });
    await flush();

    // All three groups present
    expect(host.querySelector('[data-testid="switch-group-native"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="switch-group-managed"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="switch-group-direct"]')).not.toBeNull();

    // Native Claude Code shows OK + 5h/7d quota + current default
    const claudeCard = host.querySelector('[data-testid="switch-source-native:claude"]') as HTMLElement;
    expect(claudeCard.textContent).toContain("Ready");
    expect(claudeCard.textContent).toContain("5h 78% left");
    expect(claudeCard.textContent).toContain("7d 62% left");
    expect(claudeCard.textContent).toContain("Current");

    // Native Codex shows usage_limit orange badge
    const codexCard = host.querySelector('[data-testid="switch-source-native:codex"]') as HTMLElement;
    expect(codexCard.textContent).toContain("Rate limited");

    // Native Antigravity shows neutral gray Not signed in and is disabled (not red)
    const agyCard = host.querySelector('[data-testid="switch-source-native:agy"]') as HTMLElement;
    const agyInput = host.querySelector('[data-testid="switch-source-input-native:agy"]') as HTMLInputElement;
    expect(agyCard.textContent).toContain("Not signed in");
    expect(agyCard.textContent).toContain("Sign in on this computer before selecting it.");
    expect(agyInput.disabled).toBe(true);
    expect(agyCard.innerHTML).not.toContain("text-red");

    // Managed gateway renders grouped runtime entry chips and live sync badge
    const gwCard = host.querySelector('[data-testid="switch-source-managed:work-gw"]') as HTMLElement;
    expect(gwCard.textContent).toContain("Extension synced");
    expect(host.querySelector('[data-testid="switch-entry-launcher.gw-claude"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="switch-entry-launcher.gw-codex"]')).not.toBeNull();

    // Direct API: Messages is All uses, Responses is Background text only
    expect(host.querySelector('[data-testid="switch-source-direct:direct-anthropic"]')?.textContent).toContain("All uses");
    expect(host.querySelector('[data-testid="switch-source-direct:openai-resp"]')?.textContent).toContain("Background text only");

    // Direction pin source select (opened on demand) must exclude Responses (background_only) and include Messages & Launchers
    await act(async () => {
      (host.querySelector('[data-testid="direction-pins-add"]') as HTMLButtonElement).click();
    });
    const pinSelect = host.querySelector('[data-testid="direction-pin-source-select"]') as HTMLSelectElement;
    const optionValues = Array.from(pinSelect.options).map((o) => o.value);
    expect(optionValues).toContain("launcher.claude");
    expect(optionValues).toContain("launcher.direct-anthropic");
    expect(optionValues).not.toContain("launcher.openai-resp");
    expect(optionValues).not.toContain("launcher.agy");
  });

  it("previews smooth switch with unlocked auto-handoffs and pinned skips, applies, and supports one-click undo", async () => {
    const calls: { url: string; method: string; body?: Record<string, unknown> }[] = [];
    const onChanged = vi.fn();

    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      calls.push({ url, method, body });

      if (url.includes("/model-config/switch-sources")) return json(richSources);
      if (url.includes("/model-config/overrides")) {
        return json({
          conversation_picks: [
            { session_id: "s1", title: "Release review", current: { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-opus-4-6" } },
          ],
          routine_overrides: [],
        });
      }
      if (url.includes("/providers/") && url.includes("/models")) {
        return json({ models: [{ id: "gpt-5.4", name: "GPT-5.4" }] });
      }
      if (url.includes("/model-config/switch-all")) {
        const dryRun = Boolean(body?.dry_run);
        return json({
          mode: body?.mode ?? "smooth",
          dry_run: dryRun,
          applied: !dryRun,
          target: { provider: "launcher.gw-codex", provider_name: "Work Gateway (Codex)", model: "gpt-5.4" },
          active_profile_id: "work",
          active_profile_name: "Work",
          purposes: [
            {
              purpose_id: "assistant",
              name: "Conversation defaults",
              before: { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-sonnet-4-6" },
              after: { provider: "launcher.gw-codex", provider_name: "Work Gateway (Codex)", model: "gpt-5.4" },
            },
          ],
          tiers: [
            {
              tier: "core",
              before: { provider: "launcher.claude", provider_name: "Claude Code" },
              after: { provider: "launcher.gw-codex", provider_name: "Work Gateway (Codex)", model: "gpt-5.4" },
            },
          ],
          skipped: [
            {
              purpose_id: "meeting.room",
              name: "In-meeting conversation",
              sub_purpose: true,
              code: "incompatible",
              reason: "Runs only on Claude Code.",
            },
          ],
          conversation_picks: body?.clear_conversation_picks
            ? [
                {
                  session_id: "s1",
                  title: "Release review",
                  current: { provider: "launcher.claude", model: "claude-opus-4-6" },
                  role: "supervisor",
                  source: "switch",
                  other_engine: true,
                },
              ]
            : [],
          auto_handoffs: [
            {
              session_id: "main-1",
              machine_id: "m1",
              title: "Main conversation",
              role: "main",
              current: { provider: "launcher.claude", provider_name: "Claude Code" },
              target: { provider: "launcher.gw-codex", provider_name: "Work Gateway (Codex)" },
              other_engine: true,
              had_lock: false,
              immediate: false,
            },
          ],
          pinned_directions_skipped: [
            {
              direction_id: "dir-infra",
              name: "Core Infra",
              pin: { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-opus-4-6" },
            },
          ],
          routine_overrides: [],
          rollback_available: true,
          rollback_id: dryRun ? "" : "rb-9",
        });
      }
      if (url.includes("/model-profiles/rollback")) {
        return json({ profiles: [] });
      }
      return json({ error: "not found" }, 404);
    });

    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} activeProfileName="Work" onChanged={onChanged} />);
    });
    await flush();

    // Select Managed Gateway -> Codex runtime entry chip
    await act(async () => {
      (host.querySelector('[data-testid="switch-entry-launcher.gw-codex"]') as HTMLButtonElement).click();
    });
    await flush();

    // Click preview
    await act(async () => {
      (host.querySelector('[data-testid="switch-all-preview-btn"]') as HTMLButtonElement).click();
    });
    await flush();

    expect(host.querySelector('[data-testid="switch-all-preview-purposes"]')?.textContent).toContain("Conversation defaults");
    expect(host.querySelector('[data-testid="switch-all-preview-tiers"]')?.textContent).toContain("core");
    expect(host.querySelector('[data-testid="switch-all-preview-skipped"]')?.textContent).toContain("Runs only on Claude Code.");

    // Originally unlocked main conversation auto-handoff is shown in preview
    const handoffRow = host.querySelector('[data-testid="switch-all-handoff-main-1"]') as HTMLElement;
    expect(handoffRow.textContent).toContain("Main conversation");
    expect(handoffRow.textContent).toContain("Unlocked · auto handoff");

    // Pinned direction lead skipped section is shown in preview
    const pinnedSkipRow = host.querySelector('[data-testid="switch-all-pinned-skip-dir-infra"]') as HTMLElement;
    expect(pinnedSkipRow.textContent).toContain("Core Infra");
    expect(pinnedSkipRow.textContent).toContain("Claude Code");

    // Confirm apply
    await act(async () => {
      (host.querySelector('[data-testid="switch-all-confirm-btn"]') as HTMLButtonElement).click();
    });
    await flush();

    const applyCall = calls.find((c) => c.url.includes("/model-config/switch-all") && c.body?.dry_run === false);
    expect(applyCall?.body?.mode).toBe("smooth");
    expect(applyCall?.body?.provider).toBe("launcher.gw-codex");
    expect(applyCall?.body?.clear_conversation_picks).toBe(true);
    expect(onChanged).toHaveBeenCalledTimes(1);

    // One-click undo banner appears and triggers rollback with rollback_id
    const undoBtn = host.querySelector('[data-testid="switch-all-undo-btn"]') as HTMLButtonElement;
    expect(undoBtn).not.toBeNull();
    await act(async () => {
      undoBtn.click();
    });
    await flush();

    const rollbackCall = calls.find((c) => c.url.includes("/model-profiles/rollback"));
    expect(rollbackCall).toBeDefined();
    expect(rollbackCall?.body).toEqual({ id: "rb-9" });
    expect(host.querySelector('[data-testid="switch-all-undo-banner"]')).toBeNull();
  });

  it("shows the saved balanced plan, sends tiers_mode only when asked, and lets a switch off the saved plan apply", async () => {
    const calls: { url: string; body?: Record<string, unknown> }[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      calls.push({ url, body });
      if (url.includes("/model-config/switch-sources")) return json(richSources);
      if (url.includes("/model-config/overrides")) return json({ conversation_picks: [], routine_overrides: [] });
      if (url.includes("/models")) return json({ models: [] });
      if (url.includes("/model-config/switch-all")) {
        const keep = body?.tiers_mode === "keep_balanced";
        const leaving = calls.filter((c) => c.url.includes("/model-config/switch-all")).length > 2;
        return json({
          mode: "smooth",
          dry_run: Boolean(body?.dry_run),
          applied: !body?.dry_run,
          target: { provider: "launcher.gw-codex", provider_name: "Work Gateway (Codex)", model: "gpt-5.4" },
          active_profile_id: "work",
          active_profile_name: "Work",
          purposes: [],
          tiers: keep
            ? []
            : [
                {
                  tier: "core",
                  before: { provider: "launcher.agy", provider_name: "Antigravity", effort: "xhigh" },
                  after: { provider: "launcher.gw-codex", provider_name: "Work Gateway (Codex)", model: "gpt-5.4", effort: "xhigh" },
                },
              ],
          skipped: keep ? [{ tier: "core", name: "core", code: "balanced_kept", reason: "Kept this balanced pool tier as it is." }] : [],
          conversation_picks: [],
          routine_overrides: [],
          tiers_mode: keep ? "keep_balanced" : "all",
          rollback_available: true,
          ...(keep || leaving
            ? {}
            : { saved_balanced_profile_id: "balanced-saved", saved_balanced_profile_name: "Saved balanced plan", saved_balanced_profile_new: true }),
          ...(leaving ? { left_saved_balanced_profile: true, tiers: [] } : {}),
        });
      }
      return json({ error: "not found" }, 404);
    });

    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} activeProfileName="Work" onChanged={() => {}} />);
    });
    await flush();
    await act(async () => {
      (host.querySelector('[data-testid="switch-entry-launcher.gw-codex"]') as HTMLButtonElement).click();
    });
    await flush();
    await act(async () => {
      (host.querySelector('[data-testid="switch-all-preview-btn"]') as HTMLButtonElement).click();
    });
    await flush();

    const firstReq = calls.find((c) => c.url.includes("/model-config/switch-all"));
    expect(firstReq?.body?.include_tiers).toBe(true);
    expect(firstReq?.body && "tiers_mode" in firstReq.body).toBe(false);
    expect(host.querySelector('[data-testid="switch-all-preview-saved-balanced"]')?.textContent).toContain("Saved balanced plan");
    expect(host.querySelector('[data-testid="switch-all-preview-tiers"]')?.textContent).toContain("XHigh");

    // Keep the balanced presets: the request says so and the preview no longer saves a plan.
    await act(async () => {
      (host.querySelector('[data-testid="switch-all-opt-keep-balanced"]') as HTMLInputElement).click();
    });
    await flush();
    await act(async () => {
      (host.querySelector('[data-testid="switch-all-preview-btn"]') as HTMLButtonElement).click();
    });
    await flush();
    const keepReq = calls.filter((c) => c.url.includes("/model-config/switch-all"))[1];
    expect(keepReq?.body?.tiers_mode).toBe("keep_balanced");
    expect(host.querySelector('[data-testid="switch-all-preview-saved-balanced"]')).toBeNull();

    // Off the saved plan with nothing else to change: the move itself is the change, so it can be applied.
    await act(async () => {
      (host.querySelector('[data-testid="switch-all-opt-keep-balanced"]') as HTMLInputElement).click();
    });
    await flush();
    await act(async () => {
      (host.querySelector('[data-testid="switch-all-preview-btn"]') as HTMLButtonElement).click();
    });
    await flush();
    expect(host.querySelector('[data-testid="switch-all-preview-left-saved-balanced"]')?.textContent).toContain("Work");
    expect(host.querySelector('[data-testid="switch-all-no-changes"]')).toBeNull();
    expect((host.querySelector('[data-testid="switch-all-confirm-btn"]') as HTMLButtonElement).disabled).toBe(false);
  });

  it("supports immediate mode preview with busy deferral and displays batch status after apply", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      if (url.includes("/model-config/switch-sources")) return json(richSources);
      if (url.includes("/model-config/overrides")) return json({ conversation_picks: [], routine_overrides: [] });
      if (url.includes("/models")) return json({ models: [] });
      if (url.includes("/model-config/switch-all")) {
        const dryRun = Boolean(body?.dry_run);
        return json({
          mode: "immediate",
          dry_run: dryRun,
          applied: !dryRun,
          target: { provider: "launcher.codex", provider_name: "Codex" },
          purposes: [
            {
              purpose_id: "assistant",
              name: "Conversation defaults",
              before: { provider: "launcher.claude", provider_name: "Claude Code" },
              after: { provider: "launcher.codex", provider_name: "Codex" },
            },
          ],
          tiers: [],
          skipped: [],
          conversation_picks: [],
          auto_handoffs: [
            {
              session_id: "main-1",
              title: "Main conversation",
              role: "main",
              current: { provider: "launcher.claude", provider_name: "Claude Code" },
              target: { provider: "launcher.codex", provider_name: "Codex" },
              other_engine: true,
              had_lock: false,
              immediate: true,
              busy: false,
            },
            {
              session_id: "lead-mobile",
              title: "Mobile App",
              role: "supervisor",
              current: { provider: "launcher.claude", provider_name: "Claude Code" },
              target: { provider: "launcher.codex", provider_name: "Codex" },
              other_engine: true,
              had_lock: false,
              immediate: true,
              busy: true,
            },
          ],
          pinned_directions_skipped: [],
          routine_overrides: [],
          rollback_available: true,
          batch_id: dryRun ? "" : "batch-1",
          batch: dryRun
            ? undefined
            : {
                batch_id: "batch-1",
                mode: "immediate",
                state: "partial",
                total: 2,
                done: 1,
                deferred_busy: 1,
                failed: 0,
                items: [
                  { session_id: "main-1", title: "Main conversation", role: "main", state: "handed_off" },
                  { session_id: "lead-mobile", title: "Mobile App", role: "supervisor", state: "deferred_busy" },
                ],
              },
        });
      }
      return json({ error: "not found" }, 404);
    });

    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} onChanged={vi.fn()} />);
    });
    await flush();

    // Switch to Immediate mode
    await act(async () => {
      (host.querySelector('[data-testid="switch-mode-immediate"]') as HTMLButtonElement).click();
    });
    await flush();

    // Preview
    await act(async () => {
      (host.querySelector('[data-testid="switch-all-preview-btn"]') as HTMLButtonElement).click();
    });
    await flush();

    expect(host.querySelector('[data-testid="switch-all-handoff-main-1"]')?.textContent).toContain("Hands off now");
    expect(host.querySelector('[data-testid="switch-all-handoff-lead-mobile"]')?.textContent).toContain("Busy");

    // Confirm apply
    await act(async () => {
      (host.querySelector('[data-testid="switch-all-confirm-btn"]') as HTMLButtonElement).click();
    });
    await flush();

    const batchCard = host.querySelector('[data-testid="switch-all-batch-status"]') as HTMLElement;
    expect(batchCard).not.toBeNull();
    expect(batchCard.textContent).toContain("Handed off");
    expect(batchCard.textContent).toContain("Deferred (busy)");
  });

  it("enforces 2-3 source selection in balanced mode and shows auto-create profile preview", async () => {
    const calls: { url: string; body?: Record<string, unknown> }[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      calls.push({ url, body });
      if (url.includes("/model-config/switch-sources")) {
        return json({ ...richSources, active_profile_id: "", active_profile_name: "" });
      }
      if (url.includes("/model-config/overrides")) return json({ conversation_picks: [], routine_overrides: [] });
      if (url.includes("/model-config/switch-all")) {
        const dryRun = Boolean(body?.dry_run);
        return json({
          mode: "balanced",
          dry_run: dryRun,
          applied: !dryRun,
          target: { provider: "launcher.claude", provider_name: "Claude Code" },
          targets: [
            { provider: "launcher.claude", provider_name: "Claude Code" },
            { provider: "launcher.codex", provider_name: "Codex" },
            { provider: "launcher.direct-anthropic", provider_name: "Anthropic Direct" },
          ],
          active_profile_name: "Balanced",
          will_create_profile: true,
          created_profile_id: dryRun ? "" : "balanced",
          purposes: [],
          tiers: [
            {
              tier: "core",
              before: { provider: "launcher.claude", provider_name: "Claude Code" },
              after: { provider: "launcher.claude", provider_name: "Claude Code" },
              after_candidates: [
                { provider: "launcher.claude", provider_name: "Claude Code" },
                { provider: "launcher.codex", provider_name: "Codex" },
              ],
              candidate_policy: "pace",
              balanced: true,
            },
          ],
          skipped: [],
          conversation_picks: [],
          auto_handoffs: [],
          pinned_directions_skipped: [],
          routine_overrides: [],
          rollback_available: true,
          rollback_id: dryRun ? "" : "rb-bal",
        });
      }
      return json({ models: [] });
    });

    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} onChanged={vi.fn()} />);
    });
    await flush();

    // Switch to Balanced mode (pre-selects top 2 selectable sources: claude + codex)
    await act(async () => {
      (host.querySelector('[data-testid="switch-mode-balanced"]') as HTMLButtonElement).click();
    });
    await flush();

    // Pay-as-you-go badge appears on windowless direct API in balanced mode
    expect(host.querySelector('[data-testid="switch-source-direct:direct-anthropic"]')?.textContent).toContain("Pay-as-you-go fallback");

    // Check 3rd source (Anthropic Direct)
    const thirdInput = host.querySelector('[data-testid="switch-source-input-direct:direct-anthropic"]') as HTMLInputElement;
    await act(async () => {
      thirdInput.click();
    });
    await flush();

    // 4th selectable source (Work Gateway) is now disabled because cap is 3
    const fourthInput = host.querySelector('[data-testid="switch-source-input-managed:work-gw"]') as HTMLInputElement;
    expect(fourthInput.disabled).toBe(true);

    // Preview balanced switch
    await act(async () => {
      (host.querySelector('[data-testid="switch-all-preview-btn"]') as HTMLButtonElement).click();
    });
    await flush();

    expect(host.querySelector('[data-testid="switch-all-preview-autocreate"]')?.textContent).toContain("Balanced");
    expect(host.querySelector('[data-testid="switch-all-preview-tiers"]')?.textContent).toContain("Balanced pool");

    // Confirm apply
    await act(async () => {
      (host.querySelector('[data-testid="switch-all-confirm-btn"]') as HTMLButtonElement).click();
    });
    await flush();

    const applyCall = calls.find((c) => c.url.includes("/model-config/switch-all") && c.body?.dry_run === false);
    expect(applyCall?.body?.mode).toBe("balanced");
    expect(Array.isArray(applyCall?.body?.sources)).toBe(true);
    expect((applyCall?.body?.sources as unknown[]).length).toBe(3);
  });

  const sixDirections = (pinned: Record<string, { provider: string; provider_name: string; model?: string }>) =>
    ["Core Infra", "Mobile App", "Web", "Hub", "Docs", "Ops"].map((name, i) => {
      const id = `dir-${i}`;
      const pin = pinned[id];
      return {
        direction_id: id,
        name,
        pinned: Boolean(pin),
        pin,
        current: pin ?? { provider: "launcher.claude", provider_name: "Claude Code" },
      };
    });

  const renderWithPins = async (directionPins: ModelSwitchSourcesResponse["direction_pins"], extra?: (url: string, method: string) => Response | undefined) => {
    const calls: { url: string; method: string; body?: Record<string, unknown> }[] = [];
    const onChanged = vi.fn();
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      calls.push({ url, method, body });
      const hit = extra?.(url, method);
      if (hit) return hit;
      if (url.includes("/model-config/switch-sources")) return json({ ...richSources, direction_pins: directionPins });
      if (url.includes("/model-config/overrides")) return json({ conversation_picks: [], routine_overrides: [] });
      return json({ models: [] });
    });
    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} onChanged={onChanged} />);
    });
    await flush();
    return { calls, onChanged };
  };

  const section = () => host.querySelector('[data-testid="direction-pins-section"]') as HTMLElement;

  it("collapses the direction pins section to a header and one line when nothing is pinned", async () => {
    await renderWithPins(sixDirections({}));

    expect(section().textContent).toContain("Direction lead pinned models");
    expect(host.querySelector('[data-testid="direction-pins-status"]')?.textContent).toBe("All follow global");
    expect(section().textContent).toContain("one-click switches skip them");
    // No unpinned direction is listed and no editor field is rendered until "Add pin" is pressed.
    expect(section().querySelectorAll("select, input").length).toBe(0);
    expect(section().querySelector('[data-testid^="direction-pin-row-"]')).toBeNull();
    expect(section().textContent).not.toContain("Mobile App");
    const add = host.querySelector('[data-testid="direction-pins-add"]') as HTMLButtonElement;
    expect(add.textContent).toContain("Add pin");
    expect(add.disabled).toBe(false);
  });

  it("opens one inline add row, saves the pin and collapses again", async () => {
    const { calls, onChanged } = await renderWithPins(sixDirections({}), (url, method) =>
      url.includes("/model-config/direction-pins/dir-1") && method === "PUT"
        ? json({
            direction: {
              direction_id: "dir-1",
              name: "Mobile App",
              pinned: true,
              pin: { provider: "launcher.codex", provider_name: "Codex", model: "gpt-5.4" },
            },
            handoff_state: "handed_off",
          })
        : undefined,
    );

    await act(async () => {
      (host.querySelector('[data-testid="direction-pins-add"]') as HTMLButtonElement).click();
    });
    expect(section().querySelectorAll('[data-testid="direction-pin-editor"]').length).toBe(1);
    const dirSelect = host.querySelector('[data-testid="direction-pin-direction-select"]') as HTMLSelectElement;
    expect(dirSelect.options.length).toBe(6);
    expect((host.querySelector('[data-testid="direction-pins-add"]') as HTMLButtonElement).disabled).toBe(true);

    const sourceSelect = host.querySelector('[data-testid="direction-pin-source-select"]') as HTMLSelectElement;
    const modelInput = host.querySelector('[data-testid="direction-pin-model-input"]') as HTMLInputElement;
    await act(async () => {
      dirSelect.value = "dir-1";
      dirSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await act(async () => {
      sourceSelect.value = "launcher.codex";
      sourceSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    const valueSetter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
    await act(async () => {
      valueSetter?.call(modelInput, "gpt-5.4");
      modelInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => {
      (host.querySelector('[data-testid="direction-pin-save"]') as HTMLButtonElement).click();
    });
    await flush();

    const putCall = calls.find((c) => c.method === "PUT" && c.url.includes("/direction-pins/dir-1"));
    expect(putCall?.body?.provider).toBe("launcher.codex");
    expect(putCall?.body?.model).toBe("gpt-5.4");
    expect(onChanged).toHaveBeenCalledTimes(1);
    expect(host.querySelector('[data-testid="direction-pin-editor"]')).toBeNull();
  });

  it("cancels the inline add row without calling the hub", async () => {
    const { calls } = await renderWithPins(sixDirections({}));
    await act(async () => {
      (host.querySelector('[data-testid="direction-pins-add"]') as HTMLButtonElement).click();
    });
    await act(async () => {
      (host.querySelector('[data-testid="direction-pin-cancel"]') as HTMLButtonElement).click();
    });
    expect(host.querySelector('[data-testid="direction-pin-editor"]')).toBeNull();
    expect(section().querySelectorAll("select, input").length).toBe(0);
    expect(calls.some((c) => c.url.includes("/direction-pins"))).toBe(false);
  });

  it("lists only pinned directions as single compact rows, edits one in place and restores follow-global", async () => {
    const { calls, onChanged } = await renderWithPins(
      sixDirections({
        "dir-0": { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-opus-4-6" },
        "dir-3": { provider: "launcher.codex", provider_name: "Codex", model: "gpt-5.4" },
      }),
      (url, method) => {
        if (url.includes("/model-config/direction-pins/dir-0") && method === "PUT") {
          return json({
            direction: {
              direction_id: "dir-0",
              name: "Core Infra",
              pinned: true,
              pin: { provider: "launcher.direct-anthropic", provider_name: "Anthropic Direct" },
            },
            handoff_state: "deferred_busy",
          });
        }
        if (url.includes("/model-config/direction-pins/dir-3") && method === "DELETE") {
          return json({ direction: { direction_id: "dir-3", name: "Hub", pinned: false } });
        }
        return undefined;
      },
    );

    expect(host.querySelector('[data-testid="direction-pins-status"]')?.textContent).toBe("2 pinned");
    const rows = section().querySelectorAll('[data-testid^="direction-pin-row-"]');
    expect(rows.length).toBe(2);
    const infra = host.querySelector('[data-testid="direction-pin-row-dir-0"]') as HTMLElement;
    expect(infra.textContent).toContain("Core Infra");
    expect(infra.textContent).toContain("Claude Code");
    expect(infra.textContent).toContain("claude-opus-4-6");
    expect(infra.querySelector("select, input")).toBeNull();
    expect(section().textContent).not.toContain("Mobile App");

    // Edit: only that direction opens, with its name locked and its current pin prefilled.
    await act(async () => {
      (host.querySelector('[data-testid="direction-pin-edit-dir-0"]') as HTMLButtonElement).click();
    });
    expect(section().querySelectorAll('[data-testid="direction-pin-editor"]').length).toBe(1);
    expect(host.querySelector('[data-testid="direction-pin-direction-select"]')).toBeNull();
    expect(host.querySelector('[data-testid="direction-pin-editor-name"]')?.textContent).toBe("Core Infra");
    const sourceSelect = host.querySelector('[data-testid="direction-pin-source-select"]') as HTMLSelectElement;
    const modelInput = host.querySelector('[data-testid="direction-pin-model-input"]') as HTMLInputElement;
    expect(sourceSelect.value).toBe("launcher.claude");
    expect(modelInput.value).toBe("claude-opus-4-6");
    expect(host.querySelector('[data-testid="direction-pin-row-dir-0"]')).toBeNull();
    expect(host.querySelector('[data-testid="direction-pin-row-dir-3"]')).not.toBeNull();

    await act(async () => {
      sourceSelect.value = "launcher.direct-anthropic";
      sourceSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    const valueSetter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
    await act(async () => {
      valueSetter?.call(modelInput, "");
      modelInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => {
      (host.querySelector('[data-testid="direction-pin-save"]') as HTMLButtonElement).click();
    });
    await flush();
    const putCall = calls.find((c) => c.method === "PUT" && c.url.includes("/direction-pins/dir-0"));
    expect(putCall?.body?.provider).toBe("launcher.direct-anthropic");
    expect(putCall?.body?.model).toBeUndefined();
    expect(host.querySelector('[data-testid="direction-pin-editor"]')).toBeNull();

    // Restore follow-global on Hub.
    await act(async () => {
      (host.querySelector('[data-testid="direction-unpin-dir-3"]') as HTMLButtonElement).click();
    });
    await flush();
    expect(calls.find((c) => c.method === "DELETE" && c.url.includes("/direction-pins/dir-3"))).toBeDefined();
    expect(onChanged).toHaveBeenCalledTimes(2);
  });

  it("hides the add button once every direction is pinned", async () => {
    const pin = { provider: "launcher.claude", provider_name: "Claude Code" };
    await renderWithPins(
      sixDirections(Object.fromEntries(Array.from({ length: 6 }, (_, i) => [`dir-${i}`, pin]))),
    );
    expect(host.querySelector('[data-testid="direction-pins-status"]')?.textContent).toBe("6 pinned");
    expect(host.querySelector('[data-testid="direction-pins-add"]')).toBeNull();
    expect(section().querySelectorAll('[data-testid^="direction-pin-row-"]').length).toBe(6);
  });

  it("opens standalone reset overrides dialog and confirms reset", async () => {
    const calls: { url: string; body?: Record<string, unknown> }[] = [];
    const onChanged = vi.fn();

    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      calls.push({ url, body });

      if (url.includes("/model-config/switch-sources")) return json(richSources);
      if (url.includes("/model-config/overrides")) {
        return json({
          conversation_picks: [{ session_id: "s1", title: "Release review", current: { provider: "launcher.claude" } }],
          routine_overrides: [{ task_id: "rt1", title: "Morning brief", current: { provider: "launcher.claude" } }],
        });
      }
      if (url.includes("/model-config/reset-overrides")) {
        return json({
          dry_run: Boolean(body?.dry_run),
          applied: !body?.dry_run,
          conversation_picks: body?.clear_conversation_picks
            ? [{ session_id: "s1", title: "Release review", current: { provider: "launcher.claude" } }]
            : [],
          routine_overrides: body?.clear_routine_overrides
            ? [{ task_id: "rt1", title: "Morning brief", current: { provider: "launcher.claude" } }]
            : [],
        });
      }
      return json({ models: [] });
    });

    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} onChanged={onChanged} />);
    });
    await flush();

    expect(host.querySelector('[data-testid="reset-overrides-btn"]')?.textContent).toContain("2");

    await act(async () => {
      (host.querySelector('[data-testid="reset-overrides-btn"]') as HTMLButtonElement).click();
    });
    await flush();

    await act(async () => {
      (document.body.querySelector('[data-testid="reset-overrides-confirm-btn"]') as HTMLButtonElement).click();
    });
    await flush();

    const applyReset = calls.find((c) => c.url.includes("/model-config/reset-overrides") && c.body?.dry_run === false);
    expect(applyReset).toBeDefined();
    expect(applyReset?.body?.clear_conversation_picks).toBe(true);
    expect(applyReset?.body?.clear_routine_overrides).toBe(true);
    expect(onChanged).toHaveBeenCalledTimes(1);
  });
});

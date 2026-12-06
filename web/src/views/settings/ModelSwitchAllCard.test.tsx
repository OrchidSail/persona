// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import type { ModelProvider } from "../../lib/model-config";
import { ModelSwitchAllCard } from "./ModelSwitchAllCard";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const providers: ModelProvider[] = [
  { id: "launcher.claude", name: "Claude Code", kind: "launcher", model: "claude-sonnet-4-6" },
  { id: "launcher.codex", name: "Codex", kind: "launcher", agent: "codex", model: "gpt-5.4" },
  { id: "launcher.api", name: "OpenAI API", kind: "api", api: "responses", model: "gpt-4.1" },
];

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
  it("hides gracefully when an older hub returns 404 for /model-config/overrides", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async () => json({ error: "not found" }, 404));

    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} onChanged={vi.fn()} />);
    });
    await flush();

    expect(host.querySelector('[data-testid="model-switch-all-card"]')).toBeNull();
  });

  it("treats an overrides answer without its lists as none instead of failing to draw", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async () => json({}));

    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} onChanged={vi.fn()} />);
    });
    await flush();

    expect(host.querySelector('[data-testid="model-switch-all-card"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="reset-overrides-btn"]')?.textContent).toBe("Reset locked overrides");
  });

  it("previews changes, skipped incompatible items, and applies with rollback hint", async () => {
    const calls: { url: string; method: string; body?: Record<string, unknown> }[] = [];
    const onChanged = vi.fn();
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      calls.push({ url, method, body });

      if (url.includes("/model-config/overrides")) {
        return json({
          conversation_picks: [
            { session_id: "s1", title: "Release review", current: { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-opus-4-6" } },
          ],
          routine_overrides: [
            { task_id: "rt1", title: "Morning brief", current: { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-opus-4-6" } },
          ],
        });
      }
      if (url.includes("/providers/") && url.includes("/models")) {
        return json({ models: [{ id: "gpt-5.4", name: "GPT-5.4" }] });
      }
      if (url.includes("/model-config/switch-all")) {
        const dryRun = Boolean(body?.dry_run);
        return json({
          dry_run: dryRun,
          applied: !dryRun,
          target: { provider: "launcher.codex", provider_name: "Codex", model: "gpt-5.4", effort: "high" },
          active_profile_id: "work",
          active_profile_name: "Work",
          purposes: [
            {
              purpose_id: "assistant",
              name: "Conversation defaults",
              before: { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-sonnet-4-6" },
              after: { provider: "launcher.codex", provider_name: "Codex", model: "gpt-5.4", effort: "high" },
            },
          ],
          tiers: [
            {
              tier: "core",
              before: { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-sonnet-4-6" },
              after: { provider: "launcher.codex", provider_name: "Codex", model: "gpt-5.4", effort: "high" },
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
            ? [{ session_id: "s1", title: "Release review", current: { provider: "launcher.claude", model: "claude-opus-4-6" } }]
            : [],
          routine_overrides: [],
          rollback_available: true,
          rollback_id: dryRun ? "" : "rb-9",
        });
      }
      return json({ error: "not found" }, 404);
    });

    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} activeProfileName="Work" onChanged={onChanged} />);
    });
    await flush();

    const card = host.querySelector('[data-testid="model-switch-all-card"]');
    expect(card).not.toBeNull();
    expect(host.querySelector('[data-testid="reset-overrides-btn"]')?.textContent).toContain("2");

    // Pick Codex + high effort + check clear conversation picks
    const providerSel = host.querySelector('[data-testid="switch-all-provider"]') as HTMLSelectElement;
    const effortSel = host.querySelector('[data-testid="switch-all-effort"]') as HTMLSelectElement;
    const clearPicksBox = host.querySelector('[data-testid="switch-all-opt-picks"]') as HTMLInputElement;
    await act(async () => {
      providerSel.value = "launcher.codex";
      providerSel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await flush();
    await act(async () => {
      effortSel.value = "high";
      effortSel.dispatchEvent(new Event("change", { bubbles: true }));
      clearPicksBox.click();
    });

    // Click preview
    const previewBtn = host.querySelector('[data-testid="switch-all-preview-btn"]') as HTMLButtonElement;
    await act(async () => {
      previewBtn.click();
    });
    await flush();

    expect(document.body.querySelector('[data-testid="switch-all-preview-purposes"]')?.textContent).toContain("Conversation defaults");
    expect(document.body.querySelector('[data-testid="switch-all-preview-tiers"]')?.textContent).toContain("core");
    expect(document.body.querySelector('[data-testid="switch-all-preview-skipped"]')?.textContent).toContain("Runs only on Claude Code.");
    expect(document.body.querySelector('[data-testid="switch-all-preview-picks"]')?.textContent).toContain("Release review");

    // Confirm apply
    const confirmBtn = document.body.querySelector('[data-testid="switch-all-confirm-btn"]') as HTMLButtonElement;
    await act(async () => {
      confirmBtn.click();
    });
    await flush();

    const applyCall = calls.find((c) => c.url.includes("/model-config/switch-all") && c.body?.dry_run === false);
    expect(applyCall).toBeDefined();
    expect(applyCall?.body?.provider).toBe("launcher.codex");
    expect(applyCall?.body?.clear_conversation_picks).toBe(true);
    // A hub whose preview did not list conversations is never sent the conversation fields.
    expect(applyCall?.body).not.toHaveProperty("include_conversations");
    expect(applyCall?.body).not.toHaveProperty("exclude_conversations");
    expect(document.body.querySelector('[data-testid="switch-all-preview-conversations"]')).toBeNull();
    expect(onChanged).toHaveBeenCalledTimes(1);
  });

  it("lists the main and supervisor conversations, applies with exclusions, echoes each outcome and restores", async () => {
    const calls: { url: string; method: string; body?: Record<string, unknown> }[] = [];
    const before = { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-sonnet-4-6" };
    const after = { provider: "launcher.codex", provider_name: "Codex", model: "gpt-5.4" };
    const planned = [
      { machine_id: "m1", session_id: "main-1", role: "main", title: "Persona", before, after, launcher_change: true, level: "handoff", outcome: "ready" },
      { machine_id: "m2", session_id: "lead-1", role: "supervisor", title: "Travel", before, after, launcher_change: true, level: "handoff", outcome: "queued" },
      { machine_id: "m1", session_id: "lead-2", role: "supervisor", title: "Home", before: after, after, outcome: "unchanged" },
    ];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      calls.push({ url, method, body });
      if (url.includes("/model-config/overrides")) return json({ conversation_picks: [], routine_overrides: [] });
      if (url.includes("/switch-all/restore-conversations")) {
        return json({
          batch_id: "batch-2",
          restore_of: "batch-1",
          settled: false,
          conversations: [{ machine_id: "m1", session_id: "main-1", role: "main", title: "Persona", before: after, after: before, outcome: "switching" }],
        });
      }
      if (url.includes("/model-config/switch-all")) {
        const dryRun = Boolean(body?.dry_run);
        return json({
          dry_run: dryRun,
          applied: !dryRun,
          target: after,
          purposes: [],
          tiers: [],
          skipped: [],
          conversation_picks: [],
          routine_overrides: [],
          rollback_available: false,
          conversations_supported: true,
          active_agents: 2,
          conversations: dryRun
            ? planned
            : [
                { ...planned[0], outcome: "refused", reason: "another logical switch is still running" },
                { ...planned[1], outcome: "excluded" },
                planned[2],
              ],
          conversation_batch_id: dryRun ? undefined : "batch-1",
          conversations_settled: !dryRun,
        });
      }
      return json({ models: [] });
    });

    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} onChanged={vi.fn()} />);
    });
    await flush();
    await act(async () => {
      (host.querySelector('[data-testid="switch-all-preview-btn"]') as HTMLButtonElement).click();
    });
    await flush();

    // The master switch sits right under the conversations heading, not by the confirm button, and starts off:
    // only the model settings would change and the list stays folded away.
    const master = document.body.querySelector('[data-testid="switch-all-conversations-toggle-input"]') as HTMLInputElement;
    expect(master.checked).toBe(false);
    const conversations = document.body.querySelector('[data-testid="switch-all-preview-conversations"]') as HTMLElement;
    const masterRow = document.body.querySelector('[data-testid="switch-all-conversations-toggle"]') as HTMLElement;
    expect(conversations.contains(masterRow)).toBe(true);
    expect(conversations.firstElementChild?.nextElementSibling).toBe(masterRow);
    const confirmRow = (document.body.querySelector('[data-testid="switch-all-confirm-btn"]') as HTMLElement).parentElement as HTMLElement;
    expect(confirmRow.contains(masterRow)).toBe(false);
    expect(document.body.querySelector('[data-testid="switch-all-conversations-toggle"]')?.textContent).toContain(
      "Also switch all current conversations (main and resident supervisors)",
    );
    expect(document.body.querySelector('[data-testid="switch-all-conversations-toggle-hint"]')?.textContent).toContain(
      "only the model settings change",
    );
    // Off and on name the same conversations: the one already on the target is not counted.
    expect(document.body.querySelector('[data-testid="switch-all-conversations-off"]')?.textContent).toContain("2 current conversations");
    expect(document.body.querySelector('[data-testid="switch-all-conversation-toggle-main-1"]')).toBeNull();
    expect(document.body.querySelector('[data-testid="switch-all-undo-scope"]')).toBeNull();
    expect((document.body.querySelector('[data-testid="switch-all-confirm-btn"]') as HTMLButtonElement).disabled).toBe(true);

    await act(async () => {
      master.click();
    });
    expect(document.body.querySelector('[data-testid="switch-all-conversations-toggle-hint"]')?.textContent).toContain(
      "the conversations listed below (2)",
    );
    expect(document.body.querySelector('[data-testid="switch-all-conversations-off"]')).toBeNull();
    // On, the list opens below the switch.
    const firstRow = document.body.querySelector('[data-testid="switch-all-conversation-toggle-main-1"]') as HTMLElement;
    expect(masterRow.compareDocumentPosition(firstRow) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    const section = document.body.querySelector('[data-testid="switch-all-preview-conversations"]');
    expect(section?.textContent).toContain("Main conversation and resident supervisors (3)");
    expect(section?.textContent).toContain("Changes launcher: continues in a new segment from a handoff summary.");
    expect(document.body.querySelector('[data-testid="switch-all-agents-untouched"]')?.textContent).toContain("Agents at work (2)");
    expect(document.body.querySelector('[data-testid="switch-all-undo-scope"]')?.textContent).toContain("Undo restores model settings only");
    // Once on, each is included; a conversation already on the target has nothing to untick.
    const mainToggle = document.body.querySelector('[data-testid="switch-all-conversation-toggle-main-1"]') as HTMLInputElement;
    const leadToggle = document.body.querySelector('[data-testid="switch-all-conversation-toggle-lead-1"]') as HTMLInputElement;
    expect(mainToggle.checked).toBe(true);
    expect(leadToggle.checked).toBe(true);
    expect(document.body.querySelector('[data-testid="switch-all-conversation-toggle-lead-2"]')).toBeNull();
    expect((document.body.querySelector('[data-testid="switch-all-confirm-btn"]') as HTMLButtonElement).disabled).toBe(false);

    await act(async () => {
      leadToggle.click();
    });
    await act(async () => {
      (document.body.querySelector('[data-testid="switch-all-confirm-btn"]') as HTMLButtonElement).click();
    });
    await flush();

    const previewCall = calls.find((c) => c.url.includes("/model-config/switch-all") && c.body?.dry_run === true);
    expect(previewCall?.body).not.toHaveProperty("include_conversations");
    const applyCall = calls.find((c) => c.url.includes("/model-config/switch-all") && c.body?.dry_run === false);
    expect(applyCall?.body?.include_conversations).toBe(true);
    expect(applyCall?.body?.exclude_conversations).toEqual([{ machine_id: "m2", session_id: "lead-1" }]);

    const result = document.body.querySelector('[data-testid="switch-all-result"]');
    expect(result?.textContent).toContain("Not switched");
    expect(result?.textContent).toContain("another logical switch is still running");
    expect(result?.textContent).toContain("Left as is");
    expect(document.body.querySelector('[data-testid="switch-all-result-undo-scope"]')).not.toBeNull();

    await act(async () => {
      (document.body.querySelector('[data-testid="switch-all-result-restore"]') as HTMLButtonElement).click();
    });
    await flush();
    const restoreCall = calls.find((c) => c.url.includes("/switch-all/restore-conversations"));
    expect(restoreCall?.method).toBe("POST");
    expect(restoreCall?.body).toEqual({ batch_id: "batch-1" });
    expect(document.body.querySelector('[data-testid="switch-all-result"]')?.textContent).toContain("Switching");
    expect((document.body.querySelector('[data-testid="switch-all-result-restore"]') as HTMLButtonElement).disabled).toBe(true);
    expect(document.body.querySelector('[data-testid="switch-all-result-refresh"]')).not.toBeNull();
  });

  it("leaves the current conversations alone when the master switch stays off", async () => {
    const calls: { url: string; body?: Record<string, unknown> }[] = [];
    const before = { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-sonnet-4-6" };
    const after = { provider: "launcher.codex", provider_name: "Codex", model: "gpt-5.4" };
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      calls.push({ url, body });
      if (url.includes("/model-config/overrides")) return json({ conversation_picks: [], routine_overrides: [] });
      if (url.includes("/model-config/switch-all")) {
        const dryRun = Boolean(body?.dry_run);
        return json({
          dry_run: dryRun,
          applied: !dryRun,
          target: after,
          purposes: [{ purpose_id: "chat", name: "Chat", before, after }],
          tiers: [],
          skipped: [],
          conversation_picks: [],
          routine_overrides: [],
          rollback_available: !dryRun,
          conversations_supported: true,
          active_agents: 0,
          conversations: dryRun
            ? [{ machine_id: "m1", session_id: "main-1", role: "main", title: "Persona", before, after, outcome: "ready" }]
            : [],
        });
      }
      return json({ models: [] });
    });

    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} onChanged={vi.fn()} />);
    });
    await flush();
    await act(async () => {
      (host.querySelector('[data-testid="switch-all-preview-btn"]') as HTMLButtonElement).click();
    });
    await flush();

    expect((document.body.querySelector('[data-testid="switch-all-conversations-toggle-input"]') as HTMLInputElement).checked).toBe(false);
    const confirm = document.body.querySelector('[data-testid="switch-all-confirm-btn"]') as HTMLButtonElement;
    expect(confirm.disabled).toBe(false);
    await act(async () => {
      confirm.click();
    });
    await flush();

    const applyCall = calls.find((c) => c.url.includes("/model-config/switch-all") && c.body?.dry_run === false);
    expect(applyCall?.body).not.toHaveProperty("include_conversations");
    expect(applyCall?.body).not.toHaveProperty("exclude_conversations");
    expect(document.body.querySelector('[data-testid="switch-all-result"]')).toBeNull();
  });

  it("opens standalone reset overrides dialog and confirms reset", async () => {
    const calls: { url: string; body?: Record<string, unknown> }[] = [];
    const onChanged = vi.fn();
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      calls.push({ url, body });
      if (url.includes("/model-config/overrides")) {
        return json({
          conversation_picks: [{ session_id: "s1", title: "Alpha chat", current: { provider_name: "Codex", model: "gpt-5.4" } }],
          routine_overrides: [],
        });
      }
      if (url.includes("/model-config/reset-overrides")) {
        const dryRun = Boolean(body?.dry_run);
        return json({
          dry_run: dryRun,
          applied: !dryRun,
          conversation_picks: [{ session_id: "s1", title: "Alpha chat", current: { provider_name: "Codex", model: "gpt-5.4" } }],
          routine_overrides: [],
        });
      }
      return json({ models: [] });
    });

    await act(async () => {
      root.render(<ModelSwitchAllCard providers={providers} onChanged={onChanged} />);
    });
    await flush();

    const resetBtn = host.querySelector('[data-testid="reset-overrides-btn"]') as HTMLButtonElement;
    await act(async () => {
      resetBtn.click();
    });
    await flush();

    expect(document.body.textContent).toContain("Alpha chat");
    const confirmReset = document.body.querySelector('[data-testid="reset-overrides-confirm-btn"]') as HTMLButtonElement;
    await act(async () => {
      confirmReset.click();
    });
    await flush();

    const resetApply = calls.find((c) => c.url.includes("/model-config/reset-overrides") && c.body?.dry_run === false);
    expect(resetApply).toBeDefined();
    expect(resetApply?.body?.clear_conversation_picks).toBe(true);
    expect(onChanged).toHaveBeenCalledTimes(1);
  });
});

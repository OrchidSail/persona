// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
  })) as typeof window.matchMedia;
});
vi.mock("../../ui/Markdown", () => ({ Markdown: () => null }));
vi.mock("./ModelProfiles", () => ({ ModelProfiles: () => null }));
vi.mock("../../lib/managers", () => ({
  useRoster: () => ({ default: "assistant", managers: [{ id: "assistant", name: "Personal" }] }),
  managerOrder: (r: { managers: unknown[] }) => r.managers,
  managerOf: () => null,
}));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null }));
vi.mock("./Skills", () => ({ SkillsGroup: () => null }));
vi.mock("../../lib/store", () => ({ useStore: () => [], refreshAssistant: vi.fn(), onHubEvent: () => () => {} }));
vi.mock("../../ui/atoms", async (original) => ({ ...await original<typeof import("../../ui/atoms")>(), toast: vi.fn() }));

import { initI18n } from "../../i18n";
import { resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { AssistantSettings } from "./AssistantSettings";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let host: HTMLDivElement;

const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });
const flush = async () => {
  await vi.dynamicImportSettled();
  for (let i = 0; i < 8; i++) {
    await act(async () => { await Promise.resolve(); });
  }
};

// The personal build offers Default and Autonomous only: the model_led bundle entry and dialog are not reachable from
// AssistantSettings, even for a hub that is on model_led with unmet recommended settings, and the bundle route is never
// called. The backend keeps the bundle (assistant.model_led_bundle and its routes) as upstream.
describe("AssistantSettings in the personal build hides the model_led bundle", () => {
  let bundleCalls: string[];

  beforeEach(async () => {
    await initI18n("en");
    history.replaceState(null, "", "/settings?tab=assistant");
    resetManagerChoice();
    setRosterDefault("assistant");
    bundleCalls = [];
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).split("?")[0];
      if (path.endsWith("/assistant/settings/model-led-bundle")) {
        bundleCalls.push(init?.method ?? "GET");
        return json({}, 500);
      }
      if (path.endsWith("/assistant")) {
        return json({
          manager: "assistant",
          orchestration_policy: "model_led",
          agent_card_supervision: "main_only",
          task_lessons: false,
          auto_supervision_mode: "all",
          autopull_idle_directions: false,
          supervision_batch_minutes: 0,
        });
      }
      if (path.endsWith("/tasks")) return json({ tasks: [] });
      if (path.endsWith("/memory")) return json({ files: [] });
      throw new Error(`Unexpected path: ${path}`);
    }));
  });

  afterEach(async () => {
    act(() => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    vi.unstubAllGlobals();
    resetManagerChoice();
    await initI18n("zh-Hans");
  });

  it("shows no bundle entry or dialog and never calls the bundle route", async () => {
    await act(async () => root.render(<AssistantSettings />));
    await flush();
    const advanced = host.querySelector<HTMLButtonElement>('[data-settings-group="advanced-automation"] button[aria-expanded="false"]');
    if (advanced) {
      await act(async () => advanced.click());
      await flush();
    }
    expect(host.querySelector('[data-orchestration-policy-current="model_led"]')).not.toBeNull();
    expect(host.querySelector('[data-settings-row="model-led-bundle"]')).toBeNull();
    expect(host.querySelector('[data-testid="orchestration-policy-model_led"]')).toBeNull();
    await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="orchestration-policy-guided"]')!.click());
    await flush();
    expect(document.body.querySelector("[data-model-led-bundle-dialog]")).toBeNull();
    expect(bundleCalls).toEqual([]);
  });
});

// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const KEY = "persona.conversation-topics-bar";
const origLocal = Object.getOwnPropertyDescriptor(window, "localStorage");

async function load() {
  vi.resetModules();
  return import("./conversation-topics-bar");
}

beforeEach(() => {
  localStorage.clear();
});

afterEach(() => {
  if (origLocal) Object.defineProperty(window, "localStorage", origLocal);
  localStorage.clear();
  vi.resetModules();
});

describe("conversation topics bar preference", () => {
  it("defaults to hidden when no localStorage key is set", async () => {
    const m = await load();
    expect(localStorage.getItem(KEY)).toBeNull();
    expect(m.conversationTopicsBarShown()).toBe(false);
  });

  it("persists an explicit on/off choice in localStorage", async () => {
    const m = await load();
    m.setConversationTopicsBarShown(true);
    expect(localStorage.getItem(KEY)).toBe("1");
    expect(m.conversationTopicsBarShown()).toBe(true);

    const reloaded = await load();
    expect(reloaded.conversationTopicsBarShown()).toBe(true);

    reloaded.setConversationTopicsBarShown(false);
    expect(localStorage.getItem(KEY)).toBeNull();
    expect(reloaded.conversationTopicsBarShown()).toBe(false);
    expect((await load()).conversationTopicsBarShown()).toBe(false);
  });

  it("treats legacy stored values as their explicit choice", async () => {
    const m = await load();
    localStorage.setItem(KEY, "true");
    expect(m.conversationTopicsBarShown()).toBe(true);
    localStorage.setItem(KEY, "false");
    expect(m.conversationTopicsBarShown()).toBe(false);
    localStorage.setItem(KEY, "0");
    expect(m.conversationTopicsBarShown()).toBe(false);
  });

  it("notifies subscribers on storage events from other tabs", async () => {
    const m = await load();
    const { act } = await import("react");
    const { createRoot } = await import("react-dom/client");
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    const seen: boolean[] = [];
    function Probe() {
      seen.push(m.useConversationTopicsBarShown());
      return null;
    }
    const host = document.createElement("div");
    const root = createRoot(host);
    const { createElement } = await import("react");
    await act(async () => root.render(createElement(Probe)));
    expect(seen.at(-1)).toBe(false);
    localStorage.setItem(KEY, "1");
    await act(async () => {
      dispatchEvent(new StorageEvent("storage", { key: KEY }));
    });
    expect(seen.at(-1)).toBe(true);
    act(() => root.unmount());
  });

  it("falls back to false when storage is blocked and keeps the choice in memory", async () => {
    Object.defineProperty(window, "localStorage", {
      get: () => {
        throw new DOMException("The operation is insecure.", "SecurityError");
      },
      configurable: true,
    });
    const m = await load();
    expect(m.conversationTopicsBarShown()).toBe(false);
    expect(() => m.setConversationTopicsBarShown(true)).not.toThrow();
    expect(m.conversationTopicsBarShown()).toBe(true);
    expect(() => m.setConversationTopicsBarShown(false)).not.toThrow();
    expect(m.conversationTopicsBarShown()).toBe(false);
  });
});

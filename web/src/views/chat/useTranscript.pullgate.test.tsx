// @vitest-environment jsdom
// The stale-page safety net on a slow link (#13677): an ask that fails is asked again later each time, never twice at
// once for one session across its open views, and not at all for an archived session.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { listenSession } from "../../lib/store";
import type { Item, ItemsPage } from "../../lib/types";
import { ApiError } from "../../lib/api";

const calls: string[] = [];
type Listener = Parameters<typeof listenSession>[2];
let mode: "fail" | "hang" | "ok" = "fail";
let pageHandler: ((path: string, signal?: AbortSignal) => Promise<ItemsPage>) | null = null;
let pullSignal: AbortSignal | undefined;
let lastTranscript: ReturnType<typeof useTranscript> | undefined;
let lastListener: Listener | undefined;

vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: vi.fn(async (path: string, init?: { signal?: AbortSignal }): Promise<ItemsPage> => {
    calls.push(path);
    if (path.includes("after_seq=")) {
      pullSignal = init?.signal;
      if (mode === "fail") throw new ApiError(502, "the computer did not answer in time", { code: "timeout" });
      if (mode === "hang") {
        return new Promise<ItemsPage>((_resolve, reject) => {
          init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")), { once: true });
        });
      }
      return { items: [item(101)], to_seq: 101 } as ItemsPage;
    }
    if (pageHandler) return pageHandler(path, init?.signal);
    return { items: [item(100)], to_seq: 100 } as ItemsPage;
  }),
}));
vi.mock("../../lib/store", async (orig) => ({
  ...(await orig<typeof import("../../lib/store")>()),
  send: vi.fn(),
  listenSession: (_mid: string, _sid: string, l: Listener) => {
    lastListener = l;
    return () => { if (lastListener === l) lastListener = undefined; };
  },
}));

const { useTranscript, resetStalePullsForTests } = await import("./useTranscript");
const { noteArchived } = await import("../../lib/agent-archives");

function item(seq: number): Item {
  return { id: `i${seq}`, seq, role: "assistant", kind: "text", text: `row ${seq}`, ts: "2026-11-06T00:00:00Z" } as Item;
}

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function Probe({ sid, rev, readOnly, updatedAt }: { sid: string; rev?: number; readOnly?: boolean; updatedAt?: string }) {
  lastTranscript = useTranscript("m1", sid, { rev, readOnly, updatedAt });
  return null;
}

let root: Root;
beforeEach(() => {
  vi.useFakeTimers();
  calls.length = 0;
  mode = "fail";
  pageHandler = null;
  pullSignal = undefined;
  lastTranscript = undefined;
  lastListener = undefined;
  resetStalePullsForTests();
  vi.spyOn(document, "visibilityState", "get").mockReturnValue("visible");
  root = createRoot(document.createElement("div"));
});
afterEach(() => {
  act(() => root.unmount());
  vi.restoreAllMocks();
  vi.useRealTimers();
});

const pulls = () => calls.filter((c) => c.includes("after_seq=")).length;
const wait = async (ms: number) => {
  for (let t = 0; t < ms; t += 1000) await act(async () => void vi.advanceTimersByTime(1000)); // asks settle in between
};

describe("the stale pull on a slow link (#13677)", () => {
  it("asks less and less often while its asks fail", async () => {
    act(() => root.render(<Probe sid="slow" rev={100} />));
    await act(async () => {});
    act(() => root.render(<Probe sid="slow" rev={110} />)); // the list moved on; no push came
    const at: number[] = [];
    for (let t = 0; t < 10 * 60_000; t += 1000) {
      const before = pulls();
      await wait(1000);
      if (pulls() > before) at.push(t);
    }
    // Before the gate it asked every 10 s for as long as asks failed: 60 in ten minutes.
    expect(at.length).toBeGreaterThan(3);
    expect(at.length).toBeLessThanOrEqual(10);
    const gaps = at.slice(1).map((t, i) => t - at[i]);
    expect(gaps[gaps.length - 1]).toBeGreaterThanOrEqual(gaps[0] * 4); // backing off
    expect(Math.max(...gaps)).toBeLessThanOrEqual(5 * 60_000 + 2000); // and capped
  });

  it("starts over once an ask works", async () => {
    act(() => root.render(<Probe sid="recovers" rev={100} />));
    await act(async () => {});
    act(() => root.render(<Probe sid="recovers" rev={110} />));
    await wait(60_000);
    const failed = pulls();
    expect(failed).toBeGreaterThan(1);
    mode = "ok";
    await wait(5 * 60_000);
    const after = pulls();
    expect(after).toBe(failed + 1); // one ask brought it; nothing more to ask about
  });

  it("never has two asks out for one session across its views", async () => {
    mode = "hang";
    act(() => root.render(<><Probe sid="twice" rev={100} /><Probe sid="twice" rev={100} readOnly /></>));
    await act(async () => {});
    act(() => root.render(<><Probe sid="twice" rev={110} /><Probe sid="twice" rev={110} readOnly /></>));
    await wait(120_000);
    expect(pulls()).toBe(1);
  });

  it("does not ask about an archived session", async () => {
    noteArchived({ machine_id: "m1", session_id: "archived" } as Parameters<typeof noteArchived>[0], true);
    act(() => root.render(<Probe sid="archived" rev={100} />));
    await act(async () => {});
    expect(calls.length).toBe(1); // opening it still reads its page
    act(() => root.render(<Probe sid="archived" rev={110} />));
    await wait(120_000);
    expect(pulls()).toBe(0);
    noteArchived({ machine_id: "m1", session_id: "archived" } as Parameters<typeof noteArchived>[0], false);
  });

  it("defers stale after_seq pulls while another view has a slow readPage in flight", async () => {
    mode = "ok";
    let finishSecondPage!: (page: ItemsPage) => void;
    let pageCalls = 0;
    pageHandler = () => {
      pageCalls++;
      if (pageCalls === 1) return Promise.resolve({ items: [item(100)], to_seq: 100 } as ItemsPage);
      return new Promise<ItemsPage>((resolve) => { finishSecondPage = resolve; });
    };

    // View 1 settles its first page, then View 2 mounts with a slow readPage in flight.
    act(() => root.render(<Probe sid="slow-read-overlap" rev={100} />));
    await act(async () => {});
    act(() => root.render(<><Probe sid="slow-read-overlap" rev={110} /><Probe sid="slow-read-overlap" rev={110} readOnly /></>));
    await wait(20_000);
    expect(pulls()).toBe(0);

    // Once View 2's readPage resolves, View 1 receives the published page and subsequent rev moves still trigger normal pulls.
    await act(async () => { finishSecondPage({ items: [item(100), item(101)], to_seq: 101 } as ItemsPage); });
    act(() => root.render(<><Probe sid="slow-read-overlap" rev={120} /><Probe sid="slow-read-overlap" rev={120} readOnly /></>));
    await wait(12_000);
    expect(pulls()).toBe(1);
  });

  it("does not launch after_seq=0 full scans after a failed initial readPage before any authoritative page lands", async () => {
    mode = "ok";
    pageHandler = () => Promise.reject(new ApiError(502, "the computer did not answer in time", { code: "timeout" }));

    act(() => root.render(<Probe sid="initial-timeout" rev={100} updatedAt="2026-11-06T00:05:00Z" />));
    await act(async () => {});
    act(() => root.render(<Probe sid="initial-timeout" rev={110} updatedAt="2026-11-06T00:05:10Z" />));
    await wait(30_000);
    expect(pulls()).toBe(0);

    // Once a WebSocket replay supplies an authoritative page, stale catch-up pulls resume normally.
    act(() => lastListener?.items?.({ items: [item(100)], to_seq: 100, has_more: true } as Parameters<NonNullable<Listener["items"]>>[0]));
    act(() => root.render(<Probe sid="initial-timeout" rev={120} updatedAt="2026-11-06T00:05:20Z" />));
    await wait(12_000);
    expect(pulls()).toBe(1);
    expect(calls.find((c) => c.includes("after_seq="))).toContain("after_seq=100");
  });

  it("aborts an in-flight after_seq pull when reload starts readPage and suppresses gap fills during readPage", async () => {
    mode = "hang";
    let finishReload!: (page: ItemsPage) => void;
    let firstDone = false;
    pageHandler = () => {
      if (!firstDone) {
        firstDone = true;
        return Promise.resolve({ items: [item(100)], to_seq: 100 } as ItemsPage);
      }
      return new Promise<ItemsPage>((resolve) => { finishReload = resolve; });
    };

    act(() => root.render(<Probe sid="abort-on-reload" rev={100} />));
    await act(async () => {});
    act(() => root.render(<Probe sid="abort-on-reload" rev={110} />));
    await wait(6_000);
    expect(pulls()).toBe(1);
    expect(pullSignal?.aborted).toBe(false);

    // Starting reload aborts the hung after_seq pull immediately.
    act(() => lastTranscript?.reload());
    expect(pullSignal?.aborted).toBe(true);

    // A gapped WS push arriving while readPage is in flight must not start a parallel after_seq pull.
    act(() => lastListener?.items?.({ items: [item(105)], from_seq: 105, to_seq: 105 } as Parameters<NonNullable<Listener["items"]>>[0]));
    await wait(6_000);
    expect(pulls()).toBe(1);

    await act(async () => { finishReload({ items: [item(100), item(105)], to_seq: 105 } as ItemsPage); });
  });
});

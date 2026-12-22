import { describe, expect, it } from "vitest";
import { bulkSummary, runBulk, type BulkRow } from "./bulk";

class Limited extends Error {
  constructor(public seconds: number) {
    super("rate limited");
  }
}

function harness(over: Partial<Parameters<typeof runBulk<string>>[1]> = {}) {
  const slept: number[] = [];
  const seen: BulkRow<string>[][] = [];
  const opts = {
    run: async () => {},
    describe: (e: unknown) => (e as Error).message,
    retryAfter: (e: unknown) => (e instanceof Limited ? e.seconds : undefined),
    onProgress: (rows: BulkRow<string>[]) => seen.push(rows),
    stopped: () => false,
    gapMs: 250,
    sleep: async (ms: number) => {
      slept.push(ms);
    },
    ...over,
  };
  return { opts, slept, seen };
}

describe("runBulk", () => {
  it("runs the items in order, with a pause between two requests", async () => {
    const order: string[] = [];
    const h = harness({ run: async (x) => void order.push(x) });
    const rows = await runBulk(["a", "b", "c"], h.opts);
    expect(order).toEqual(["a", "b", "c"]);
    expect(h.slept).toEqual([250, 250]);
    expect(rows.map((r) => r.status)).toEqual(["done", "done", "done"]);
    // Progress was reported from "all waiting" to "all done".
    expect(h.seen[0].map((r) => r.status)).toEqual(["waiting", "waiting", "waiting"]);
    expect(h.seen.at(-1)!.map((r) => r.status)).toEqual(["done", "done", "done"]);
  });

  it("goes on after a failure and keeps its reason", async () => {
    const h = harness({
      run: async (x) => {
        if (x === "b") throw new Error("not connected");
      },
    });
    const rows = await runBulk(["a", "b", "c"], h.opts);
    expect(rows.map((r) => [r.status, r.message])).toEqual([
      ["done", undefined],
      ["failed", "not connected"],
      ["done", undefined],
    ]);
  });

  it("leaves out what does not apply, without a request or a pause for it", async () => {
    const order: string[] = [];
    const h = harness({
      run: async (x) => void order.push(x),
      skip: (x) => (x === "a" || x === "b" ? "already approved" : undefined),
    });
    const rows = await runBulk(["a", "b", "c", "d"], h.opts);
    expect(order).toEqual(["c", "d"]);
    expect(h.slept).toEqual([250]);
    expect(rows[0]).toEqual({ item: "a", status: "skipped", message: "already approved" });
  });

  it("waits out the rate limit once, then gives the item up", async () => {
    let calls = 0;
    const once = harness({
      run: async () => {
        if (++calls === 1) throw new Limited(10);
      },
    });
    expect((await runBulk(["a"], once.opts))[0].status).toBe("done");
    expect(once.slept).toEqual([10_000]);

    const twice = harness({
      run: async () => {
        throw new Limited(2);
      },
    });
    const rows = await runBulk(["a", "b"], twice.opts);
    expect(rows.map((r) => r.status)).toEqual(["failed", "failed"]);
    expect(twice.slept).toEqual([2000, 250, 2000]);
  });

  it("does not wait for a rate limit that asks for too long", async () => {
    const h = harness({
      run: async () => {
        throw new Limited(600);
      },
    });
    expect((await runBulk(["a"], h.opts))[0]).toMatchObject({ status: "failed", message: "rate limited" });
    expect(h.slept).toEqual([]);
  });

  it("stops between two items when asked, and says what was not started", async () => {
    let stop = false;
    const h = harness({
      run: async (x) => {
        if (x === "b") stop = true;
      },
      stopped: () => stop,
    });
    const rows = await runBulk(["a", "b", "c", "d"], h.opts);
    expect(rows.map((r) => r.status)).toEqual(["done", "done", "waiting", "waiting"]);
    expect(bulkSummary(rows)).toBe("2 done, 2 not started");
  });
});

describe("bulkSummary", () => {
  it("counts what happened", () => {
    const row = (status: BulkRow<string>["status"]): BulkRow<string> => ({ item: "x", status });
    expect(bulkSummary([row("done"), row("done"), row("failed"), row("skipped")])).toBe("2 done, 1 failed, 1 skipped");
    expect(bulkSummary([])).toBe("0 done");
  });
});

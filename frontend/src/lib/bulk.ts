// Runs one request per item, one after the other, slowly enough to stay
// under headscale's rate limit (100 requests per 10 seconds by default, shared
// with everything else this UI asks for).

export type BulkStatus = "waiting" | "running" | "done" | "failed" | "skipped";

export interface BulkRow<T> {
  item: T;
  status: BulkStatus;
  /** Why it failed or was skipped. */
  message?: string;
}

export interface BulkOptions<T> {
  /** The request for one item; throws when it fails. */
  run: (item: T) => Promise<unknown>;
  /** Why an item is left out, or undefined to run it. */
  skip?: (item: T) => string | undefined;
  /** The text to show for a failure. */
  describe: (err: unknown) => string;
  /** Seconds to wait when the rate limit refused a request; undefined for any other failure. */
  retryAfter: (err: unknown) => number | undefined;
  /** Called after every change with the rows so far. */
  onProgress: (rows: BulkRow<T>[]) => void;
  /** Checked before each item; true stops the run and leaves the rest waiting. */
  stopped: () => boolean;
  /** Pause between two requests, in milliseconds. */
  gapMs?: number;
  sleep?: (ms: number) => Promise<void>;
}

/** Four requests a second leave more than half of headscale's default limit for the rest of the UI. */
export const BULK_GAP_MS = 250;
/** The longest a run waits for the rate limit before it gives an item up. */
const MAX_RETRY_WAIT_S = 30;

const realSleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));

export async function runBulk<T>(items: T[], opts: BulkOptions<T>): Promise<BulkRow<T>[]> {
  const sleep = opts.sleep ?? realSleep;
  const gap = opts.gapMs ?? BULK_GAP_MS;
  const rows: BulkRow<T>[] = items.map((item) => {
    const why = opts.skip?.(item);
    return why ? { item, status: "skipped", message: why } : { item, status: "waiting" };
  });
  const report = () => opts.onProgress(rows.map((r) => ({ ...r })));
  report();

  let first = true;
  for (const row of rows) {
    if (row.status !== "waiting") continue;
    if (opts.stopped()) break;
    if (!first) await sleep(gap);
    first = false;
    row.status = "running";
    report();
    try {
      try {
        await opts.run(row.item);
      } catch (err) {
        // The rate limit says when to come back: wait that long, once.
        const wait = opts.retryAfter(err);
        if (wait === undefined || wait > MAX_RETRY_WAIT_S || opts.stopped()) throw err;
        await sleep(Math.max(wait, 1) * 1000);
        await opts.run(row.item);
      }
      row.status = "done";
    } catch (err) {
      row.status = "failed";
      row.message = opts.describe(err);
    }
    report();
  }
  return rows;
}

/** "3 done, 1 failed, 2 skipped" — the outcome of a run in a few words. */
export function bulkSummary(rows: BulkRow<unknown>[]): string {
  const count = (s: BulkStatus) => rows.filter((r) => r.status === s).length;
  const parts = [`${count("done")} done`];
  if (count("failed")) parts.push(`${count("failed")} failed`);
  if (count("skipped")) parts.push(`${count("skipped")} skipped`);
  if (count("waiting")) parts.push(`${count("waiting")} not started`);
  return parts.join(", ");
}

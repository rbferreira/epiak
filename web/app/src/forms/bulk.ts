// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { serverNow } from "../api/clock";

// maintenanceBody is the window a bulk "maintenance" creates for one object: a switch with no
// duration, else a one-off window that starts now and lasts duration seconds. Now is the server's
// clock, not the browser's: a browser a few minutes ahead would start the window late.
export function maintenanceBody(object: string, duration: number, note: string, now: number = serverNow()) {
  return duration === 0
    ? { object, kind: "switch", active: true, note }
    : { object, kind: "once", starts_at: new Date(now).toISOString(), ends_at: new Date(now + duration * 1000).toISOString(), note };
}

// One object's outcome in a bulk change (data-model.md, Bulk run).
export interface Outcome<T> {
  item: T;
  ok: boolean;
  error?: string;
}

// runBulk applies fn to every item, at most limit at a time, and reports each one's outcome in the
// input's order; a failure does not stop the rest (spec 006 FR-008, research R7).
export async function runBulk<T>(items: T[], fn: (item: T) => Promise<unknown>, limit = 4, onProgress?: (done: number) => void): Promise<Outcome<T>[]> {
  const out: Outcome<T>[] = new Array<Outcome<T>>(items.length);
  const queue = items.entries(); // shared: each worker takes the next item
  let done = 0;
  const worker = async () => {
    for (const [i, item] of queue) {
      try {
        await fn(item);
        out[i] = { item, ok: true };
      } catch (e) {
        out[i] = { item, ok: false, error: e instanceof Error ? e.message : String(e) };
      }
      onProgress?.(++done);
    }
  };
  await Promise.all(Array.from({ length: Math.min(limit, items.length) }, worker));
  return out;
}

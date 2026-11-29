// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The strip of a check's last results (spec 083): what the API sends, the five states a bar can have,
// and the words that sum a strip up. Kept apart from the component so it is tested without a browser.

// What GET /checks/heartbeats sends for one check: three arrays of one length, oldest first.
export interface Beats {
  host?: string; // set when the check is that host's host check
  at: number[]; // Unix seconds
  state: string; // one letter each: u up, d down, m inside a maintenance window
  ms: number[]; // how long each took
}

export type BeatState = "up" | "slow" | "down" | "maintenance" | "unknown";

export interface Beat {
  at: number | null; // Unix seconds; null for a bar with no result behind it
  state: BeatState;
  ms: number | null;
}

// The bars in a strip.
export const BEATS = 30;

// A result is slow when it took more than SLOW_FACTOR times what is usual for its check (the median
// of its passing results) and at least SLOW_FLOOR_MS: a quick check that doubled is not slow.
export const SLOW_FACTOR = 3;
export const SLOW_FLOOR_MS = 200;

function median(xs: number[]): number {
  if (xs.length === 0) return 0;
  const s = [...xs].sort((a, b) => a - b);
  const mid = Math.floor(s.length / 2);
  return s.length % 2 ? (s[mid] as number) : ((s[mid - 1] as number) + (s[mid] as number)) / 2;
}

// toBeats turns a check's answer into at most n bars, the last result at the right. A strip draws
// only the results there are (pad false: a check with three results is three bars, and one with none
// is empty); padded, the bars before the first result are "unknown", so the answer is exactly n.
export function toBeats(b: Beats | undefined, n = BEATS, pad = true): Beat[] {
  const count = Math.min(b?.at.length ?? 0, n);
  const first = (b?.at.length ?? 0) - count;
  const usual = b ? median(b.ms.filter((_, i) => b.state[i] === "u" && (b.ms[i] ?? 0) > 0)) : 0;
  const out: Beat[] = Array.from({ length: pad ? n - count : 0 }, () => ({ at: null, state: "unknown", ms: null }));
  for (let i = first; b && i < first + count; i++) {
    const ms = b.ms[i] ?? 0;
    const letter = b.state[i];
    let state: BeatState = letter === "d" ? "down" : letter === "m" ? "maintenance" : "up";
    if (state === "up" && usual > 0 && ms >= SLOW_FLOOR_MS && ms > SLOW_FACTOR * usual) state = "slow";
    out.push({ at: b.at[i] ?? null, state, ms: state === "down" ? null : ms });
  }
  return out;
}

export const beatStates: BeatState[] = ["up", "slow", "down", "maintenance", "unknown"];

// tally counts the bars of each state.
export function tally(beats: Beat[]): Record<BeatState, number> {
  const out: Record<BeatState, number> = { up: 0, slow: 0, down: 0, maintenance: 0, unknown: 0 };
  for (const b of beats) out[b.state]++;
  return out;
}

// forObject finds the answer for an object of the overview: "check:12" is the check with that id,
// "host:web1" is the host check of that host.
export function forObject(all: Record<string, Beats> | undefined, key: string): Beats | undefined {
  if (!all) return undefined;
  if (key.startsWith("check:")) return all[key.slice("check:".length)];
  if (key.startsWith("host:")) {
    const name = key.slice("host:".length);
    return Object.values(all).find((b) => b.host === name);
  }
  return undefined;
}

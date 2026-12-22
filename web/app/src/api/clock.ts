// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The server's clock against this browser's, read from the Date of the server's answers. What the
// screens count from a time the server gave (an acknowledgment, the end of a wait) is counted with
// it: a browser whose clock is a minute wrong would otherwise hide a row at once, or keep it for
// minutes (spec 117).
let offset = 0;
// The offset comes from the answer that took the least time within a window: its Date is the
// closest to the moment the browser read it. lastDate is the newest Date taken in that window.
const WINDOW = 5 * 60_000;
let bestRtt = Infinity;
let bestAt = 0;
let lastDate = 0;

// noteServerDate takes the Date header of an answer, `rtt` ms after the request left. The header
// says whole seconds, so a difference under two seconds is no difference. An answer that came from
// a cache (`cached`: it had an Age) or has an older Date than one already taken says nothing about
// now, and one that took longer than the best of the window is a worse measure of it.
export function noteServerDate(header: string | null, now: number = Date.now(), rtt = 0, cached = false): void {
  const at = header ? Date.parse(header) : NaN;
  if (Number.isNaN(at) || cached) return;
  if (now - bestAt >= WINDOW) {
    bestRtt = Infinity;
    lastDate = 0;
  }
  if (at < lastDate || rtt > bestRtt) return;
  lastDate = at;
  bestRtt = rtt;
  bestAt = now;
  const diff = at + rtt / 2 - now;
  offset = Math.abs(diff) < 2000 ? 0 : diff;
}

// serverNow is the present time by the server's clock, in milliseconds.
export const serverNow = (now: number = Date.now()): number => now + offset;

// forgetServerDate is for tests: the clock starts again from the browser's.
export function forgetServerDate(): void {
  offset = 0;
  bestRtt = Infinity;
  bestAt = 0;
  lastDate = 0;
}

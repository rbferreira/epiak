// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The server's clock against this browser's, read from the Date of the server's answers. What the
// screens count from a time the server gave (an acknowledgment, the end of a wait) is counted with
// it: a browser whose clock is a minute wrong would otherwise hide a row at once, or keep it for
// minutes (spec 117).
let offset = 0;

// noteServerDate takes the Date header of an answer. The header says whole seconds, so a
// difference under two seconds is no difference.
export function noteServerDate(header: string | null, now: number = Date.now()): void {
  const at = header ? Date.parse(header) : NaN;
  if (Number.isNaN(at)) return;
  offset = Math.abs(at - now) < 2000 ? 0 : at - now;
}

// serverNow is the present time by the server's clock, in milliseconds.
export const serverNow = (now: number = Date.now()): number => now + offset;

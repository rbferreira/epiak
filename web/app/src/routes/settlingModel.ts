// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// While Epiak settles after an outage (spec 101, FR-005) the Overview and the Incidents screen say,
// in one line, when it came back, until when it waits before opening alerts, and how many things
// are still out. Kept apart from the component so it is tested without a browser.

// What GET /settling sends.
export interface Settling {
  settling: boolean;
  since?: string;
  until?: string;
  out: number;
  restarting?: Restart[]; // spec 116: absent when no machine says it is shutting down
}

// One open restart window (spec 116, FR-020): a machine whose agent said it is shutting down.
export interface Restart {
  host: string;
  kind: string; // reboot, kexec, poweroff, halt or unknown
  since: string;
  until: string;
}

// comesBack says whether the machine is expected to come back by itself: a reboot or a kexec.
// A power off, a halt or an unknown way of leaving is "shut down by command".
export const comesBack = (kind: string | undefined): boolean => kind === undefined || kind === "reboot" || kind === "kexec";

// restartStateKey is the catalog key of a restarting object's state, by the window's kind; without
// the kind (a screen that has only the state) it is "Restarting".
export const restartStateKey = (kind?: string): string => (comesBack(kind) ? "state.restarting" : "state.shut_down");

// stateKeyOf is the catalog key of an object's state: a restarting one by the kind of its window.
export const stateKeyOf = (state: string, kind?: string): string => (state === "restarting" ? restartStateKey(kind) : "state." + state);

// restartCounterKey names the overview's one counter of machines that left: "Restarting" while all of
// them come back, "Shut down" while none does, and both words when it is a mix.
export function restartCounterKey(kinds: (string | undefined)[]): string {
  const back = kinds.filter(comesBack).length;
  return back === kinds.length ? "counters.restarting" : back === 0 ? "counters.shut_down" : "counters.restarting_or_shut_down";
}

// restartKindOf is the kind of the window that covers host, or undefined when there is none.
export function restartKindOf(v: Settling | undefined, host: string | undefined): string | undefined {
  return host === undefined ? undefined : v?.restarting?.find((r) => r.host === host)?.kind;
}

// names writes a list of names the way the language does: "a, b and c", "a, b e c".
function names(list: string[], lang: string): string {
  return new Intl.ListFormat(lang === "en" ? "en-GB" : lang, { style: "long", type: "conjunction" }).format(list);
}

// restartingLine is the key and parameters of the one line the Overview says while windows are
// open, or null when there is nothing to say. Windows that reached their end are left out, as an
// answer kept from before would show them.
export function restartingLine(
  v: Settling | undefined,
  now: number,
  lang: string,
  timeZone?: string,
): { key: string; params: Record<string, string | number> } | null {
  const open = (v?.restarting ?? []).filter((r) => Date.parse(r.until) > now);
  const first = open[0];
  if (!first) return null;
  // The earliest end: the one time that is true for every machine the line names.
  const until = hourMinute(open.reduce((a, r) => (Date.parse(r.until) < Date.parse(a) ? r.until : a), first.until), lang, timeZone);
  if (open.length === 1) {
    return {
      key: comesBack(first.kind) ? "restarting.one" : "restarting.one_off",
      params: { host: first.host, since: hourMinute(first.since, lang, timeZone), until },
    };
  }
  // Some were turned off, and nothing says they come back: the line does not call them restarting.
  const key = open.every((r) => comesBack(r.kind)) ? "restarting.several" : "restarting.several_off";
  return { key, params: { n: open.length, hosts: names(open.map((r) => r.host), lang), until } };
}

// While settling the line is asked again every so often: the count changes and the line goes
// when the wait ends.
export const SETTLING_REFRESH_MS = 15_000;

// hourMinute is a time of day to the minute, "16:06", in the reader's zone or UTC.
export function hourMinute(iso: string, lang: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(lang, { hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone }).format(new Date(iso));
}

// settlingWords are the parameters of the line, or null when there is nothing to say: not settling,
// or past its end (an answer kept from before).
export function settlingWords(v: Settling | undefined, now: number, lang: string, timeZone?: string): { since: string; until: string; count: number } | null {
  if (!v?.settling || !v.since || !v.until || Date.parse(v.until) <= now) return null;
  return { since: hourMinute(v.since, lang, timeZone), until: hourMinute(v.until, lang, timeZone), count: v.out };
}

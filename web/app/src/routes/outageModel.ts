// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// A possible power cut (spec 119): what GET /outages sends, and what the card says of it. Kept apart
// from the component so it is tested without a browser.
import { hourMinute } from "./settlingModel";

export interface OutageHost {
  host: string;
  machine?: string; // the host it runs on; absent for a machine of its own
  unclean: boolean;
  back_at: string | null;
  state: string; // back, out (it should be back and is not) or off (expected off)
}

export interface Outage {
  id: number;
  started_at: string;
  ended_at: string;
  settling: boolean;
  hosts: OutageHost[];
}

// How many hosts a sentence names before "and N more", and how long after Epiak's return a host is
// late: the settling's ten minutes (spec 101).
const NAMED = 5;
const LATE_MS = 10 * 60_000;

export interface Sentence {
  key: string;
  params: Record<string, string | number>;
}

type Translate = (key: string, opts?: Record<string, unknown>) => string;

function names(hosts: OutageHost[], lang: string, t: Translate): string {
  const all = hosts.map((h) => h.host);
  const shown = all.length > NAMED + 1 ? [...all.slice(0, NAMED), t("outage.more", { count: all.length - NAMED })] : all;
  return new Intl.ListFormat(lang === "en" ? "en-GB" : lang, { style: "long", type: "conjunction" }).format(shown);
}

// outageSentences are the card's sentences, in order. While Epiak settles what is not back is not
// said as missing yet.
export function outageSentences(o: Outage, lang: string, t: Translate): Sentence[] {
  const of = (state: string) => o.hosts.filter((h) => h.state === state);
  const [back, out, off] = [of("back"), of("out"), of("off")];
  if (o.settling) return [{ key: "outage.settling", params: { count: o.hosts.length, back: back.length } }];
  const said: Sentence[] = [{ key: "outage.back", params: { count: back.length } }];
  if (out.length > 0) said.push({ key: "outage.out", params: { count: out.length, hosts: names(out, lang, t) } });
  if (off.length > 0) said.push({ key: "outage.off", params: { count: off.length, hosts: names(off, lang, t) } });
  return said;
}

export interface OutageMachine {
  name: string;
  self?: OutageHost; // absent when the machine itself is not among the hosts that went down
  guests: OutageHost[];
}

// byMachine groups the hosts under the machine each runs on, keeping their order.
export function byMachine(o: Outage): OutageMachine[] {
  const out = new Map<string, OutageMachine>();
  for (const h of o.hosts) {
    const name = h.machine ?? h.host;
    const m = out.get(name) ?? { name, guests: [] };
    if (h.machine) m.guests.push(h);
    else m.self = h;
    out.set(name, m);
  }
  return [...out.values()];
}

// whenBack says a host's return: its time, with the day when it is not the outage's; or why there is
// none. A guest that came back with the others says nothing (null): its machine's line says it.
export function whenBack(o: Outage, h: OutageHost, lang: string, tz?: string): Sentence | null {
  if (!h.back_at) return h.state === "off" ? { key: "outage.is_off", params: {} } : { key: o.settling ? "outage.is_coming" : "outage.is_out", params: {} };
  if (h.machine && Date.parse(h.back_at) - Date.parse(o.ended_at) < LATE_MS) return null;
  const day = (iso: string) => new Intl.DateTimeFormat(lang, { day: "2-digit", month: "2-digit", timeZone: tz }).format(new Date(iso));
  const at = hourMinute(h.back_at, lang, tz);
  return day(h.back_at) === day(o.started_at) ? { key: "outage.back_at", params: { at } } : { key: "outage.back_on", params: { day: day(h.back_at), at } };
}

// matchesOutage says whether the Incidents screen's search and severity keep it: it stands in place
// of critical incidents, and is found by its hosts or its title.
export function matchesOutage(o: Outage, search: string, severity: string, title: string): boolean {
  if (severity !== "" && severity !== "critical") return false;
  const q = search.trim().toLowerCase();
  return q === "" || title.toLowerCase().includes(q) || o.hosts.some((h) => h.host.toLowerCase().includes(q));
}

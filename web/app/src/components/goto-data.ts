// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What the go-to list can open, and how a typed text matches it. Kept apart from the component so
// it is tested without a browser.
import type { Overview, OverviewRow } from "../routes/overview-data";

// A screen that lives inside a place, not on the side bar (spec 107): the go-to field still finds it
// by its own name, and says where it is. `title` is the catalog key of its name, `place` that of the
// place's short name, `words` the key of the words that find it.
export interface InPlace {
  key: string;
  to: string;
  title: string;
  place: string;
  admin?: boolean;
}

export const inPlaces: InPlace[] = [
  { key: "containers", to: "/hosts?view=containers", title: "nav.containers", place: "rail.hosts" },
  { key: "statuspages", to: "/charts/status-pages", title: "statuspages.heading", place: "rail.charts", admin: true },
];

// screensInPlaces are those a person may open.
export function screensInPlaces(admin: boolean): InPlace[] {
  return inPlaces.filter((x) => !x.admin || admin);
}

export type GoToKind = "incident" | "host" | "check" | "screen" | "setting";

export interface GoToItem {
  kind: GoToKind;
  name: string;
  to: string;
  detail?: string;
  words?: string; // more words that find it, not shown (a Settings screen's synonyms)
  quiet?: boolean; // found by typing only: the list of an empty field leaves it out
}

const order: Record<GoToKind, number> = { incident: 0, host: 1, check: 2, screen: 3, setting: 4 };

// goToItems lists the open incidents, the hosts and checks with a screen, the screens and, last, the
// screens of Settings (spec 083), each with the words that find it.
export function goToItems(
  o: Overview | undefined,
  screens: { name: string; to: string; detail?: string; words?: string; quiet?: boolean }[],
  href: (r: OverviewRow) => string | null,
  settings: { name: string; to: string; words: string; detail?: string }[] = [],
): GoToItem[] {
  const out: GoToItem[] = [];
  for (const i of o?.incidents ?? []) out.push({ kind: "incident", name: i.title || i.root_name, to: `/incidents/${i.id}`, detail: i.reason });
  for (const r of o?.objects ?? []) {
    const to = href(r);
    if (to && (r.kind === "host" || r.kind === "check")) out.push({ kind: r.kind, name: r.name, to });
  }
  for (const sc of screens) out.push({ kind: "screen", name: sc.name, to: sc.to, detail: sc.detail, words: sc.words, quiet: sc.quiet });
  for (const st of settings) out.push({ kind: "setting", name: st.name, to: st.to, words: st.words, detail: st.detail });
  return out;
}

// aliasOf is the short name a place has in the side bar when it differs from its full name ("SLA" for
// Availability), so a list that uses the full name still tells where the bar says something else.
export function aliasOf(full: string, short: string): string | undefined {
  return fold(full) === fold(short) ? undefined : short;
}

// settingPath is where a Settings screen sits: "Settings › Access".
export function settingPath(root: string, group?: string): string {
  return group ? `${root} › ${group}` : root;
}

const fold = (s: string) => s.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();

// matches keeps the items whose name contains every word typed, accents and case aside. Names that
// start with the text come first, then by kind, then by name. A Settings screen is found by its
// name or by its words. An empty text lists the incidents and the screens of the side bar.
export function matches(items: GoToItem[], text: string): GoToItem[] {
  const words = fold(text).split(/\s+/).filter(Boolean);
  if (words.length === 0) return items.filter((i) => (i.kind === "incident" || i.kind === "screen") && !i.quiet);
  const first = words[0] ?? "";
  return items
    .map((i) => ({ i, n: fold(i.name), all: fold(i.name + " " + (i.words ?? "")) }))
    .filter(({ all }) => words.every((w) => all.includes(w)))
    .sort(
      (a, b) =>
        Number(!a.n.startsWith(first)) - Number(!b.n.startsWith(first)) ||
        order[a.i.kind] - order[b.i.kind] ||
        a.n.localeCompare(b.n),
    )
    .map(({ i }) => i);
}

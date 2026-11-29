// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What the Panels tab works out before it draws (spec 028): which panels are live, what a board
// looks like in miniature, how a chart on a board is told from one on offer, and the reorder.

export type Content = "overview" | "charts" | "charts_alerts";
export const contents: Content[] = ["overview", "charts", "charts_alerts"];
export const BoardLimit = 24; // the server's limit of charts on one board

export interface BoardRow {
  id: number;
  title: string;
  kind: "host" | "query";
  host?: string;
  chart?: string;
  expr?: string;
}

export interface PanelAccess {
  id: number;
  name: string;
  state: "waiting" | "expired" | "claimed" | "revoked";
  content: Content;
  created_by: string;
  created_at: string;
  last_seen_at: string | null;
}

// splitPanels puts the revoked panels apart: they stay in the list for the record, not in the way.
export function splitPanels(all: readonly PanelAccess[]): { live: PanelAccess[]; revoked: PanelAccess[] } {
  return { live: all.filter((p) => p.state !== "revoked"), revoked: all.filter((p) => p.state === "revoked") };
}

// chartKey is what makes two charts the same chart: a host's chart, or a query.
export function chartKey(c: { kind: string; host?: string; chart?: string; expr?: string }): string {
  return c.kind === "host" ? `h:${c.host ?? ""}|${c.chart ?? ""}` : `q:${c.expr ?? ""}`;
}

// shiftId returns ids with the one at index moved by step (-1 up, +1 down); the same list when it
// cannot move.
export function shiftId(ids: readonly number[], index: number, step: -1 | 1): number[] {
  const to = index + step;
  if (index < 0 || index >= ids.length || to < 0 || to >= ids.length) return [...ids];
  const out = [...ids];
  const [x] = out.splice(index, 1);
  out.splice(to, 0, x as number);
  return out;
}

export interface Mini {
  overview: boolean; // the verdict and the incidents on top (or alone)
  tiles: number; // charts drawn
  more: number; // charts on the board that the miniature leaves out
  columns: number;
}

const miniMax = 9;

// miniLayout is the schematic of what a panel shows: an overview strip, a grid of tiles, or both.
export function miniLayout(content: Content, charts: number): Mini {
  const overview = content !== "charts";
  const board = content !== "overview";
  const tiles = board ? Math.min(charts, miniMax) : 0;
  return { overview, tiles, more: board ? charts - tiles : 0, columns: tiles <= 1 ? 1 : tiles <= 4 ? 2 : 3 };
}

export interface Candidate {
  key: string;
  group: "mine" | "host";
  title: string;
  sub: string; // the host, or nothing
  input: { title: string; kind: "host"; host: string; chart: string; period: string } | { title: string; kind: "query"; expr: string; unit: string; period: string };
}

// filterCandidates keeps what matches every word typed, in the title or the host, ignoring case.
export function filterCandidates(all: readonly Candidate[], typed: string): Candidate[] {
  const words = typed.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return [...all];
  return all.filter((c) => {
    const hay = `${c.title} ${c.sub}`.toLowerCase();
    return words.every((w) => hay.includes(w));
  });
}

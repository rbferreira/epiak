// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// A host's charts come from its monitoring package (spec 005, research R8): the server sends each
// chart's id, unit and PromQL with the host filled in; $window is left for the chart, which knows
// its step. The UI keeps only the titles, in its catalogs.
import type { SeriesQuery, Unit } from "./query";

export interface PackageChart {
  id: string;
  group?: string; // the section of the page; none is "overview" (spec 031)
  unit: Unit;
  series: { expr: string; label?: string }[];
}

// toQueries turns a package chart into the chart's queries; a label is a catalog key.
export function toQueries(c: PackageChart): SeriesQuery[] {
  return c.series.map((x) => ({
    expr: x.expr,
    ...(x.label ? { label: "chart.series." + x.label } : {}),
    // A "total" is the capacity the other line is read against, not a measurement of its own.
    // A container's limit is one too.
    ...(x.label === "total" || x.label === "limit" ? { reference: true } : {}),
  }));
}

// The sections of a host page, in the order they are drawn: the packages' `group` names (spec 031).
export const chartGroups = ["overview", "storage", "network", "pressure"] as const;
export type ChartGroup = (typeof chartGroups)[number];

export interface ChartSection {
  group: ChartGroup;
  charts: PackageChart[];
}

// groupCharts lays the charts out in sections, each in the package's order. A chart with no group,
// or one this version does not know, is in the overview; a chart in `empty` (no data for the
// host) is left out, and so is a section left with no chart, so no heading stands over nothing.
export function groupCharts(charts: PackageChart[], empty: ReadonlySet<string> = new Set()): ChartSection[] {
  const sections: ChartSection[] = chartGroups.map((group) => ({ group, charts: [] }));
  for (const c of charts) {
    if (empty.has(c.id)) continue;
    const at = chartGroups.findIndex((g) => g === c.group);
    sections[at < 0 ? 0 : at]?.charts.push(c);
  }
  return sections.filter((x) => x.charts.length > 0);
}

// Every host chart has the same plot height, so the cards of the grid are one size whatever they
// show (spec 026); a long legend scrolls inside its cap instead of growing the card.
export const hostPlotHeight = 120;

// Periods offered on a host page, in seconds (FR-022).
export const periods = [
  { id: "1h", s: 3600 },
  { id: "6h", s: 6 * 3600 },
  { id: "24h", s: 86400 },
  { id: "7d", s: 7 * 86400 },
  { id: "30d", s: 30 * 86400 },
  { id: "1y", s: 365 * 86400 },
  { id: "5y", s: 5 * 365 * 86400 },
] as const;
export type PeriodId = (typeof periods)[number]["id"];

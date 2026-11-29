// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Chart } from "../charts/Chart";
import { periods } from "../charts/host";
import { format, legendOf, queryInstant, type SeriesQuery, type Unit } from "../charts/query";
import { formatTime } from "../components/Time";
import { useLive } from "../api/live";
import s from "./PanelBoard.module.css";
import wall from "./Panel.module.css";

// BoardChart is a chart of a panel's board as the server sends it: its queries written out.
export interface BoardChart {
  id: number;
  title: string;
  unit: Unit;
  period: string;
  queries: SeriesQuery[];
}

export interface BoardAnswer {
  content: "overview" | "charts" | "charts_alerts";
  charts: BoardChart[];
}

// The window an instant query uses for "$window": the shortest the charts use.
const nowWindow = "300s";

export interface Reading {
  label: string;
  value: number;
}

// readings turns the instant answers of a chart's queries into at most four numbers to show large:
// a series named by its catalog label, or by what tells the series of one query apart.
export function readings(answers: { label?: string; samples: { metric: Record<string, string>; value: number }[] }[], name: (key: string) => string, max = 4): Reading[] {
  const out: Reading[] = [];
  for (const a of answers) {
    const names = legendOf(a.samples.map((x) => x.metric));
    a.samples.forEach((x, i) => out.push({ label: a.label ? name(a.label) : (names[i] ?? ""), value: x.value }));
  }
  return out.slice(0, max);
}

// Values are a chart's current numbers, large and always shown: nobody hovers a wall.
function Values({ chart }: { chart: BoardChart }) {
  const { t, i18n } = useTranslation();
  const exprs = chart.queries.map((x) => x.expr).join("|");
  const q = useQuery({
    queryKey: ["panel-now", chart.id, exprs],
    queryFn: async ({ signal }) =>
      Promise.all(
        chart.queries.map(async (x) => ({
          label: x.label,
          samples: await queryInstant(x.expr.replaceAll("$window", nowWindow), signal).catch(() => []),
        })),
      ),
    refetchInterval: 60_000,
    staleTime: 30_000,
  });
  const rows = readings(q.data ?? [], (k) => t(k));
  if (rows.length === 0) return <p className={s.empty}>{q.isPending ? t("common.loading") : t("chart.no_data")}</p>;
  return (
    <dl className={s.values}>
      {rows.map((r, i) => (
        <div key={r.label + i} className={s.value}>
          <dt>{r.label}</dt>
          <dd>{format(r.value, chart.unit, i18n.language)}</dd>
        </div>
      ))}
    </dl>
  );
}

// ChartGrid is the board: a tile per chart, its title, its numbers and the chart.
export function ChartGrid({ charts }: { charts: BoardChart[] }) {
  const { t } = useTranslation();
  if (charts.length === 0) return <p className={s.empty}>{t("panel.board_empty")}</p>;
  return (
    <ul className={s.grid}>
      {charts.map((c) => (
        <li key={c.id} className={s.tile}>
          <h2 className={s.title} title={c.title}>
            {c.title}
          </h2>
          <Values chart={c} />
          <Chart title={c.title} queries={c.queries} unit={c.unit} periodS={periods.find((p) => p.id === c.period)?.s ?? 86400} height={200} />
        </li>
      ))}
    </ul>
  );
}

// ChartsWall is a panel that shows charts and nothing of the overview: a thin band with whether it
// is live, and the board.
export function ChartsWall({ charts, updatedAt }: { charts: BoardChart[]; updatedAt: number }) {
  const { t, i18n } = useTranslation();
  const live = useLive() === "live";
  return (
    <main className={wall.wall} data-ok="">
      <header className={wall.top}>
        <p className={live ? wall.fresh : wall.stale} role="status">
          {live ? t("live.live") : t("panel.not_live", { time: updatedAt ? formatTime(new Date(updatedAt).toISOString(), i18n.language) : "–" })}
        </p>
      </header>
      <ChartGrid charts={charts} />
    </main>
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useId, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { legendOf } from "../charts/query";
import {
  exploreHref,
  fetchCatalog,
  fetchNow,
  fetchSparks,
  fewSeries,
  filterFamilies,
  formatValue,
  groupMetrics,
  isCounter,
  perStep,
  seriesLimit,
  sparkPath,
  type Sample,
} from "./host-all-metrics";
import s from "./HostMetricsAll.module.css";

const sparkW = 96;
const sparkH = 22;

function byName(samples: Sample[] | undefined): Map<string, Sample[]> {
  const out = new Map<string, Sample[]>();
  for (const x of samples ?? []) {
    const name = x.labels.__name__ ?? "";
    out.set(name, [...(out.get(name) ?? []), x]);
  }
  return out;
}

// HostMetricsAll lists every metric the host has (spec 031), by family: the number of series, the
// current value when there are few, a sparkline of the last hour and a link to Explore.
export function HostMetricsAll({ host }: { host: string }) {
  const { t, i18n } = useTranslation();
  const [text, setText] = useState("");
  const searchId = useId();
  const catalog = useQuery({ queryKey: ["host", host, "all-metrics"], queryFn: ({ signal }) => fetchCatalog(host, signal), staleTime: 30_000, refetchInterval: 60_000 });
  const now = useQuery({ queryKey: ["host", host, "all-metrics", "now"], queryFn: ({ signal }) => fetchNow(host, signal), staleTime: 30_000, refetchInterval: 60_000, retry: 0 });
  const sparks = useQuery({ queryKey: ["host", host, "all-metrics", "sparks"], queryFn: ({ signal }) => fetchSparks(host, signal), staleTime: 30_000, refetchInterval: 60_000, retry: 0 });
  const families = useMemo(() => groupMetrics(catalog.data ?? []), [catalog.data]);
  const shown = useMemo(() => filterFamilies(families, text), [families, text]);
  const values = useMemo(() => byName(now.data), [now.data]);
  const lines = useMemo(() => byName(sparks.data), [sparks.data]);

  if (catalog.isPending) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  if (catalog.isError) return <p className={s.muted}>{t("host.all_error")}</p>;
  const metrics = families.reduce((n, f) => n + f.rows.length, 0);
  const series = families.reduce((n, f) => n + f.series, 0);
  if (metrics === 0) return <p className={s.muted}>{t("host.no_metrics")}</p>;

  return (
    <div className={s.view}>
      <div className={s.bar}>
        <p className={s.summary}>
          {t("host.all_n_metrics", { count: metrics })} · {t("host.all_n_series", { count: series })}
        </p>
        <label htmlFor={searchId} className="visually-hidden">
          {t("host.all_search")}
        </label>
        <input id={searchId} type="search" className={s.search} value={text} placeholder={t("host.all_search")} onChange={(e) => setText(e.target.value)} />
      </div>
      <p className={s.hint}>{t("host.all_hint")}</p>
      {catalog.data && catalog.data.length >= seriesLimit && <p className={s.hint}>{t("host.all_truncated", { count: seriesLimit })}</p>}
      {shown.length === 0 && <p className={s.muted}>{t("host.all_no_match")}</p>}
      {shown.map((f) => (
        <details key={f.family} className={s.family} open={text.trim() !== "" || undefined}>
          <summary>
            <span className={s.familyName}>{f.family}</span>
            <span className={s.muted}>
              {t("host.all_n_metrics", { count: f.rows.length })} · {t("host.all_n_series", { count: f.series })}
            </span>
          </summary>
          <ul className={s.rows}>
            {f.rows.map((r) => {
              const few = r.series <= fewSeries;
              const cur = few ? (values.get(r.name) ?? []) : [];
              const names = legendOf(cur.map((x) => x.labels));
              const lns = few ? (lines.get(r.name) ?? []) : [];
              return (
                <li key={r.name}>
                  <Link to={exploreHref(host, r.name)} className={s.name} title={t("host.all_open", { name: r.name })}>
                    {r.name}
                  </Link>
                  <span className={s.count}>{r.series}</span>
                  <span className={s.value} title={cur.map((x, i) => `${names[i]}: ${formatValue(x.value ?? 0, i18n.language)}`).join("\n")}>
                    {cur.length === 0
                      ? "–"
                      : cur.length === 1
                        ? formatValue(cur[0]?.value ?? 0, i18n.language)
                        : cur.map((x, i) => `${names[i]} ${formatValue(x.value ?? 0, i18n.language)}`).join(" · ")}
                  </span>
                  <svg className={s.spark} width={sparkW} height={sparkH} viewBox={`0 0 ${sparkW} ${sparkH}`} role="img" aria-label={t("host.all_spark", { name: r.name })}>
                    {lns.map((x, i) => (
                      <path key={i} d={sparkPath(isCounter(r.name) ? perStep(x.points ?? []) : (x.points ?? []), sparkW, sparkH - 2)} transform="translate(0 1)" stroke={`var(--s${(i % 6) + 1})`} />
                    ))}
                  </svg>
                </li>
              );
            })}
          </ul>
        </details>
      ))}
    </div>
  );
}

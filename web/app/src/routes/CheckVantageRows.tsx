// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// A check that runs from more than the server (spec 092, FR-031): the state the rule makes of
// them, and a row per vantage with its own state, response time and strip of recent results.
import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { serverNow } from "../api/clock";
import { refetchEvery, useLive } from "../api/live";
import { queryRange } from "../charts/query";
import { Heartbeat } from "../components/Heartbeat";
import { StateBadge } from "../components/Status";
import { Since } from "../components/Time";
import { useNow } from "../components/useNow";
import h from "./Host.module.css";
import s from "./CheckVantageRows.module.css";
import { beatsOf, combinedOf, hostOfVantage, latencyQuery, rowsFor, seriesFor, stripQuery, stripWindow, type Rule, type VantageStatus } from "./checkVantagesModel";

interface Props {
  id: number;
  name: string;
  host?: string;
  vantages?: string[];
  rule?: Rule;
  status?: VantageStatus[];
  periodS: number;
}

export function CheckVantageRows({ id, name, host, vantages, rule, status, periodS }: Props) {
  const { t, i18n } = useTranslation();
  const now = useNow();
  const every = refetchEvery(useLive());
  const rows = useMemo(() => rowsFor(vantages, status), [vantages, status]);
  // One request for every vantage: the strip of each is a series of the same query.
  const strips = useQuery({
    queryKey: ["check", String(id), "vantage-strips", periodS],
    queryFn: async ({ signal }) => {
      const w = stripWindow(serverNow() / 1000, periodS);
      const [up, latency] = await Promise.all([
        queryRange(stripQuery(name, host ?? ""), w.start, w.end, w.step, signal),
        queryRange(latencyQuery(name, host ?? ""), w.start, w.end, w.step, signal),
      ]);
      return { up, latency };
    },
    refetchInterval: every,
  });
  const c = combinedOf(rule, rows);
  const number = useMemo(() => new Intl.NumberFormat(i18n.language, { maximumFractionDigits: 1 }), [i18n.language]);

  return (
    <section aria-labelledby="vantages" className={s.section}>
      <h2 id="vantages" className={h.heading}>
        {t("vantage.section")}
      </h2>
      <p className={s.combined}>
        <strong>{c.known === 0 ? t("vantage.combined_none") : t("vantage.combined_" + c.rule, { down: c.down, known: c.known })}</strong>
        {c.unknown > 0 && c.known > 0 && ` · ${t("vantage.unknown_count", { n: c.unknown })}`}
      </p>
      <ul className={s.list}>
        {rows.map((r) => {
          const agent = hostOfVantage(r.vantage);
          const label = agent ?? t("vantage.server");
          const beats = strips.data
            ? beatsOf(strips.data.up.x, seriesFor(strips.data.up.series, r.vantage), seriesFor(strips.data.latency.series, r.vantage))
            : undefined;
          const reason = r.state === "unknown" && !r.last_error ? t("vantage.no_result") : r.last_error;
          return (
            <li key={r.vantage} className={s.row} data-state={r.state}>
              <span className={s.name}>{agent ? <Link to={`/hosts/${encodeURIComponent(agent)}`}>{label}</Link> : label}</span>
              <span className={s.state}>
                <StateBadge state={r.state} label={r.state === "unknown" ? t("vantage.state_unknown") : undefined} />
              </span>
              <span className={s.latency} aria-label={t("vantage.latency_label")}>
                {r.latency_ms === null ? "–" : <>{number.format(r.latency_ms)}<small>{t("vantage.ms")}</small></>}
              </span>
              <span className={s.strip}>
                <Heartbeat beats={beats} name={label} />
              </span>
              <p className={s.detail}>
                {r.last_result_at ? <Since iso={r.last_result_at} now={now} /> : null}
                {r.last_result_at && reason ? " · " : null}
                {reason}
              </p>
            </li>
          );
        })}
      </ul>
      <p className={s.muted}>{t("vantage.strip_explain")}</p>
    </section>
  );
}

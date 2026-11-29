// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Chart } from "../charts/Chart";
import c from "../charts/Chart.module.css";
import { periods } from "../charts/host";
import { Gauge } from "../components/Gauge";
import { busiest, cpuOf, fleet, level, limits, type HostMetrics } from "./host-metrics";
import s from "./Overview.module.css";

// The periods the overview's chart offers, as in the sketch: an hour to a year.
const ranges = periods.filter((p) => ["1h", "24h", "7d", "30d", "1y"].includes(p.id));

// Fleet summarizes the hosts that send metrics (spec 007, US2): gauges, then the CPU of the busiest
// hosts over 24 hours with each one's numbers. The Proxmox gauges replace these with spec 005.
export default function Fleet({ metrics, hosts }: { metrics: Map<string, HostMetrics>; hosts: number }) {
  const { t } = useTranslation();
  const f = useMemo(() => fleet(metrics), [metrics]);
  const top = useMemo(() => busiest(metrics, 5), [metrics]);
  const [range, setRange] = useState<string>("24h");
  const periodS = ranges.find((p) => p.id === range)?.s ?? 86400;
  const r = Math.round;
  const pct = (v: number) => (
    <>
      {r(v)}
      <small>%</small>
    </>
  );

  return (
    <>
      <section className={s.panel} aria-labelledby="fleet-title">
        <div className={s.head}>
          <h2 id="fleet-title">{t("fleet.title")}</h2>
          <span className={s.hint}>{t("fleet.summary", { count: f.hosts, total: hosts })}</span>
        </div>
        <div className={s.gauges}>
          {f.cpu && (
            <Gauge value={f.cpu.avg} limit={limits.cpu.warn} hot={level("cpu", f.cpu.topValue) !== "ok"} center={pct(f.cpu.avg)} label={t("fleet.cpu")}>
              <span className={s.gaugeMain}>{t("fleet.average")}</span>
              <span>{t("fleet.highest", { host: f.cpu.top, value: r(f.cpu.topValue) })}</span>
            </Gauge>
          )}
          {f.memory && (
            <Gauge
              value={f.memory.avg}
              limit={limits.memory.warn}
              hot={level("memory", f.memory.topValue) !== "ok"}
              center={pct(f.memory.avg)}
              label={t("fleet.memory")}
            >
              <span className={s.gaugeMain}>{t("fleet.average")}</span>
              <span>{t("fleet.highest", { host: f.memory.top, value: r(f.memory.topValue) })}</span>
            </Gauge>
          )}
          {f.disk && (
            <Gauge value={f.disk.topValue} limit={limits.disk.warn} hot={level("disk", f.disk.topValue) !== "ok"} center={pct(f.disk.topValue)} label={t("fleet.disk")}>
              <span className={s.gaugeMain}>{f.disk.top}</span>
              <span>{f.disk.mount}</span>
            </Gauge>
          )}
          <Gauge
            value={hosts ? (f.hosts / hosts) * 100 : 0}
            center={
              <>
                {f.hosts}
                <small>/{hosts}</small>
              </>
            }
            label={t("fleet.reporting")}
          >
            <span className={s.gaugeMain}>{t("fleet.reporting_hosts", { count: f.hosts })}</span>
            <span>{t("fleet.reporting_rest", { count: hosts - f.hosts })}</span>
          </Gauge>
        </div>
      </section>
      {top.length > 0 && (
        <Chart
          title={t("fleet.cpu_chart", { count: top.length })}
          queries={[{ expr: cpuOf(top) }]}
          unit="percent"
          periodS={periodS}
          height={150}
          table
          nameHref={(host) => `/hosts/${encodeURIComponent(host)}`}
          limit={limits.cpu.warn}
          actions={
            <div className={c.ranges} role="group" aria-label={t("host.period")}>
              {ranges.map((p) => (
                <button key={p.id} type="button" aria-pressed={p.id === range} onClick={() => setRange(p.id)}>
                  {t("period." + p.id)}
                </button>
              ))}
            </div>
          }
        />
      )}
    </>
  );
}

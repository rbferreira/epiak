// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Menu from "@radix-ui/react-dropdown-menu";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import { ApiError, get } from "../api/client";
import { serverNow } from "../api/clock";
import { Empty } from "../components/Empty";
import fold from "../components/FoldRun.module.css";
import { Heartbeat, useHeartbeats } from "../components/Heartbeat";
import { LabelChip } from "../components/LabelChip";
import { Mark } from "../components/Mark";
import { bounds, RangePicker, type Range, type RangePreset } from "../components/RangePicker";
import sw from "../components/Switch.module.css";
import { formatTime, useTimeZone } from "../components/Time";
import { When } from "../components/When";
import {
  AWAY_SHOWN_S,
  awayInPeriod,
  choiceBase,
  chosenIn,
  csv,
  downAbsences,
  duration,
  outageCount,
  type Absence,
  foldAvailabilityRuns,
  groupRows,
  isDownNow,
  openRule,
  labelKeys,
  labelled,
  readLabels,
  reportCache,
  reportObjects,
  runGate,
  withLabels,
  type AvailabilityRow,
  type LabelKey,
  type Report,
} from "./availability-data";
import { forObject } from "./heartbeatModel";
import { type Overview, type OverviewRow } from "./overview-data";
import s from "./Availability.module.css";

const presets: RangePreset[] = ["1d", "7d", "30d", "90d", "this_month", "last_month"];

// pool runs fn over items at most n at a time: 500 hosts are 500 requests, not 500 at once.
async function pool<T, R>(items: T[], n: number, fn: (x: T) => Promise<R>): Promise<R[]> {
  const out: R[] = new Array(items.length);
  let next = 0;
  await Promise.all(
    Array.from({ length: Math.min(n, items.length) }, async () => {
      while (next < items.length) {
        const i = next++;
        out[i] = await fn(items[i] as T);
      }
    }),
  );
  return out;
}

// worstFirst orders the rows by availability, lowest first; no data goes last.
function worstFirst(a: AvailabilityRow, b: AvailabilityRow): number {
  const pa = a.report?.availability_percent ?? 101;
  const pb = b.report?.availability_percent ?? 101;
  return pa - pb || a.name.localeCompare(b.name);
}

const pct = (v: number, lang: string) => new Intl.NumberFormat(lang, { maximumFractionDigits: 3 }).format(v) + "%";
const day = (d: Date, lang: string, timeZone?: string) => new Intl.DateTimeFormat(lang, { day: "2-digit", month: "2-digit", year: "numeric", timeZone }).format(d);

// Dur writes a duration with its units small and close to the numbers: 1d 13h.
export function Dur({ seconds }: { seconds: number }) {
  if (seconds < 30) return <span className={s.zero}>—</span>;
  const parts = duration(seconds).split(" ");
  return (
    <span className={s.dur}>
      {parts.map((p, i) =>
        i % 2 === 0 ? (
          <span key={i}>{p}</span>
        ) : (
          <small key={i}>
            {p}
            {i < parts.length - 1 ? " " : ""}
          </small>
        ),
      )}
    </span>
  );
}

// Availability is the report of US6: the API's figures for a period and a set of objects,
// maintenance excluded unless asked, as a CSV or a printed PDF. One bar of tools sets what it
// covers, and the report follows every change: a summary in numbers, then each object, worst
// first, with its outages placed on the period.
export default function Availability() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const objects = useQuery({ queryKey: ["overview"], queryFn: () => get<Overview>("/overview") });
  // The last results of every check, for the strip under each name (spec 083).
  const beats = useHeartbeats();
  const [range, setRange] = useState<Range>({ preset: "30d" });
  const [chosen, setChosen] = useState<Set<string> | null>(null);
  const [withMaintenance, setWithMaintenance] = useState(false);
  const [rows, setRows] = useState<AvailabilityRow[] | null>(null);
  const [span, setSpan] = useState<[Date, Date] | null>(null);
  const [busy, setBusy] = useState(false);
  // The labels chosen live in the URL (spec 023), so a report by label can be bookmarked.
  const [params, setParams] = useSearchParams();
  const labels = useMemo(() => readLabels(params), [params]);
  const setLabels = (next: string[]) => setParams(withLabels(params, next), { replace: true });

  const all = useMemo(
    () => (objects.data?.objects ?? []).filter((o) => o.kind !== "target").sort((a, b) => a.name.localeCompare(b.name)),
    [objects.data],
  );
  const hosts = useMemo(() => all.filter((o) => o.kind === "host"), [all]);
  // Every host, until someone chooses: the report is never empty on opening, whatever the size
  // (the requests go four at a time, and a new choice cancels the ones in flight).
  const everyHost = useMemo(() => new Set(hosts.map((h) => h.key)), [hosts]);
  const keys = useMemo(() => labelKeys(hosts), [hosts]);
  const base = useMemo(() => choiceBase(labels, chosen, everyHost), [labels, chosen, everyHost]);
  const covered = useMemo(() => new Set(labelled(hosts, labels).map((h) => h.key)), [hosts, labels]);
  const picked = useMemo(() => reportObjects(hosts, labels, base), [hosts, labels, base]);

  // Only the latest run delivers: an older one that finishes last must not replace the table of
  // the choices on screen.
  const gate = useRef(runGate());
  useEffect(() => {
    const g = gate.current;
    return () => g.cancel();
  }, []);
  // Hosts the API refused for lacking a host check: not asked again while the page is open, unless
  // the overview now says they have one.
  const noHostCheck = useRef(new Set<string>());
  // The rows already answered for this window: a tick of a checkbox asks only for the new objects.
  const answered = useRef(reportCache());

  const run = async () => {
    const job = gate.current.begin();
    const [from, to] = answered.current.window([JSON.stringify(range), withMaintenance, tz ?? ""].join("|"), () => bounds(range, serverNow(), tz));
    const list = all.filter((o) => picked.has(o.key));
    if (list.length === 0) {
      setRows(null);
      setBusy(false);
      return;
    }
    setBusy(true);
    try {
      const result = await pool(list, 4, async (o): Promise<AvailabilityRow> => {
        const row = { key: o.key, name: o.name, kind: o.kind };
        const known = answered.current.get(o.key);
        if (known) return known;
        // The overview already says which hosts have no host check (spec 038): no call to be refused.
        if (o.has_host_check === false || (o.has_host_check !== true && noHostCheck.current.has(o.key))) return { ...row, noHostCheck: true };
        const q = new URLSearchParams({ from: from.toISOString(), to: to.toISOString(), include_maintenance: String(withMaintenance) });
        if (o.kind === "host") q.set("host", o.name);
        else q.set("check", o.key.slice("check:".length));
        try {
          const answer = { ...row, report: await get<Report>("/availability?" + q, { signal: job.signal }) };
          if (job.current()) answered.current.set(o.key, answer);
          return answer;
        } catch (e) {
          if (e instanceof ApiError && e.code === "host_without_check") {
            noHostCheck.current.add(o.key);
            return { ...row, noHostCheck: true };
          }
          return { ...row, error: (e as Error).message };
        }
      });
      if (!job.current()) return;
      setRows(result.sort(worstFirst));
      setSpan([from, to]);
    } finally {
      if (job.current()) setBusy(false);
    }
  };

  // The report follows every choice; the latest run is kept in a ref so the effect needs no other
  // dependency, and a quick series of clicks runs it once.
  const latest = useRef(run);
  useEffect(() => {
    latest.current = run;
  });
  const key = [JSON.stringify(range), withMaintenance, [...picked].sort().join(","), tz ?? ""].join("|");
  useEffect(() => {
    if (!objects.isSuccess) return;
    const id = setTimeout(() => void latest.current(), 250);
    return () => clearTimeout(id);
  }, [objects.isSuccess, key]);

  const download = () => {
    const ok = (rows ?? []).filter((r) => r.report) as { name: string; kind: string; report: Report }[];
    const url = URL.createObjectURL(new Blob([csv(ok)], { type: "text/csv" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = `epiak-availability-${span ? new Intl.DateTimeFormat("en-CA", { timeZone: tz }).format(span[0]) : "report"}.csv`;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  };

  const done = (rows ?? []).filter((r) => r.report && r.report.availability_percent !== null);
  const stateByKey = useMemo(() => new Map(all.map((o) => [o.key, o.state])), [all]);
  const severityOf = useMemo(() => new Map((objects.data?.incidents ?? []).map((i) => [i.id, i.severity])), [objects.data]);
  const anyDownNow = (rows ?? []).some((r) => isDownNow(stateByKey.get(r.key), r.report));
  const avg = done.length ? done.reduce((a, r) => a + (r.report?.availability_percent ?? 0), 0) / done.length : null;
  const worst = done[0];
  const downS = done.reduce((a, r) => a + (r.report?.down_s ?? 0), 0);
  const outages = done.reduce((a, r) => a + outageCount(r.report), 0);
  // Spec 111: the time Epiak itself was away in the period, said once for the whole page.
  const away = rows && span ? awayInPeriod(rows.map((r) => r.report), span[0], span[1]) : null;

  const renderRow = (r: AvailabilityRow, rangeSpan: [Date, Date]) => {
    const p = r.report?.availability_percent;
    return (
      <tr key={r.key} className={s.row} data-rule={openRule(stateByKey.get(r.key), r.report, severityOf)}>
        <th scope="row">
          <Link className={s.name} to={r.kind === "host" ? `/hosts/${encodeURIComponent(r.name)}` : `/checks/${r.key.slice(6)}`}>
            {r.name}
          </Link>
          {(r.report?.away_s ?? 0) >= AWAY_SHOWN_S && r.report && <NotMeasured report={r.report} from={rangeSpan[0]} to={rangeSpan[1]} />}
          {beats.data && (
            <span className={s.beats}>
              <Heartbeat beats={forObject(beats.data, r.key)} name={r.name} />
            </span>
          )}
        </th>
        {r.report ? (
          <>
            <td className={`${s.r} ${s.cPct}`}>
              <span className={s.pct}>{p == null ? t("availability.no_data") : pct(p, i18n.language)}</span>
            </td>
            <td className={s.cStrip}>
              <Strip from={rangeSpan[0]} to={rangeSpan[1]} incidents={r.report.incidents} wentOff={downAbsences(r.report)} lang={i18n.language} tz={tz} />
            </td>
            <td className={`${s.r} ${s.cDown}`} data-label={t("availability.col.down")}>
              <span className={s.num}>
                <Dur seconds={r.report.down_s} />
              </span>
              <span className={s.sub}>
                {outageCount(r.report) === 0 && r.report.down_s >= 30
                  ? t("availability.under_confirmation")
                  : t("availability.outages_n", { count: outageCount(r.report) })}
              </span>
            </td>
            <td className={`${s.r} ${s.cMaint}`} data-label={t("availability.col.maintenance")}>
              <span className={s.num}>
                <Dur seconds={r.report.maintenance_s} />
              </span>
            </td>
          </>
        ) : r.noHostCheck ? (
          <td colSpan={4} className={`${s.noCheck} ${s.cNote}`}>
            — <span>{t("availability.no_host_check")}</span>
          </td>
        ) : (
          <td colSpan={4} className={`${s.error} ${s.cNote}`}>
            {r.error}
          </td>
        )}
      </tr>
    );
  };

  return (
    <section className={s.page}>
      <div className={s.top}>
        <h1>{t("availability.title")}</h1>
        <p className={s.lead}>{t("availability.lead")}</p>
      </div>

      <div className={s.toolbar} role="group" aria-label={t("availability.choices")}>
        <div className={s.group}>
          <span className={s.groupName}>{t("availability.period")}</span>
          <RangePicker value={range} onChange={setRange} presets={presets} />
          <label className={s.check}>
            <input type="checkbox" className={sw.switch} checked={withMaintenance} onChange={(e) => setWithMaintenance(e.target.checked)} />
            {t("availability.with_maintenance")}
          </label>
        </div>
        <span className={s.spacer} />
        {busy && <span className={s.hint} data-motion="wait">{t("common.loading")}</span>}
        <Menu.Root>
          <Menu.Trigger className={s.secondary} disabled={!rows?.length}>
            {t("availability.download")} ▾
          </Menu.Trigger>
          <Menu.Portal>
            <Menu.Content className={s.menu} align="end" sideOffset={6}>
              <Menu.Item className={s.menuItem} onSelect={download}>
                <b>{t("availability.format_csv")}</b>
                <span>{t("availability.csv_explain")}</span>
              </Menu.Item>
              <Menu.Item className={s.menuItem} onSelect={() => window.print()}>
                <b>{t("availability.format_pdf")}</b>
                <span>{t("availability.pdf_explain")}</span>
              </Menu.Item>
            </Menu.Content>
          </Menu.Portal>
        </Menu.Root>
      </div>

      <div className={s.toolbar} role="group" aria-label={t("availability.covers")}>
        <div className={s.group}>
          <span className={s.groupName}>{t("availability.covers")}</span>
          <ObjectPicker all={all} hosts={hosts} picked={picked} base={base} covered={covered} onChoice={setChosen} onLabels={setLabels} />
          {keys.map((k) => (
            <LabelFilter key={k.key} group={k} labels={labels} onLabels={setLabels} />
          ))}
        </div>
        {labels.length > 0 && (
          <div className={s.chips}>
            {labels.map((l) => {
              const i = l.indexOf("=");
              return (
                <span key={l} className={s.chosenLabel}>
                  <LabelChip name={l.slice(0, i)} value={l.slice(i + 1)} withKey />
                  <button type="button" className={s.unlabel} aria-label={t("availability.label_remove", { label: l })} title={t("availability.label_remove", { label: l })} onClick={() => setLabels(labels.filter((x) => x !== l))}>
                    ×
                  </button>
                </span>
              );
            })}
            <button type="button" className={s.linkButton} onClick={() => setLabels([])}>
              {t("availability.labels_clear")}
            </button>
          </div>
        )}
        <span className={s.spacer} />
        <span className={s.hint}>{labels.length > 0 ? t("availability.labels_hint") : keys.length > 0 ? t("availability.labels_none") : ""}</span>
      </div>

      {objects.isPending ? (
        <p className={s.hint} role="status">
          {t("common.loading")}
        </p>
      ) : objects.isError && !objects.data ? (
        <p className={s.error} role="alert">
          {t("common.load_failed")}
        </p>
      ) : picked.size === 0 ? (
        <Empty>{t("availability.none_chosen")}</Empty>
      ) : (
        rows &&
        span && (
          <>
            <section className={s.cover} aria-label={t("availability.title")}>
              <p className={s.coverTitle}>{t("availability.title")}</p>
              <p className={s.coverPeriod}>
                {t("availability.period")}: {day(span[0], i18n.language, tz)} → {day(span[1], i18n.language, tz)}
              </p>
              {labels.length > 0 && <p className={s.coverLine}>{t("availability.label_print", { labels: labels.join(", ") })}</p>}
              <p className={s.coverLine}>{t("availability.print_generated", { date: day(new Date(), i18n.language, tz) })}</p>
              <p className={s.coverHead}>{t("availability.objects_n", { count: rows.length })}</p>
              <ul className={s.coverList}>
                {rows.map((r) => (
                  <li key={r.key}>{r.name}</li>
                ))}
              </ul>
            </section>
            {away && away.stretches.length > 0 && (
              <details className={s.away} data-testid="away-line">
                <summary>
                  <span className={s.awayText}>
                    {t("availability.away_head", { count: away.stretches.length, duration: duration(away.seconds) })}
                  </span>{" "}
                  <span className={s.hint}>{t("availability.away_see")}</span>
                </summary>
                <AbsenceList absences={away.stretches} from={span[0]} to={span[1]} />
              </details>
            )}
            <section className={s.counters} aria-label={t("availability.summary")}>
              <div className={s.counter}>
                <span className={s.label}>{t("availability.avg")}</span>
                <span className={s.big}>{avg === null ? "—" : pct(avg, i18n.language)}</span>
                <span className={s.ctx}>{t("availability.objects_n", { count: done.length })}</span>
              </div>
              <div className={s.counter}>
                <span className={s.label}>{t("availability.worst")}</span>
                <span className={s.big}>{worst?.report?.availability_percent == null ? "—" : pct(worst.report.availability_percent, i18n.language)}</span>
                <span className={s.ctx}>{worst?.name ?? ""}</span>
              </div>
              <div className={s.counter} data-bad={anyDownNow ? "" : undefined}>
                <span className={s.label}>{t("availability.col.down")}</span>
                <span className={s.big}>
                  <Dur seconds={downS} />
                </span>
                <span className={s.ctx}>{t("availability.summed")}</span>
              </div>
              <div className={s.counter} data-bad={anyDownNow ? "" : undefined}>
                <span className={s.label}>{t("availability.col.outages")}</span>
                <span className={outages === 0 ? `${s.big} ${s.zero}` : s.big}>{outages}</span>
                <span className={s.ctx}>
                  {day(span[0], i18n.language, tz)} → {day(span[1], i18n.language, tz)}
                </span>
              </div>
            </section>

            <section className={s.panel} aria-labelledby="report">
              <div className={s.head}>
                <h2 id="report">{t("availability.report")}</h2>
                <span className={s.hint}>{t("availability.order")}</span>
              </div>
              <div className={s.tableWrap}>
                <table className={s.table}>
                  <thead>
                    <tr>
                      <th scope="col">{t("availability.col.object")}</th>
                      <th scope="col" className={s.r}>
                        {t("availability.col.percent")}
                      </th>
                      <th scope="col">{t("availability.col.when")}</th>
                      <th scope="col" className={s.r}>
                        {t("availability.col.down")}
                      </th>
                      <th scope="col" className={s.r}>
                        {t("availability.col.maintenance")}
                      </th>
                    </tr>
                  </thead>
                  {groupRows(rows).map((g) => {
                    const items = foldAvailabilityRuns(g.rows);
                    return (
                      <tbody key={g.kind}>
                        <tr className={s.groupHead}>
                          <th colSpan={5} scope="rowgroup">
                            {t("availability.group." + g.kind, { defaultValue: g.kind })} <span className={s.groupCount}>{g.rows.length}</span>
                          </th>
                        </tr>
                        {items.map((item) => {
                          if (item.kind === "row") return renderRow(item.row, span);
                          const runTitle =
                            item.fold === "no_host_check"
                              ? t("availability.run_no_host_check", { count: item.rows.length })
                              : item.fold === "no_outage_unmeasured"
                                ? t(g.kind === "host" ? "availability.run_unmeasured_host" : "availability.run_unmeasured_check", { count: item.rows.length })
                                : t(g.kind === "host" ? "availability.run_no_outage_host" : "availability.run_no_outage_check", { count: item.rows.length });
                          return (
                            <tr key={item.key} className={fold.row}>
                              <td colSpan={5}>
                                <details className={fold.details}>
                                  <summary>
                                    <span className={fold.left}>
                                      <span className={fold.chev} aria-hidden="true">▸</span>
                                      <span className={fold.title}>{runTitle}</span>
                                    </span>
                                    {item.fold === "no_outage" && <span className={fold.meta}>{pct(100, i18n.language)}</span>}
                                  </summary>
                                  <table className={`${s.table} ${fold.inner}`} aria-label={runTitle}>
                                    <tbody>{item.rows.map((r) => renderRow(r, span))}</tbody>
                                  </table>
                                </details>
                              </td>
                            </tr>
                          );
                        })}
                      </tbody>
                    );
                  })}
                </table>
              </div>
            </section>

            {/* Print only (spec 054): each object's outages, worst first, after the table. */}
            <section className={s.printOutages} aria-label={t("availability.print_outages")}>
              <h2 className={s.printHeading}>{t("availability.print_outages")}</h2>
              {rows
                .filter((r) => r.report)
                .map((r) => {
                  const rep = r.report as Report;
                  return (
                    <section key={r.key} className={s.printObject}>
                      <h3 className={s.printName}>
                        {r.name} <span className={s.kind}>{t("availability.kind." + r.kind)}</span>
                        <span className={s.printPct}>{rep.availability_percent == null ? t("availability.no_data") : pct(rep.availability_percent, i18n.language)}</span>
                      </h3>
                      {(rep.away_s ?? 0) >= AWAY_SHOWN_S && <p className={s.printNone}>{t("availability.away_mark", { duration: duration(rep.away_s ?? 0) })}</p>}
                      {outageCount(rep) === 0 ? (
                        <p className={s.printNone}>{t("availability.print_none")}</p>
                      ) : (
                        <table className={s.printTable}>
                          <thead>
                            <tr>
                              <th scope="col">{t("availability.col.start")}</th>
                              <th scope="col">{t("availability.col.end")}</th>
                              <th scope="col">{t("availability.col.length")}</th>
                              <th scope="col">{t("availability.col.reason")}</th>
                            </tr>
                          </thead>
                          <tbody>
                            {rep.incidents.map((i) => {
                              const a = span[0].getTime();
                              const b = span[1].getTime();
                              const start = Math.max(a, Date.parse(i.opened_at));
                              const end = Math.min(b, i.resolved_at ? Date.parse(i.resolved_at) : b);
                              return (
                                <tr key={i.id}>
                                  <td>{formatTime(i.opened_at, i18n.language, tz)}</td>
                                  <td>{i.resolved_at ? formatTime(i.resolved_at, i18n.language, tz) : t("availability.print_open")}</td>
                                  <td>{duration(Math.max(0, (end - start) / 1000))}</td>
                                  <td>{i.reason}</td>
                                </tr>
                              );
                            })}
                            {downAbsences(rep).map((a) => (
                              <tr key={"away:" + a.start}>
                                <td>{formatTime(a.start, i18n.language, tz)}</td>
                                <td>{formatTime(a.end, i18n.language, tz)}</td>
                                <td>{duration(clipped(a, span[0], span[1]))}</td>
                                <td>{t("availability.away_down")}</td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      )}
                    </section>
                  );
                })}
            </section>
          </>
        )
      )}
    </section>
  );
}

// ObjectPicker is a button naming what the report covers, opening a list with a search; each
// choice applies at once. The hosts carrying a chosen label are shown as chosen and cannot be
// unticked here: the label is their reason, and its chip is where it is taken off (spec 023).
function ObjectPicker({
  all,
  hosts,
  picked,
  base,
  covered,
  onChoice,
  onLabels,
}: {
  all: OverviewRow[];
  hosts: OverviewRow[];
  picked: Set<string>;
  base: Set<string>;
  covered: Set<string>;
  onChoice: (s: Set<string> | null) => void;
  onLabels: (l: string[]) => void;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState("");
  const box = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => {
      if (box.current && !box.current.contains(e.target as Node)) setOpen(false);
    };
    const esc = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setOpen(false);
        button.current?.focus();
      }
    };
    document.addEventListener("mousedown", away);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("mousedown", away);
      document.removeEventListener("keydown", esc);
    };
  }, [open]);

  const needle = search.trim().toLowerCase();
  const shown = all.filter((o) => o.name.toLowerCase().includes(needle));
  const allHosts = hosts.length > 0 && picked.size === hosts.length && hosts.every((h) => picked.has(h.key));
  const label = allHosts ? t("availability.all_hosts", { count: hosts.length }) : t("availability.objects", { count: picked.size });
  const toggle = (key: string) => {
    const next = new Set(base);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    onChoice(next);
  };

  return (
    <div className={s.picker} ref={box}>
      <button type="button" ref={button} className={s.pickButton} aria-expanded={open} onClick={() => setOpen(!open)}>
        <svg viewBox="0 0 16 16" aria-hidden="true">
          <rect x="2" y="2.5" width="12" height="4" />
          <rect x="2" y="9.5" width="12" height="4" />
        </svg>
        {label} ▾
      </button>
      {open && (
        <div className={s.pickPanel} data-float role="dialog" aria-label={t("availability.choose")} data-motion="pop" data-state="open">
          <input type="search" value={search} placeholder={t("overview.search")} aria-label={t("overview.search")} onChange={(e) => setSearch(e.target.value)} autoFocus />
          <div className={s.quick}>
            <button
              type="button"
              onClick={() => {
                onChoice(null);
                onLabels([]);
              }}
            >
              {t("availability.all_hosts", { count: hosts.length })}
            </button>
            <button type="button" onClick={() => onChoice(new Set([...base, ...shown.map((o) => o.key)]))}>
              {t("availability.choose_shown", { count: shown.length })}
            </button>
            <button
              type="button"
              onClick={() => {
                onChoice(new Set());
                onLabels([]);
              }}
            >
              {t("availability.clear")}
            </button>
          </div>
          <ul className={s.list}>
            {shown.map((o) => {
              const lock = covered.has(o.key);
              return (
                <li key={o.key}>
                  <label title={lock ? t("availability.label_covered") : undefined}>
                    <input type="checkbox" checked={picked.has(o.key)} disabled={lock} onChange={() => toggle(o.key)} />
                    <span className={s.name}>{o.name}</span>
                    <span className={s.kind}>{t("availability.kind." + o.kind)}</span>
                  </label>
                </li>
              );
            })}
          </ul>
        </div>
      )}
    </div>
  );
}

// LabelFilter is the control of one label key in the toolbar: "Papel ▾", listing the key's values
// with how many hosts carry each. A badge says how many are chosen. Picking keeps the list open so
// several values can be chosen in a row; the choices are the URL's, as the chips are.
function LabelFilter({ group, labels, onLabels }: { group: LabelKey; labels: string[]; onLabels: (l: string[]) => void }) {
  const n = chosenIn(labels, group.key);
  return (
    <Menu.Root>
      <Menu.Trigger className={s.keyButton} data-on={n > 0 || undefined}>
        {group.key}
        {n > 0 && <Mark mono>{n}</Mark>} ▾
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content className={s.menu} align="start" sideOffset={6}>
          {group.values.map((v) => (
            <Menu.CheckboxItem
              key={v.label}
              className={s.valueItem}
              checked={labels.includes(v.label)}
              onSelect={(e) => e.preventDefault()}
              onCheckedChange={(on) => onLabels(on ? [...labels, v.label] : labels.filter((x) => x !== v.label))}
            >
              <span className={s.tick} aria-hidden="true">
                <Menu.ItemIndicator>✓</Menu.ItemIndicator>
              </span>
              <LabelChip name={group.key} value={v.value} />
              <span className={s.count}>{v.count}</span>
            </Menu.CheckboxItem>
          ))}
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  );
}

// clipped is how many seconds of an absence fall in the period.
function clipped(a: Absence, from: Date, to: Date): number {
  return Math.max(0, Math.min(to.getTime(), Date.parse(a.end)) - Math.max(from.getTime(), Date.parse(a.start))) / 1000;
}

// absenceWords says what an absence was, in the words of the start messages (spec 101).
function absenceWords(a: Absence): string {
  if (a.down) return "availability.away_down";
  return a.how === "clean" ? "availability.away_clean" : a.how === "unclean" ? "availability.away_unclean" : "availability.away_found";
}

// AbsenceList lists the times Epiak was away in the period, newest first: what it was, then how
// long and since when at the right.
function AbsenceList({ absences, from, to }: { absences: Absence[]; from: Date; to: Date }) {
  const { t } = useTranslation();
  return (
    <ul className={s.awayList} aria-label={t("availability.away_list")}>
      {absences.map((a) => (
        <li key={a.start}>
          <span>{t(absenceWords(a))}</span>
          <When at={a.start} primary={duration(clipped(a, from, to))} since inline />
        </li>
      ))}
    </ul>
  );
}

// NotMeasured is a row's quiet mark for the time Epiak was away (spec 111): its length, the
// absences behind it on hover and when it opens.
function NotMeasured({ report, from, to }: { report: Report; from: Date; to: Date }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const list = report.absences ?? [];
  const title = list.map((a) => `${formatTime(a.start, i18n.language, tz)} · ${duration(clipped(a, from, to))} · ${t(absenceWords(a))}`).join("\n");
  return (
    <details className={s.notMeasured}>
      <summary title={title}>
        <Mark>{t("availability.away_mark", { duration: duration(report.away_s ?? 0) })}</Mark>
      </summary>
      <AbsenceList absences={list} from={from} to={to} />
    </details>
  );
}

// Strip is the period as a bar with each outage placed on it (red only while it is open), each a link to its incident.
// On Epiak's own host, the times its machine went off are outages too, with no incident to open.
function Strip({ from, to, incidents, wentOff, lang, tz }: { from: Date; to: Date; incidents: Report["incidents"]; wentOff: Absence[]; lang: string; tz?: string }) {
  const { t } = useTranslation();
  const a = from.getTime();
  const span = Math.max(1, to.getTime() - a);
  return (
    <span className={s.strip}>
      {wentOff.map((w) => {
        const start = Math.max(a, Date.parse(w.start));
        const end = Math.min(to.getTime(), Date.parse(w.end));
        const what = `${formatTime(w.start, lang, tz)} · ${t("availability.away_down")}`;
        return (
          <span
            key={"away:" + w.start}
            className={s.outage}
            style={{ left: `${((start - a) / span) * 100}%`, width: `${Math.max(0, ((end - start) / span) * 100)}%` }}
            title={what}
            aria-label={what}
            role="img"
          />
        );
      })}
      {incidents.map((i) => {
        const start = Math.max(a, Date.parse(i.opened_at));
        const end = Math.min(to.getTime(), i.resolved_at ? Date.parse(i.resolved_at) : to.getTime());
        const what = `${formatTime(i.opened_at, lang, tz)} · ${i.reason}`;
        return (
          <Link
            key={i.id}
            to={`/incidents/${i.id}`}
            className={s.outage}
            data-open={i.resolved_at ? undefined : ""}
            style={{ left: `${((start - a) / span) * 100}%`, width: `${Math.max(0, ((end - start) / span) * 100)}%` }}
            title={what}
            aria-label={what}
          />
        );
      })}
    </span>
  );
}

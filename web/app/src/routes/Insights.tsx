// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useMemo, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import { get } from "../api/client";
import { Empty } from "../components/Empty";
import { RangePicker, type Range, type RangePreset } from "../components/RangePicker";
import { Segmented } from "../components/Segmented";
import { SortHead as SortHeader } from "../components/SortHead";
import { useTimeZone } from "../components/Time";
import { useNow } from "../components/useNow";
import {
  change,
  dur,
  labelsCsv,
  objectDisplay,
  objectLink,
  hitShare,
  objectsCsv,
  readState,
  request,
  share,
  sorted,
  tabs,
  writeState,
  type Duration,
  type Figure,
  type LabelRow,
  type ObjectRow,
  type Period,
  type Report,
  type SortKey,
  type State,
  type Tab,
} from "./insights-data";
import { labelChoices, type Overview } from "./overview-data";
import { Columns, Heatmap, Ranked, Severities } from "./InsightsCharts";
import { SavedViews } from "../components/SavedViews";
import TuningSuggestions from "./TuningSuggestions";
import { useDebounced } from "../components/useDebounced";
import s from "./Insights.module.css";

// Insights is spec 008: how incidents behaved over a period, against the period before. Every
// figure comes from GET /insights and carries the sentence that says how it is measured.
export default function Insights() {
  const { t, i18n } = useTranslation();
  const [params, setParams] = useSearchParams();
  const state = readState(params);
  const set = (next: Partial<State>) => setParams(writeState({ ...state, ...next }), { replace: true });
  const timeZone = useTimeZone();
  const utc = timeZone === "UTC";
  const tz = utc ? "utc" : Intl.DateTimeFormat().resolvedOptions().timeZone || "local";
  const now = useNow();
  // The server works the whole report out for each request: the search is asked once typing stops.
  const search = useDebounced(state.search, 300);
  const path = request({ ...state, search }, now, tz);
  const report = useQuery({ queryKey: ["insights", path], queryFn: () => get<Report>(path), placeholderData: keepPreviousData });
  const objects = useQuery({ queryKey: ["overview"], queryFn: () => get<Overview>("/overview") });
  const labels = useMemo(() => labelChoices(objects.data?.objects ?? []), [objects.data]);
  const r = report.data;
  const range: Range = state.period ? { preset: state.period as RangePreset } : { from: state.from as Date, to: state.to };
  const lang = i18n.language;
  const periodName = state.period ? t("range.last." + state.period) : t("insights.custom_period");

  return (
    <section className={s.page}>
      <div className={s.top}>
        <h1>{t("insights.title")}</h1>
        <p className={s.lead}>{t("insights.lead")}</p>
      </div>

      <div className={s.toolbar} role="group" aria-label={t("insights.choices")}>
        <RangePicker
          value={range}
          presets={["1d", "7d", "30d", "90d", "365d"]}
          onChange={(v) => ("preset" in v ? set({ period: v.preset as Period, from: null, to: null }) : set({ period: null, from: v.from, to: v.to ?? new Date() }))}
        />
        <input type="search" value={state.search} placeholder={t("overview.search")} aria-label={t("overview.search")} onChange={(e) => set({ search: e.target.value })} />
        <select className={s.select} value={state.label} aria-label={t("overview.label")} onChange={(e) => set({ label: e.target.value })}>
          <option value="">{t("overview.any_label")}</option>
          {labels.map((l) => (
            <option key={l} value={l}>
              {l}
            </option>
          ))}
        </select>
        <SavedViews filter={{ search: state.search, label: state.label }} onApply={(f) => set(f)} />
        <span className={s.spacer} />
        {report.isFetching && <span className={s.hint} data-motion="wait">{t("common.loading")}</span>}
      </div>

      {r?.range.filtered && <p className={s.note}>{t("insights.filtered")}</p>}
      {r && !r.range.previous_from && <p className={s.note}>{t("insights.no_comparison_note")}</p>}
      {r?.range.clamped_from && <p className={s.note}>{t("insights.clamped", { date: new Date(r.range.from).toLocaleDateString(lang, { timeZone }) })}</p>}

      <div className={s.tabs}>
        <Segmented<Tab>
          label={t("insights.tabs")}
          value={state.tab}
          onChange={(tab) => set({ tab })}
          options={tabs.map((v) => ({ value: v, label: t("insights.tab." + v) }))}
        />
      </div>

      {report.isError && <p className={s.error} role="alert">{(report.error as Error).message}</p>}
      {!r && report.isPending && <p role="status" data-motion="wait">{t("common.loading")}</p>}
      {r && state.tab === "overview" && <OverviewTab r={r} periodName={periodName} lang={lang} />}
      {r && state.tab === "reliability" && <ReliabilityTab r={r} periodName={periodName} lang={lang} />}
      {r && state.tab === "objects" && <ObjectsTab rows={r.by_object} lang={lang} />}
      {r && state.tab === "labels" && <LabelsTab r={r} selected={state.key} onSelect={(key) => set({ key })} lang={lang} />}
    </section>
  );
}

// Change says how a value moved from the previous period, in muted words (FR-002, FR-017).
function Change({ value, previous, periodName, format }: { value: number | null; previous: number | null; periodName: string; format?: (v: number) => string }) {
  const { t } = useTranslation();
  const c = change(value, previous);
  if (!c) return null; // the note above the tabs says it once
  if (c.dir === "same") return <span className={s.change}>{t("insights.same", { period: periodName })}</span>;
  const size = c.pct === null ? (format && previous !== null ? format(previous) : "0") : `${c.pct}%`;
  return (
    <span className={s.change}>
      {t(c.pct === null ? "insights.from" : "insights." + c.dir, { size, period: periodName })}
    </span>
  );
}

// TableWrap scrolls a wide table sideways on a phone; it takes focus so the keyboard can scroll it.
function TableWrap({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className={s.tableWrap} role="region" aria-label={label} tabIndex={0}>
      {children}
    </div>
  );
}

function Counter({ label, value, zero, children }: { label: string; value: ReactNode; zero?: boolean; children?: ReactNode }) {
  return (
    <div className={s.counter}>
      <span className={s.label}>{label}</span>
      <span className={zero ? `${s.big} ${s.zero}` : s.big}>{value}</span>
      {children}
    </div>
  );
}

const n = (f: Figure) => f.value ?? 0;
const int = (v: number, lang: string) => new Intl.NumberFormat(lang, { maximumFractionDigits: 1 }).format(v);

function OverviewTab({ r, periodName, lang }: { r: Report; periodName: string; lang: string }) {
  const { t } = useTranslation();
  const o = r.overview;
  const nz = o.noise;
  if (n(o.opened) === 0 && o.open_now === 0 && n(o.resolved) === 0) {
    return <Empty>{t("insights.no_incidents")}</Empty>;
  }
  const weekdays = Array.from({ length: 7 }, (_, i) => new Intl.DateTimeFormat(lang, { weekday: "short", timeZone: "UTC" }).format(new Date(Date.UTC(2026, 9, 5 + i))));
  const noise: [keyof typeof nz, string, Record<string, unknown>?][] = [
    ["impacts_joined", "insights.noise.impacts"],
    ["unstable_changes", "insights.noise.unstable", { incidents: n(nz.unstable_incidents) }],
    ["short_failures", "insights.noise.blips", { incidents: n(nz.micro_outage_incidents) }],
    ["maintenance_silenced", "insights.noise.maintenance"],
  ];
  return (
    <>
      <section className={s.counters} aria-label={t("insights.summary")}>
        <Counter label={t("insights.opened")} value={int(n(o.opened), lang)} zero={n(o.opened) === 0}>
          <Change value={o.opened.value} previous={o.opened.previous} periodName={periodName} />
        </Counter>
        <Counter label={t("insights.resolved")} value={int(n(o.resolved), lang)} zero={n(o.resolved) === 0}>
          <Change value={o.resolved.value} previous={o.resolved.previous} periodName={periodName} />
        </Counter>
        <Counter label={t("insights.open_now")} value={<Link to="/incidents">{o.open_now}</Link>} zero={o.open_now === 0}>
          <span className={s.change}>{t("insights.open_now_def")}</span>
        </Counter>
        <Counter label={t("insights.per_day")} value={int(r.reliability.per_day.value ?? 0, lang)} zero={(r.reliability.per_day.value ?? 0) === 0}>
          <Change value={r.reliability.per_day.value} previous={r.reliability.per_day.previous} periodName={periodName} />
        </Counter>
      </section>

      <Panel title={t("insights.over_time")}>
        <Columns
          buckets={o.series.map((p) => p.bucket)}
          label={(i) => bucketLabel(o.series[i]?.bucket ?? "", r.range.granularity, lang)}
          format={(v) => int(v, lang)}
          previous={r.range.previous_from ? o.series.map((p) => p.previous_opened) : null}
          previousName={t("insights.opened_before")}
          series={[
            { name: t("insights.opened"), values: o.series.map((p) => p.opened), kind: "bar" },
            { name: t("insights.resolved"), values: o.series.map((p) => p.resolved), kind: "line" },
          ]}
        />
      </Panel>

      <Panel title={t("insights.when_open")} hint={t("insights.zone_hint", { zone: r.range.tz === "utc" ? "UTC" : r.range.tz })}>
        <Heatmap matrix={o.by_weekday_hour} weekdays={weekdays} label={t("insights.when_open_summary", { count: n(o.opened) })} />
      </Panel>

      <div className={s.grid2}>
        <Panel title={t("insights.top_objects")}>
          <Ranked
            items={o.top_objects.map((x) => {
              const d = objectDisplay(x.object, x.name);
              return {
                key: x.object,
                label: d.label,
                sub: t("insights.object_kind." + d.kind),
                count: x.count,
                to: objectLink(x.object, false),
              };
            })}
            empty={t("insights.no_incidents")}
          />
        </Panel>
        <Panel title={t("insights.top_labels")}>
          <Ranked items={o.top_labels.map((x) => ({ key: x.label, label: x.label.slice(x.label.indexOf("=") + 1), sub: x.label.slice(0, x.label.indexOf("=")), count: x.count, to: null }))} empty={t("insights.no_labels")} />
        </Panel>
      </div>

      <div className={s.grid2}>
        <Panel title={t("insights.noise.title")} hint={t("insights.noise.hint")}>
          <ul className={s.noise}>
            {noise.map(([key, label, extra]) => (
              <li key={key}>
                <b>{int(n(nz[key]), lang)}</b>
                <span>
                  {t(label, { count: n(nz[key]), ...extra })}
                  <small>
                    <Change value={nz[key].value} previous={nz[key].previous} periodName={periodName} />
                  </small>
                </span>
              </li>
            ))}
            <li className={s.sent}>
              <b>{int(n(nz.messages_sent), lang)}</b>
              <span>
                {t("insights.noise.sent", { count: n(nz.messages_sent) })}
                <small>
                  <Change value={nz.messages_sent.value} previous={nz.messages_sent.previous} periodName={periodName} />
                </small>
              </span>
            </li>
          </ul>
        </Panel>
        <Panel title={t("insights.by_severity")}>
          <Severities items={o.by_severity} name={(sev) => t("severity." + sev)} share={(v) => share(v, lang)} />
        </Panel>
      </div>

      <TuningSuggestions lang={lang} />
    </>
  );
}

function DurationCounter({ label, d, def, periodName }: { label: string; d: Duration; def: string; periodName: string }) {
  const { t } = useTranslation();
  return (
    <Counter label={label} value={dur(d.mean_s)}>
      <span className={s.stats}>
        <span>
          <b>{t("insights.median")}</b>
          {dur(d.median_s)}
        </span>
        <span>
          <b>{t("insights.p90")}</b>
          {dur(d.p90_s)}
        </span>
        <span>
          <b>{t("insights.count")}</b>
          {d.count}
        </span>
      </span>
      <Change value={d.mean_s} previous={d.previous_mean_s} periodName={periodName} format={(v) => dur(v)} />
      <p className={s.def}>{def}</p>
    </Counter>
  );
}

function ReliabilityTab({ r, periodName, lang }: { r: Report; periodName: string; lang: string }) {
  const { t } = useTranslation();
  const rel = r.reliability;
  return (
    <>
      <section className={s.counters} data-n="3" aria-label={t("insights.tab.reliability")}>
        <DurationCounter label={t("insights.recover")} d={rel.recover} def={t("insights.def.recover")} periodName={periodName} />
        <DurationCounter label={t("insights.take")} d={rel.take} def={t("insights.def.take")} periodName={periodName} />
        <DurationCounter label={t("insights.between")} d={rel.between_failures} def={t("insights.def.between")} periodName={periodName} />
        <Counter label={t("insights.fix")} value={share(rel.fix_did_not_hold.value, lang)}>
          <span className={s.stats}>{t("insights.fix_of", { failed: rel.fix_did_not_hold.failed, resolved: rel.fix_did_not_hold.resolved })}</span>
          <Change value={rel.fix_did_not_hold.value} previous={rel.fix_did_not_hold.previous} periodName={periodName} />
          <p className={s.def}>{t("insights.def.fix")}</p>
        </Counter>
        <Counter label={t("insights.taken")} value={share(rel.taken_share.value, lang)}>
          <span className={s.stats}>{t("insights.taken_of", { taken: rel.taken_share.taken, notified: rel.taken_share.notified })}</span>
          <Change value={rel.taken_share.value} previous={rel.taken_share.previous} periodName={periodName} />
          <p className={s.def}>{t("insights.def.taken")}</p>
        </Counter>
        <Counter label={t("insights.per_day")} value={int(rel.per_day.value ?? 0, lang)} zero={(rel.per_day.value ?? 0) === 0}>
          <Change value={rel.per_day.value} previous={rel.per_day.previous} periodName={periodName} />
          <p className={s.def}>{t("insights.def.per_day")}</p>
        </Counter>
      </section>

      <Panel title={t("insights.trend")} hint={t("insights.trend_hint")}>
        <Columns
          buckets={rel.trend.map((p) => p.bucket)}
          label={(i) => bucketLabel(rel.trend[i]?.bucket ?? "", r.range.granularity, lang)}
          format={(v) => dur(v)}
          series={[
            { name: t("insights.recover"), values: rel.trend.map((p) => p.recover_mean_s), kind: "line" },
            { name: t("insights.take"), values: rel.trend.map((p) => p.take_mean_s), kind: "line" },
          ]}
        />
      </Panel>

      <Panel title={t("insights.by_severity")}>
        <TableWrap label={t("insights.by_severity")}>
          <table className={s.table}>
            <thead>
              <tr>
                <th scope="col">{t("insights.col.severity")}</th>
                <th scope="col" className={s.r}>{t("insights.take")}</th>
                <th scope="col" className={s.r}>{t("insights.median")}</th>
                <th scope="col" className={s.r}>{t("insights.taken")}</th>
              </tr>
            </thead>
            <tbody>
              {rel.take_by_severity.map((x) => (
                <tr key={x.severity}>
                  <th scope="row">{t("severity." + x.severity)}</th>
                  <td className={s.r}>{dur(x.take.mean_s)}</td>
                  <td className={s.r}>{dur(x.take.median_s)}</td>
                  <td className={s.r}>{share(x.taken_share.value, lang)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </Panel>

      {r.probable_cause && (
        <Panel title={t("insights.cause")} hint={t("insights.cause_hint")}>
          <TableWrap label={t("insights.cause")}>
            <table className={s.table}>
              <thead>
                <tr>
                  <th scope="col">{t("insights.col.cause_source")}</th>
                  <th scope="col" className={s.r}>{t("insights.cause_right")}</th>
                  <th scope="col" className={s.r}>{t("insights.cause_rated")}</th>
                  <th scope="col" className={s.r}>{t("insights.cause_unrated")}</th>
                </tr>
              </thead>
              <tbody>
                {(["rules", "model"] as const).map((k) => {
                  const h = r.probable_cause?.[k] ?? { rated: 0, right: 0, unrated: 0 };
                  return (
                    <tr key={k}>
                      <th scope="row">{t("insights.cause_source." + k)}</th>
                      <td className={s.r}>{share(hitShare(h), lang)}</td>
                      <td className={s.r}>{int(h.rated, lang)}</td>
                      <td className={s.r}>{int(h.unrated, lang)}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        </Panel>
      )}

      {r.promql && (
        <Panel title={t("insights.promql")} hint={t("insights.promql_hint")}>
          <TableWrap label={t("insights.promql")}>
            <table className={s.table}>
              <thead>
                <tr>
                  <th scope="col">{t("insights.col.cause_source")}</th>
                  <th scope="col" className={s.r}>{t("insights.cause_right")}</th>
                  <th scope="col" className={s.r}>{t("insights.cause_rated")}</th>
                  <th scope="col" className={s.r}>{t("insights.cause_unrated")}</th>
                </tr>
              </thead>
              <tbody>
                <tr>
                  <th scope="row">{t("insights.promql")}</th>
                  <td className={s.r}>{share(hitShare(r.promql), lang)}</td>
                  <td className={s.r}>{int(r.promql.rated, lang)}</td>
                  <td className={s.r}>{int(r.promql.unrated, lang)}</td>
                </tr>
              </tbody>
            </table>
          </TableWrap>
        </Panel>
      )}

      <Panel title={t("insights.how")}>
        <dl className={s.defs}>
          {(["recover", "take", "between", "fix", "taken", "skew", "counted"] as const).map((k) => (
            <div key={k}>
              <dt>{t("insights.how_term." + k)}</dt>
              <dd>{t("insights.def." + k)}</dd>
            </div>
          ))}
        </dl>
      </Panel>
    </>
  );
}

function download(name: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: "text/csv" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function SortHead({ right, ...rest }: { k: SortKey; label: string; sort: [SortKey, boolean]; onSort: (k: SortKey) => void; right?: boolean }) {
  return <SortHeader {...rest} className={right ? s.r : undefined} />;
}

function useSort(initial: SortKey): [[SortKey, boolean], (k: SortKey) => void] {
  const [sort, setSort] = useState<[SortKey, boolean]>([initial, true]);
  return [sort, (k) => setSort(([cur, desc]) => (cur === k ? [k, !desc] : [k, k !== "name"]))];
}

function ObjectsTab({ rows, lang }: { rows: ObjectRow[]; lang: string }) {
  const { t } = useTranslation();
  const [filter, setFilter] = useState("");
  const [sort, onSort] = useSort("incidents");
  const shown = sorted(
    rows.filter((r) => r.name.toLowerCase().includes(filter.trim().toLowerCase())),
    sort[0],
    sort[1],
    (r) => r.name,
  );
  const max = Math.max(1, ...rows.map((r) => r.incidents));
  const cols: [SortKey, string][] = [
    ["incidents", t("insights.col.incidents")],
    ["down_s", t("insights.col.down")],
    ["recover_mean_s", t("insights.recover")],
    ["between_mean_s", t("insights.between")],
    ["fix_did_not_hold", t("insights.fix")],
  ];
  if (rows.length === 0) return <Empty>{t("insights.no_incidents")}</Empty>;
  return (
    <Panel
      title={t("insights.tab.objects")}
      hint={t("insights.n_of", { shown: shown.length, all: rows.length })}
      tools={
        <>
          <input type="search" className={s.select} value={filter} placeholder={t("insights.filter_name")} aria-label={t("insights.filter_name")} onChange={(e) => setFilter(e.target.value)} />
          <button type="button" className={s.secondary} onClick={() => download("epiak-insights-objects.csv", objectsCsv(shown))}>
            {t("availability.format_csv")}
          </button>
        </>
      }
    >
      <TableWrap label={t("insights.tab.objects")}>
        <table className={s.table}>
          <thead>
            <tr>
              <SortHead k="name" label={t("insights.col.object")} sort={sort} onSort={onSort} />
              {cols.map(([k, label]) => (
                <SortHead key={k} k={k} label={label} sort={sort} onSort={onSort} right />
              ))}
            </tr>
          </thead>
          <tbody>
            {shown.map((r) => {
              const to = objectLink(r.object, r.removed);
              return (
                <tr key={r.object}>
                  <th scope="row">
                    {to ? (
                      <Link className={s.name} to={to}>
                        {r.name}
                      </Link>
                    ) : (
                      <span className={s.name}>{r.name}</span>
                    )}
                    {r.removed && <span className={s.tag}>{t("insights.removed")}</span>}
                    {r.open_now && <span className={s.tag}>{t("insights.open")}</span>}
                  </th>
                  <td className={s.r}>
                    <span className={s.count}>
                      <i className={s.bar} style={{ width: `${(r.incidents / max) * 100}%` }} aria-hidden="true" />
                      <span>{r.incidents}</span>
                    </span>
                  </td>
                  <td className={s.r}>{dur(r.down_s || null)}</td>
                  <td className={s.r}>{dur(r.recover_mean_s)}</td>
                  <td className={s.r}>{dur(r.between_mean_s)}</td>
                  <td className={s.r}>{share(r.fix_did_not_hold, lang)}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </TableWrap>
    </Panel>
  );
}

function LabelsTab({ r, selected, onSelect, lang }: { r: Report; selected: string; onSelect: (k: string) => void; lang: string }) {
  const { t } = useTranslation();
  const [sort, onSort] = useSort("incidents");
  const bl = r.by_label && r.by_label.key === selected ? r.by_label : undefined;
  const label = (v: LabelRow) => v.value ?? t("insights.no_label");
  const rows = bl ? sorted(bl.rows, sort[0], sort[1], label) : [];
  const top = bl ? Object.keys(bl.series[0]?.counts ?? {}) : [];
  return (
    <>
      <div className={s.toolbar}>
        <select className={s.select} value={selected} aria-label={t("insights.label_key")} onChange={(e) => onSelect(e.target.value)}>
          <option value="">{t("insights.pick_key")}</option>
          {r.label_keys.map((k) => (
            <option key={k} value={k}>
              {k}
            </option>
          ))}
        </select>
        {bl && <span className={s.hint}>{t("insights.carrying", { share: share(bl.carrying_share, lang), key: bl.key })}</span>}
        <span className={s.spacer} />
        {bl && (
          <button type="button" className={s.secondary} onClick={() => download(`epiak-insights-${bl.key}.csv`, labelsCsv(bl.key, rows))}>
            {t("availability.format_csv")}
          </button>
        )}
      </div>
      {!selected && <Empty>{r.label_keys.length ? t("insights.pick_key_lead") : t("insights.no_labels")}</Empty>}
      {bl && (
        <>
          <Panel title={t("insights.over_time")}>
            <Columns
              buckets={bl.series.map((p) => p.bucket)}
              label={(i) => bucketLabel(bl.series[i]?.bucket ?? "", r.range.granularity, lang)}
              format={(v) => int(v, lang)}
              series={top.map((v) => ({ name: v, values: bl.series.map((p) => p.counts[v] ?? 0), kind: "line" as const }))}
            />
          </Panel>
          <Panel title={t("insights.by_value", { key: bl.key })}>
            <TableWrap label={t("insights.by_value", { key: bl.key })}>
              <table className={s.table}>
                <thead>
                  <tr>
                    <SortHead k="name" label={bl.key} sort={sort} onSort={onSort} />
                    <SortHead k="incidents" label={t("insights.col.incidents")} sort={sort} onSort={onSort} right />
                    <SortHead k="down_s" label={t("insights.col.down")} sort={sort} onSort={onSort} right />
                    <SortHead k="recover_mean_s" label={t("insights.recover")} sort={sort} onSort={onSort} right />
                    <SortHead k="between_mean_s" label={t("insights.between")} sort={sort} onSort={onSort} right />
                    <SortHead k="fix_did_not_hold" label={t("insights.fix")} sort={sort} onSort={onSort} right />
                    <th scope="col" className={s.r}>{t("insights.open_now")}</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((v) => (
                    <tr key={v.value ?? ""}>
                      <th scope="row">
                        <span className={s.name}>{label(v)}</span>
                      </th>
                      <td className={s.r}>{v.incidents}</td>
                      <td className={s.r}>{dur(v.down_s || null)}</td>
                      <td className={s.r}>{dur(v.recover_mean_s)}</td>
                      <td className={s.r}>{dur(v.between_mean_s)}</td>
                      <td className={s.r}>{share(v.fix_did_not_hold, lang)}</td>
                      <td className={v.open_now === 0 ? `${s.r} ${s.zero}` : s.r}>{v.open_now}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </Panel>
          <p className={s.def}>{t("insights.def.labels")}</p>
        </>
      )}
    </>
  );
}

function Panel({ title, hint, tools, children }: { title: string; hint?: string; tools?: ReactNode; children: ReactNode }) {
  return (
    <section className={s.panel}>
      <div className={s.head}>
        <h2>{title}</h2>
        {hint && <span className={s.hint}>{hint}</span>}
        {tools && <span className={s.spacer} />}
        {tools}
      </div>
      <div className={s.body}>{children}</div>
    </section>
  );
}

// bucketLabel writes a bucket key ("2026-10-01" or "2026-10-01T14:00") short, in the reader's language.
function bucketLabel(b: string, granularity: "hour" | "day" | undefined, lang: string): string {
  if (!granularity) return b;
  const [d, h] = b.split("T");
  const [y, m, day] = (d ?? "").split("-").map(Number);
  const date = new Intl.DateTimeFormat(lang, { day: "2-digit", month: "2-digit", timeZone: "UTC" }).format(new Date(Date.UTC(y ?? 0, (m ?? 1) - 1, day ?? 1)));
  return granularity === "hour" && h ? `${date} ${h}` : date;
}

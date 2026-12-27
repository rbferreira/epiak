// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import { get } from "../api/client";
import { serverNow } from "../api/clock";
import { refetchEvery, useLive } from "../api/live";
import { rememberList } from "../components/BackLink";
import { Empty } from "../components/Empty";
import g from "../components/Glide.module.css";
import { capitalizeFirst, Mark } from "../components/Mark";
import { bounds, RangePicker } from "../components/RangePicker";
import { Segmented } from "../components/Segmented";
import { SeverityBadge, severityTone } from "../components/Status";
import { Tick } from "../components/Tick";
import { useTimeZone } from "../components/Time";
import { useGlide } from "../components/useGlide";
import { useNow } from "../components/useNow";
import { When } from "../components/When";
import c from "./Found.module.css";
import {
  inView,
  listViews,
  matchesFilter,
  readIncidentsState,
  resolvedDetail,
  RESOLVED_CAP,
  severities,
  viewCounts,
  writeIncidentsState,
  type IncidentsState,
  type IncidentsView,
  type ListView,
} from "./incidents-data";
import ic from "./Incidents.module.css";
import { AlertCard } from "./Overview";
import type { IncidentSummary } from "./overview-data";
import { severitySplit } from "./overviewModel";
import { IncidentTimeline } from "./IncidentTimeline";
import { OutageNotice, useOutages } from "./Outage";
import { matchesOutage } from "./outageModel";
import { SettlingLine } from "./Settling";
import { duration, noted, periodEvents, titleOf, type IncidentSnapshot } from "./timeline-data";
import s from "./Overview.module.css";

interface Resolved extends IncidentSummary {
  resolved_at: string | null;
  resolution?: string | null;
  title?: string;
  closing?: string;
}

// capital starts a word with a capital letter, as a choice among severities reads ("Critical").

// Incidents is a list whose views are a row of counters, as on the devices found (spec 105,
// DESIGN.md §4 "Pages"): it opens on what is open; Nobody on it, Resolved in the period and All are
// one click away. The open ones are the overview's cards, most severe first; the resolved ones have
// a green rule: they came back. The Timeline is the page's other shape.
export default function Incidents() {
  const { t, i18n } = useTranslation();
  const live = useLive();
  const now = useNow();
  const tz = useTimeZone();
  // The view, the period, the search and the severity are in the URL, as Insights' are, so an
  // incident opened from the list and a way back find the list as it was.
  const [params, setParams] = useSearchParams();
  useEffect(() => rememberList("/incidents", params.toString()), [params]);
  const state = useMemo(() => readIncidentsState(params), [params]);
  const { range, search, severity, view } = state;
  const set = (next: Partial<IncidentsState>) => setParams(writeIncidentsState({ ...state, ...next }), { replace: true });
  // Choosing a view is a step the back button undoes.
  const choose = (v: IncidentsView) => setParams(writeIncidentsState({ ...state, view: v }));
  const viewsGlide = useGlide<HTMLDivElement>({ items: "button", current: '[aria-pressed="true"]' });
  const [from, to] = bounds(range, Math.floor(now / 60_000) * 60_000, tz);
  const since = from.toISOString();
  const until = "preset" in range || !range.to ? "" : to.toISOString();
  // A preset ends now and starts a length before: its bounds move every minute, so the preset itself
  // is in the query keys and the bounds are worked out when the request is made. A period with dates
  // keeps them.
  const rangeKey = "preset" in range ? range.preset : `${since.slice(0, 16)}${until.slice(0, 16)}`;
  const asked = () => {
    const [f, e] = bounds(range, Math.floor(serverNow() / 60_000) * 60_000, tz);
    return `since=${encodeURIComponent(f.toISOString())}${"preset" in range || !range.to ? "" : `&until=${encodeURIComponent(e.toISOString())}`}&limit=${RESOLVED_CAP}`;
  };
  const open = useQuery({
    queryKey: ["incidents", "open"],
    queryFn: () => get<IncidentSummary[]>("/incidents?state=open"),
    refetchInterval: refetchEvery(live),
  });
  // The resolved ones are asked for in every view: the Resolved counter shows how many, even while
  // another view or the timeline is on screen.
  const recent = useQuery({
    queryKey: ["incidents", "resolved", rangeKey],
    queryFn: () => get<Resolved[]>(`/incidents?state=resolved&${asked()}`),
    select: (list) => list.filter((i) => !i.resolved_at || Date.parse(i.resolved_at) <= to.getTime()),
    placeholderData: keepPreviousData,
    refetchInterval: refetchEvery(live),
  });
  // The timeline view asks for every incident that touched the period, open or not, and builds
  // the events from them.
  const touched = useQuery({
    queryKey: ["incidents", "touched", rangeKey],
    queryFn: () => get<IncidentSnapshot[]>(`/incidents?state=all&${asked()}`),
    enabled: view === "timeline",
    placeholderData: keepPreviousData,
    refetchInterval: refetchEvery(live),
  });
  const events = useMemo(
    () => (touched.data ? periodEvents(touched.data.filter((i) => matchesFilter(i, search, severity)), from, until ? to : null) : []),
    // from and to are fixed by the minute-precise `since` and `until`
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [touched.data, search, severity, since, until],
  );
  // Spec 119: the possible power cuts of the period stand among the timeline's cards.
  const cuts = useOutages(rangeKey, () => asked().replace(/&limit=\d+$/, ""), view === "timeline");
  const outages = useMemo(() => (cuts.data ?? []).filter((o) => matchesOutage(o, search, severity, t("outage.title"))), [cuts.data, search, severity, t]);
  const counts = useMemo(() => viewCounts(open.data ?? [], recent.data ?? []), [open.data, recent.data]);
  const split = useMemo(() => severitySplit(open.data ?? []), [open.data]);
  const lists = useMemo(
    () => inView(view === "timeline" ? "open" : view, open.data ?? [], recent.data ?? [], search, severity),
    [view, open.data, recent.data, search, severity],
  );
  const period = "preset" in range ? t("incidents.in." + range.preset) : t("incidents.in.custom");
  const showsResolved = view === "resolved" || view === "all";

  // The line under each counter: what is in the view, in a few words.
  const context = (v: ListView): string => {
    switch (v) {
      case "open":
        return split ? split.counts.map((x) => t("alerts.split." + x.severity, { count: x.count })).join(" · ") : t("incidents.ctx_open_none");
      case "nobody":
        return counts.nobody > 0 ? t("incidents.ctx_nobody") : t("incidents.ctx_nobody_none");
      case "resolved":
        return period;
      default:
        return t("incidents.ctx_all");
    }
  };
  // Colour only on what is open (DESIGN.md §4, Counters): Open in its worst severity, Nobody on it in
  // --med while someone is awaited.
  const tone = (v: ListView): string | undefined => {
    if (v === "open" && split && severityTone(split.top) !== "plain") return split.top;
    if (v === "nobody" && counts.nobody > 0) return "";
    return undefined;
  };

  const openBody = (rows: IncidentSummary[]): ReactNode =>
    open.isPending ? (
      <p className={s.calm} role="status">
        {t("common.loading")}
      </p>
    ) : open.isError && !open.data ? (
      <p className={s.error} role="alert">
        {t("common.load_failed")}
      </p>
    ) : rows.length > 0 ? (
      <ol className={s.alerts}>
        {rows.map((x) => (
          <AlertCard key={x.id} incident={x} />
        ))}
      </ol>
    ) : (
      <Empty inPanel>
        {!open.data?.length ? t("incidents.none_open") : view === "nobody" && counts.nobody === 0 ? t("incidents.none_nobody") : t("overview.no_match")}
      </Empty>
    );

  const resolvedBody = (rows: Resolved[]): ReactNode =>
    recent.isPending ? (
      <p className={s.calm} role="status">
        {t("common.loading")}
      </p>
    ) : recent.isError && !recent.data ? (
      <p className={s.error} role="alert">
        {t("common.load_failed")}
      </p>
    ) : !recent.data?.length ? (
      <Empty inPanel>{t("incidents.none_recent")}</Empty>
    ) : rows.length === 0 ? (
      <Empty inPanel>{t("overview.no_match")}</Empty>
    ) : (
      <ol className={s.resolved}>
        {rows.map((x) => {
          const title = titleOf(x);
          const detail = resolvedDetail(x);
          const isNoted = noted(x);
          const dur = x.resolved_at
            ? isNoted
              ? <span className={s.muted}>—</span>
              : t("timeline24.lasted", { time: duration(new Date(x.opened_at), new Date(x.resolved_at)) })
            : null;
          return (
            <li key={x.id} className={s.resolvedItem} data-rule="resolved">
              <Link to={`/incidents/${x.id}`} className={s.resolvedRow}>
                <SeverityBadge severity={x.severity} resolved />
                <span className={s.resolvedWhat}>
                  <span className={s.resolvedHead}>
                    <b className={s.resolvedTitle}>{title}</b>
                    {isNoted && <Mark>{t("timeline24.noted")}</Mark>}
                  </span>
                  {detail && <span className={s.resolvedDetail}>{detail}</span>}
                </span>
                {x.resolved_at ? (
                  <When at={x.resolved_at} now={now} primary={dur} since />
                ) : (
                  <span className={s.muted}>—</span>
                )}
              </Link>
            </li>
          );
        })}
      </ol>
    );

  const capped = (view === "timeline" ? touched.data : showsResolved ? recent.data : undefined)?.length === RESOLVED_CAP;

  return (
    <div className={s.page}>
      <div className={s.titleRow}>
        <h1 className={s.title}>{t("nav.incidents")}</h1>
        <Segmented<"list" | "timeline">
          label={t("incidents.view")}
          value={view === "timeline" ? "timeline" : "list"}
          onChange={(v) => set({ view: v === "timeline" ? "timeline" : "open" })}
          options={[
            { value: "list", label: t("incidents.view_list") },
            { value: "timeline", label: t("incidents.view_timeline") },
          ]}
        />
      </div>
      <SettlingLine />
      {view !== "timeline" && <OutageNotice />}

      <div className={c.counters} data-n="4" role="group" aria-label={t("incidents.views")} ref={viewsGlide.box}>
        <span ref={viewsGlide.mark} className={`${g.mark} ${c.counterMark}`} aria-hidden="true" />
        {listViews.map((v) => (
          <button key={v} type="button" aria-pressed={view === v} className={c.counter} data-alert={tone(v)} onClick={() => choose(v)}>
            <span className={c.label}>{t("incidents.view_" + v)}</span>
            <Tick className={counts[v] === 0 ? `${c.big} ${c.zero}` : c.big} value={counts[v]} />
            <span className={c.context} title={context(v)}>
              {context(v)}
            </span>
          </button>
        ))}
      </div>

      <div className={ic.tools}>
        <input type="search" value={search} placeholder={t("overview.search")} aria-label={t("overview.search")} onChange={(e) => set({ search: e.target.value })} />
        <Segmented<IncidentsState["severity"]>
          label={t("incidents.severity")}
          value={severity}
          onChange={(v) => set({ severity: v })}
          options={[{ value: "", label: t("incidents.any_severity") }, ...severities.map((v) => ({ value: v, label: capitalizeFirst(t("severity." + v), i18n.language) }))]}
        />
        {(showsResolved || view === "timeline") && (
          <div className={ic.period}>
            <RangePicker value={range} onChange={(r) => set({ range: r })} />
          </div>
        )}
      </div>

      {view === "timeline" ? (
        <section className={s.panel} aria-labelledby="timeline">
          <div className={s.head}>
            <h2 id="timeline">{t("incidents.timeline_title")}</h2>
            {touched.data && <span className={s.hint}>{t("timeline24.summary", { count: events.length + outages.length })}</span>}
          </div>
          {capped && <p className={s.notice}>{t("incidents.capped", { count: RESOLVED_CAP })}</p>}
          {touched.isPending ? (
            <p className={s.calm} role="status">
              {t("common.loading")}
            </p>
          ) : touched.isError && !touched.data ? (
            <p className={s.error} role="alert">
              {t("common.load_failed")}
            </p>
          ) : events.length + outages.length === 0 ? (
            <p className={s.calm}>{search || severity ? t("overview.no_match") : t("incidents.none_events")}</p>
          ) : (
            <IncidentTimeline key={rangeKey} events={events} outages={outages} tz={tz} now={now} />
          )}
        </section>
      ) : view === "all" ? (
        <section className={s.panel} aria-label={t("incidents.view_all")}>
          {capped && <p className={s.notice}>{t("incidents.capped", { count: RESOLVED_CAP })}</p>}
          <h2 className={ic.group}>
            {t("incidents.view_open")} <span className={c.count}>{lists.open?.length ?? 0}</span>
          </h2>
          {openBody(lists.open ?? [])}
          <h2 className={ic.group}>
            {t("incidents.group_resolved", { period })} <span className={c.count}>{lists.resolved?.length ?? 0}</span>
          </h2>
          {resolvedBody(lists.resolved ?? [])}
        </section>
      ) : (
        <section className={s.panel} aria-label={t("incidents.view_" + view)}>
          {capped && <p className={s.notice}>{t("incidents.capped", { count: RESOLVED_CAP })}</p>}
          {view === "resolved" ? resolvedBody(lists.resolved ?? []) : openBody(lists.open ?? [])}
        </section>
      )}
    </div>
  );
}

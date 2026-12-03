// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useEffect, useMemo } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import { get } from "../api/client";
import { refetchEvery, useLive } from "../api/live";
import { rememberList } from "../components/BackLink";
import { bounds, RangePicker } from "../components/RangePicker";
import { Segmented } from "../components/Segmented";
import { bySeverity } from "../components/Status";
import { formatTime, shortTime, useTimeZone } from "../components/Time";
import { useNow } from "../components/useNow";
import { matchesFilter, readIncidentsState, resolvedList, RESOLVED_CAP, severities, writeIncidentsState, type IncidentsState } from "./incidents-data";
import { AlertCard } from "./Overview";
import type { IncidentSummary } from "./overview-data";
import { IncidentTimeline } from "./IncidentTimeline";
import { SettlingLine } from "./Settling";
import { closedFor, periodEvents, titleOf, type IncidentSnapshot } from "./timeline-data";
import s from "./Overview.module.css";

interface Resolved extends IncidentSummary {
  resolved_at: string | null;
  resolution?: string | null;
  title?: string;
  closing?: string;
}

// Incidents lists the open ones as the overview does, most severe first, and those resolved in a
// period, 7 days unless chosen, each with a green rule: it came back.
export default function Incidents() {
  const { t, i18n } = useTranslation();
  const live = useLive();
  const now = useNow();
  const tz = useTimeZone();
  // The period, the search and the severity are in the URL, as Insights' are, so an incident
  // opened from the list and a way back find the list as it was.
  const [params, setParams] = useSearchParams();
  useEffect(() => rememberList("/incidents", params.toString()), [params]);
  const state = useMemo(() => readIncidentsState(params), [params]);
  const { range, search, severity, view } = state;
  const set = (next: Partial<IncidentsState>) => setParams(writeIncidentsState({ ...state, ...next }), { replace: true });
  // A minute's precision keeps the query key, and so the cache, stable between renders.
  const [from, to] = bounds(range, Math.floor(now / 60_000) * 60_000);
  const since = from.toISOString();
  const until = "preset" in range || !range.to ? "" : to.toISOString();
  const open = useQuery({
    queryKey: ["incidents", "open"],
    queryFn: () => get<IncidentSummary[]>("/incidents?state=open"),
    refetchInterval: refetchEvery(live),
  });
  const recent = useQuery({
    queryKey: ["incidents", "resolved", since.slice(0, 16), until.slice(0, 16)],
    queryFn: () =>
      get<Resolved[]>(`/incidents?state=resolved&since=${encodeURIComponent(since)}${until ? `&until=${encodeURIComponent(until)}` : ""}&limit=${RESOLVED_CAP}`),
    select: (list) => list.filter((i) => !i.resolved_at || Date.parse(i.resolved_at) <= to.getTime()),
    enabled: view === "list",
    refetchInterval: refetchEvery(live),
  });
  // The timeline view asks for every incident that touched the period, open or not, and builds
  // the events from them.
  const touched = useQuery({
    queryKey: ["incidents", "touched", since.slice(0, 16), until.slice(0, 16)],
    queryFn: () =>
      get<IncidentSnapshot[]>(`/incidents?state=all&since=${encodeURIComponent(since)}${until ? `&until=${encodeURIComponent(until)}` : ""}&limit=${RESOLVED_CAP}`),
    enabled: view === "timeline",
    refetchInterval: refetchEvery(live),
  });
  const events = useMemo(
    () => (touched.data ? periodEvents(touched.data.filter((i) => matchesFilter(i, search, severity)), from, until ? to : null) : []),
    // from and to are fixed by the minute-precise `since` and `until`
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [touched.data, search, severity, since, until],
  );
  const all = recent.data;
  const shown = useMemo(() => resolvedList(all ?? [], search, severity), [all, search, severity]);

  return (
    <div className={s.page}>
      <div className={s.titleRow}>
        <h1 className={s.title}>{t("nav.incidents")}</h1>
        <Segmented<IncidentsState["view"]>
          label={t("incidents.view")}
          value={view}
          onChange={(v) => set({ view: v })}
          options={[
            { value: "list", label: t("incidents.view_list") },
            { value: "timeline", label: t("incidents.view_timeline") },
          ]}
        />
      </div>
      <SettlingLine />
      <section className={s.panel} aria-labelledby="open">
        <div className={s.head}>
          <h2 id="open">{t("overview.open_incidents")}</h2>
          <span className={s.hint}>{t("overview.alerts_order")}</span>
        </div>
        {open.isPending ? (
          <p className={s.calm} role="status">
            {t("common.loading")}
          </p>
        ) : !open.data?.length ? (
          <p className={s.calm}>{t("incidents.none_open")}</p>
        ) : (
          <ol className={s.alerts}>
            {[...open.data].sort(bySeverity).map((i) => (
              <AlertCard key={i.id} incident={i} />
            ))}
          </ol>
        )}
      </section>
      <section className={s.panel} aria-labelledby="recent">
        <div className={s.head}>
          <h2 id="recent">{view === "timeline" ? t("incidents.timeline_title") : t("incidents.recent")}</h2>
          <div className={s.tools}>
            {view === "timeline" && touched.data && <span className={s.hint}>{t("timeline24.summary", { count: events.length })}</span>}
            {view === "list" && all && (
              <span className={s.hint}>
                {shown.length === all.length
                  ? t("incidents.recent_count", { count: all.length })
                  : t("incidents.recent_of", { shown: shown.length, all: all.length })}
                {" · "}
                {t("incidents.order")}
              </span>
            )}
            <RangePicker value={range} onChange={(r) => set({ range: r })} />
          </div>
        </div>
        <div className={s.filters}>
          <input
            type="search"
            value={search}
            placeholder={t("overview.search")}
            aria-label={t("overview.search")}
            onChange={(e) => set({ search: e.target.value })}
          />
          <Segmented<IncidentsState["severity"]>
            label={t("incidents.severity")}
            value={severity}
            onChange={(v) => set({ severity: v })}
            options={[{ value: "", label: t("incidents.any_severity") }, ...severities.map((v) => ({ value: v, label: t("severity." + v) }))]}
          />
        </div>
        {(view === "timeline" ? touched.data : all)?.length === RESOLVED_CAP && <p className={s.notice}>{t("incidents.capped", { count: RESOLVED_CAP })}</p>}
        {view === "timeline" ? (
          touched.isPending ? (
            <p className={s.calm} role="status">
              {t("common.loading")}
            </p>
          ) : events.length === 0 ? (
            <p className={s.calm}>{search || severity ? t("overview.no_match") : t("incidents.none_events")}</p>
          ) : (
            <IncidentTimeline key={`${since.slice(0, 16)}${until.slice(0, 16)}${search}${severity}`} events={events} tz={tz} now={now} />
          )
        ) : !all?.length ? (
          <p className={s.calm}>{t("incidents.none_recent")}</p>
        ) : shown.length === 0 ? (
          <p className={s.calm}>{t("overview.no_match")}</p>
        ) : (
          <ol className={s.resolved}>
            {shown.map((i) => (
              <li key={i.id}>
                <Link to={`/incidents/${i.id}`} className={s.resolvedRow}>
                  <time dateTime={i.resolved_at ?? undefined} title={i.resolved_at ? formatTime(i.resolved_at, i18n.language, tz) : undefined}>
                    {i.resolved_at && shortTime(i.resolved_at, i18n.language, tz)}
                  </time>
                  <span className={s.resolvedSev}>{t("severity." + i.severity)}</span>
                  <span className={s.resolvedWhat}>
                    <b>{titleOf(i)}</b>
                    {i.closing || i.reason}
                  </span>
                  <span className={s.resolvedFor}>
                    {closedFor(i, t)}
                  </span>
                </Link>
              </li>
            ))}
          </ol>
        )}
      </section>
    </div>
  );
}

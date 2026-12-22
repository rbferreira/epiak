// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { Trans, useTranslation } from "react-i18next";
import { Link } from "react-router";
import { get, post } from "../api/client";
import { refetchEvery, useLive } from "../api/live";
import { can, useMe } from "../api/session";
import { Mark } from "../components/Mark";
import { bySeverity, severityTone } from "../components/Status";
import { Since, useTimeZone } from "../components/Time";
import { useNow } from "../components/useNow";
import { useAlertsNow } from "../components/useAlertsNow";
import { fetchHostMetrics } from "./host-metrics";
import { ForecastPanel, ForecastText, useForecasts } from "./Forecasts";
import { alertAction, CALM_UNDER, checkCounter, lastEnded, nearestForecast, severitySplit, watched, type ResolvedIncident } from "./overviewModel";
import { forecastWhen, type Forecast } from "./forecast-data";
import { activeAlerts, type IncidentSummary, type Overview as Data, type OverviewRow } from "./overview-data";
import { Timeline } from "./Timeline";
import { NetworkScore } from "./HealthScore";
import { SettlingLine } from "./Settling";
import { restartCounterKey } from "./settlingModel";
import { useSummary } from "../api/knowledge";
import s from "./Overview.module.css";

// The gauges and the chart load their code (uPlot) only when hosts send metrics.
const Fleet = lazy(() => import("./Fleet"));

// Alerts listed at first, then (see more) up to ALERTS, then "see all" on the incidents screen.
const FIRST_ALERTS = 6;
const ALERTS = 20;

// Overview is the first screen (spec 007, FR-005): what is open, what happened, then the numbers
// of the hosts that send metrics. The hosts themselves have their own screen (Hosts).
export default function Overview() {
  const { t } = useTranslation();
  const live = useLive();
  const me = useMe().data;
  const q = useQuery({
    queryKey: ["overview"],
    queryFn: () => get<Data>("/overview"),
    refetchInterval: refetchEvery(live),
  });
  const forecasts = useForecasts();
  const metrics = useQuery({
    queryKey: ["host-metrics"],
    queryFn: ({ signal }) => fetchHostMetrics(signal),
    refetchInterval: 60_000,
    staleTime: 30_000,
    retry: 0,
  });

  const data = q.data;
  if (q.isPending) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  if (!data) {
    return (
      <p className={s.error} role="alert">
        {t("overview.load_failed")}
      </p>
    );
  }
  if (data.objects.length === 0) return <FirstSteps admin={can(me, "admin")} />;

  const m = metrics.data;
  return (
    <div className={s.page}>
      <h1 className="visually-hidden">{t("nav.overview")}</h1>
      <SettlingLine />
      <Counters data={data} />
      <NetworkScore />
      {can(me, "operator") && <ToReview />}
      <div className={s.pair}>
        <Alerts incidents={data.incidents} rows={data.objects} checks={data.checks} forecasts={forecasts.data ?? []} />
        <Timeline />
      </div>
      <ForecastPanel forecasts={forecasts.data ?? []} />
      {m && m.size > 0 && (
        <Suspense fallback={null}>
          <Fleet metrics={m} hosts={data.objects.filter((o) => o.kind === "host").length} />
        </Suspense>
      )}
    </div>
  );
}

// ToReview is the number of knowledge drafts waiting (spec 009, FR-011): neutral, as it is not a
// problem, and only for those who can review them.
function ToReview() {
  const { t } = useTranslation();
  const n = useSummary(true).data?.drafts ?? 0;
  if (n === 0) return null;
  return (
    <p className={s.review}>
      <Link to="/knowledge?view=drafts">{t("knowledge.to_review", { count: n })}</Link>
    </p>
  );
}

const severities = ["critical", "high", "medium"] as const;

// Counters is the first row (DESIGN.md §4): a severity with something open shows its number in
// color; everything else is gray.
function Counters({ data }: { data: Data }) {
  const { t } = useTranslation();
  const hosts = data.objects.filter((o) => o.kind === "host");
  const checks = checkCounter(data);
  const upHosts = hosts.filter((h) => h.state === "up").length;
  const maintenance = data.counts.maintenance ?? 0;
  const restarting = data.counts.restarting ?? 0;
  const restartLabel = restartCounterKey(data.objects.filter((o) => o.state === "restarting").map((o) => o.restart_kind));
  const disabled = data.counts.disabled ?? 0;
  return (
    <section className={s.counters} aria-label={t("counters.title")}>
      {severities.map((sev) => {
        const open = data.incidents.filter((i) => i.severity === sev);
        const first = open[0];
        return (
          <div key={sev} className={s.counter} data-severity={open.length ? sev : undefined}>
            <span className={s.label}>{t("counters." + sev)}</span>
            <span className={s.value}>
              <span className={open.length ? s.big : `${s.big} ${s.zero}`}>{open.length}</span>
              {open.length === 1 && first && <span className={s.context}>{first.title || first.root_name}</span>}
              {open.length > 1 && <span className={s.context}>{t("counters.incidents", { count: open.length })}</span>}
            </span>
          </div>
        );
      })}
      <Link to="/hosts" className={`${s.counter} ${s.counterLink}`}>
        <span className={s.label}>{t("counters.hosts_up")}</span>
        <span className={s.value}>
          <span className={s.big}>{upHosts}</span>
          <span className={s.of}>/ {hosts.length}</span>
        </span>
      </Link>
      {checks.all > 0 && (
        <div className={s.counter}>
          <span className={s.label}>{t("counters.checks_ok")}</span>
          <span className={s.value}>
            <span className={s.big}>{checks.up}</span>
            <span className={s.of}>/ {checks.all}</span>
          </span>
        </div>
      )}
      <div className={s.counter}>
        <span className={s.label}>{t("counters.maintenance")}</span>
        <span className={s.value}>
          <span className={maintenance ? s.big : `${s.big} ${s.zero}`}>{maintenance}</span>
        </span>
      </div>
      {restarting > 0 && (
        <div className={s.counter}>
          <span className={s.label}>{t(restartLabel)}</span>
          <span className={s.value}>
            <span className={s.big}>{restarting}</span>
          </span>
        </div>
      )}
      {disabled > 0 && (
        <div className={s.counter}>
          <span className={s.label}>{t("counters.disabled")}</span>
          <span className={s.value}>
            <span className={s.big}>{disabled}</span>
          </span>
        </div>
      )}
    </section>
  );
}

// Alerts lists what is open, most severe first (FR-006), with "I'm on it" for whoever may take it.
function Alerts({ incidents, rows, checks, forecasts }: { incidents: IncidentSummary[]; rows: OverviewRow[]; checks: number | undefined; forecasts: Forecast[] }) {
  const { t } = useTranslation();
  const now = useAlertsNow(incidents);
  const sorted = useMemo(() => activeAlerts(incidents, now).sort(bySeverity), [incidents, now]);
  const split = useMemo(() => severitySplit(sorted), [sorted]);
  const [all, setAll] = useState(false);
  const listed = sorted.slice(0, ALERTS);
  const shown = all ? listed : listed.slice(0, FIRST_ALERTS);
  // A seen row leaves by itself (spec 117). If the keyboard was on it, it goes to the list's title
  // instead of falling to the top of the page.
  const title = useRef<HTMLHeadingElement>(null);
  const inside = useRef(false);
  useEffect(() => {
    if (inside.current && document.activeElement === document.body) title.current?.focus({ preventScroll: true });
    inside.current = false;
  }, [sorted.length]);
  return (
    <section
      className={s.panel}
      aria-labelledby="alerts-title"
      onFocus={() => (inside.current = true)}
      onBlur={(e) => {
        if (e.relatedTarget) inside.current = false; // it went somewhere: nothing to bring back
      }}
    >
      <div className={s.head}>
        <h2 id="alerts-title" ref={title} tabIndex={-1}>
          {t("overview.alerts_title")}
        </h2>
        {split ? (
          <Mark mono title={t("overview.alerts_order")}>
            {split.counts.map((c) => t("alerts.split." + c.severity, { count: c.count })).join(" · ")}
          </Mark>
        ) : (
          <span className={s.hint}>{t("overview.alerts_order")}</span>
        )}
      </div>
      {sorted.length === 0 ? (
        <p className={s.calm}>{t("overview.no_alerts")}</p>
      ) : (
        <ol className={s.alerts}>
          {shown.map((i) => (
            <AlertCard key={i.id} incident={i} rows={rows} />
          ))}
        </ol>
      )}
      {sorted.length <= CALM_UNDER && <CalmFacts rows={rows} checks={checks} forecasts={forecasts} />}
      {listed.length > FIRST_ALERTS && (
        <button type="button" className={s.seeMore} aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? t("overview.see_less") : t("overview.see_more", { count: listed.length - FIRST_ALERTS })}
        </button>
      )}
      <div className={s.foot}>
        <Link to="/incidents" className={s.footLink}>
          {sorted.length > ALERTS ? t("overview.all_alerts", { count: sorted.length }) : t("overview.incident_list")}
        </Link>
      </div>
    </section>
  );
}

export function AlertCard({ incident: i, rows = [] }: { incident: IncidentSummary; rows?: OverviewRow[] }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const now = useNow();
  const me = useMe().data;
  const qc = useQueryClient();
  const ack = useMutation({
    mutationFn: () => post(`/incidents/${i.id}/ack`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["overview"] }),
  });
  const action = alertAction(i, rows);
  const hm = (iso: string) =>
    new Intl.DateTimeFormat(i18n.language, { hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone: tz }).format(new Date(iso));
  // An info incident is seen, not taken (spec 117): its words differ, nothing else of the row.
  const info = i.severity === "info";
  const ownerTitle = i.acknowledged_by
    ? i.acknowledged_at
      ? t(info ? "overview.seen_since" : "overview.taken_since", { name: i.acknowledged_by, time: hm(i.acknowledged_at) })
      : t(info ? "overview.seen" : "overview.taken", { name: i.acknowledged_by })
    : undefined;
  return (
    <li className={s.alert} data-severity={i.severity}>
      <span className={s.alertSev}>
        <Mark
          tone={severityTone(i.severity)}
          dot
          upper={i.severity === "critical" || i.severity === "high"}
          data-severity={i.severity}
        >
          {t("severity." + i.severity)}
        </Mark>
      </span>
      <div className={s.alertWhat}>
        <Link to={`/incidents/${i.id}`} className={s.alertName}>
          {i.title || i.root_name}
        </Link>
        {i.reason && <span className={s.reason}>{i.reason}</span>}
        {i.cause && (
          <p className={s.cause}>
            <span className={s.causeLabel}>{t("overview.cause")}</span> {i.cause}
          </p>
        )}
        {(i.impacted_count > 0 || i.maintenance) && (
          <span className={s.alertTags}>
            {i.impacted_count > 0 && <Mark mono>{t("overview.impacted", { count: i.impacted_count })}</Mark>}
            {i.maintenance && <Mark>{t("state.maintenance")}</Mark>}
          </span>
        )}
      </div>
      <div className={s.alertTime}>
        <span className={s.alertDur}>
          <Since iso={i.opened_at} now={now} />
        </span>
        <span className={s.alertSince}>{t("overview.since_time", { time: hm(i.opened_at) })}</span>
      </div>
      <div className={s.alertOwner}>
        {i.acknowledged_by ? (
          <Mark mono verbatim title={ownerTitle} aria-label={ownerTitle}>
            {info ? ownerTitle : i.acknowledged_at ? t("overview.owner_since", { name: i.acknowledged_by, time: hm(i.acknowledged_at) }) : t("overview.taken", { name: i.acknowledged_by })}
          </Mark>
        ) : info ? null : (
          <Mark tone={severityTone(i.severity)} pulse>
            {t("overview.nobody")}
          </Mark>
        )}
      </div>
      <div className={s.alertAct}>
        {!i.acknowledged_by && can(me, "operator") ? (
          <button type="button" className={s.take} onClick={() => ack.mutate()} aria-busy={ack.isPending} disabled={ack.isPending} title={t(info ? "incident.seen_hint" : "incident.ack_hint")}>
            {t(info ? "incident.seen" : "incident.ack")}
          </button>
        ) : (
          <Link to={`/incidents/${i.id}`} className={s.openBtn}>
            {t("overview.open_incident")}
          </Link>
        )}
        {action && (
          <Link to={action.to} className={s.openBtn}>
            {t("overview.action_" + action.kind)}
          </Link>
        )}
      </div>
      {ack.isError && (
        <p className={s.error} role="alert">
          {(ack.error as Error).message}
        </p>
      )}
    </li>
  );
}

// CalmFacts fills the Alerts panel under few alerts, or none, with what is true and useful: how long
// it has been since the last incident and which it was, what runs out next, and how much is watched.
// Plain type, no illustration and no green: a calm state is not a prize (spec 083, DESIGN.md §4).
function CalmFacts({ rows, checks, forecasts }: { rows: OverviewRow[]; checks: number | undefined; forecasts: Forecast[] }) {
  const { t } = useTranslation();
  const now = useNow();
  const resolved = useQuery({
    queryKey: ["incidents", "last-resolved"],
    queryFn: () => get<ResolvedIncident[]>("/incidents?state=resolved&sort=resolved&limit=20"),
    staleTime: 60_000,
    retry: 0,
  });
  const last = lastEnded(resolved.data ?? []);
  const next = nearestForecast(forecasts);
  const when = next ? forecastWhen(next) : null;
  const n = watched(rows, checks);
  return (
    <dl className={s.facts}>
      {resolved.isSuccess && (
        <div className={s.fact}>
          <dt>{t("overview.calm_last")}</dt>
          <dd>
            <span className={s.factBig}>{last ? <Since iso={last.at} now={now} /> : "—"}</span>
            <span className={s.factText}>
              {last ? (
                <Link to={`/incidents/${last.id}`} className={s.alertName}>
                  {last.says}
                </Link>
              ) : (
                t("overview.calm_none")
              )}
            </span>
          </dd>
        </div>
      )}
      {next && when && (
        <div className={s.fact}>
          <dt>{t("overview.calm_next")}</dt>
          <dd>
            <span className={s.factBig}>
              {when.kind === "days" ? t("overview.calm_days", { count: when.count }) : t("overview.calm_under_day")}
            </span>
            <span className={s.factText}>
              <Link to={`/hosts/${encodeURIComponent(next.host)}`} className={s.alertName}>
                {next.host}
              </Link>{" "}
              <ForecastText forecast={next} />
            </span>
          </dd>
        </div>
      )}
      <div className={s.fact}>
        <dt>{t("overview.calm_watched")}</dt>
        <dd>
          <span className={s.factBig}>{n.hosts + n.checks}</span>
          <span className={s.factText}>
            {t("overview.calm_hosts", { count: n.hosts })} · {t("overview.calm_checks", { count: n.checks })}
          </span>
        </dd>
      </div>
    </dl>
  );
}

// FirstSteps is the empty overview (FR-017): what to do to get the first host monitored.
function FirstSteps({ admin }: { admin: boolean }) {
  const { t } = useTranslation();
  return (
    <section className={s.first} aria-labelledby="first-steps">
      <h1 id="first-steps">{t("first.heading")}</h1>
      <p className={s.muted}>{t("first.explain")}</p>
      <ol className={s.steps}>
        <li>
          <strong>{t("first.host")}</strong>
          <span>{t("first.host_explain")}</span>
          {admin && <Link to="/hosts/new">{t("first.host_action")}</Link>}
        </li>
        <li>
          <strong>{t("first.channel")}</strong>
          <span>{t("first.channel_explain")}</span>
          {admin && <Link to="/channels/new">{t("first.channel_action")}</Link>}
        </li>
      </ol>
      {!admin && (
        <p className={s.muted}>
          <Trans i18nKey="first.ask_admin" />
        </p>
      )}
    </section>
  );
}

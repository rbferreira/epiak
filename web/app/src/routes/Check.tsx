// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { BackLink } from "../components/BackLink";
import { Heartbeat, useHeartbeats } from "../components/Heartbeat";
import { useQuery } from "@tanstack/react-query";
import { Trans, useTranslation } from "react-i18next";
import { Link, useParams, useSearchParams } from "react-router";
import { Chart } from "../charts/Chart";
import { periods, type PeriodId } from "../charts/host";
import { speedQueries } from "../charts/speed";
import { ApiError, get } from "../api/client";
import { refetchEvery, useLive } from "../api/live";
import { asRuleSeverity } from "../components/problemRule";
import { SeverityBadge } from "../components/Status";
import { useNow } from "../components/useNow";
import { When } from "../components/When";
import { proposals } from "../api/knowledge";
import { KnowledgeSection } from "../components/KnowledgeSection";
import { can, useMe } from "../api/session";
import { MaintenanceControl, MaintenanceNote } from "../components/MaintenanceControl";
import { CheckForm, RemoveCheck, toDraft, type CheckDraft } from "./CheckForm";
import { CheckVantageRows } from "./CheckVantageRows";
import { serverOnly, type Rule, type VantageStatus, type VantageWarning } from "./checkVantagesModel";
import { Fact, HostHeader } from "./HostHeader";
import f from "./Form.module.css";
import { stateKey } from "./timeline-data";
import s from "./Host.module.css";

interface CheckDetail {
  id: number;
  host?: string;
  name: string;
  type: string;
  state: string;
  last_result_at: string | null;
  latency_ms: number | null;
  download_mbps?: number;
  upload_mbps?: number;
  below_plan?: boolean;
  last_error: string;
  interval_s: number;
  timeout_s?: number;
  enabled: boolean;
  vantages?: string[];
  vantage_rule?: Rule;
  vantage_status?: VantageStatus[];
  vantage_warnings?: VantageWarning[];
  // The host whose address the check's runs connect to, when it is not the check's own (spec 116).
  lands_on?: string;
}

interface IncidentRow {
  id: number;
  title?: string;
  root_name?: string;
  severity: string;
  state: string;
  reason: string;
  opened_at: string;
  resolution?: string | null;
}

// mbit writes a measured speed, with the unit.
const mbit = (v: number, lang: string) => `${new Intl.NumberFormat(lang, { maximumFractionDigits: 1 }).format(v)} Mbit/s`;

const quote = (v: string) => `"${v.replaceAll("\\", "\\\\").replaceAll('"', '\\"')}"`;

// Check is a check's page: its state, its last result, its response time and its incidents.
export default function Check() {
  const { id = "" } = useParams();
  const { t, i18n } = useTranslation();
  const live = useLive();
  const now = useNow();
  const [params, setParams] = useSearchParams();
  const period = (periods.find((p) => p.id === params.get("period")) ?? periods[2]).id as PeriodId;
  const periodS = periods.find((p) => p.id === period)?.s ?? 86400;
  const every = refetchEvery(live);
  const me = useMe().data;
  const editing = params.get("edit") === "1";
  const setEditing = (on: boolean) =>
    setParams(
      (q) => {
        const next = new URLSearchParams(q);
        if (on) next.set("edit", "1");
        else next.delete("edit");
        return next;
      },
      { replace: true },
    );
  const check = useQuery({ queryKey: ["check", id], queryFn: () => get<CheckDetail>(`/checks/${encodeURIComponent(id)}`), refetchInterval: every });
  const checkId = Number(id);
  const beats = useHeartbeats(Number.isInteger(checkId) ? [checkId] : []);
  const incidents = useQuery({
    queryKey: ["check", id, "incidents"],
    queryFn: () => get<IncidentRow[]>(`/incidents?object=${encodeURIComponent("check:" + id)}&state=all&limit=10`),
    refetchInterval: every,
  });

  if (check.isPending) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  // A failed refresh keeps the page on hand, form and all; the screens below are for no data at all.
  if (!check.data) {
    if (!(check.error instanceof ApiError && check.error.status === 404)) {
      return (
        <section>
          <p className={s.error} role="alert">
            {t("check.load_failed")}
          </p>
          <button type="button" className={s.secondary} onClick={() => void check.refetch()}>
            {t("common.retry")}
          </button>
        </section>
      );
    }
    return (
      <section>
        <h1>{t("check.not_found")}</h1>
        <Link to="/">{t("notfound.back")}</Link>
      </section>
    );
  }
  const c = check.data;
  const selector = `{check=${quote(c.name)},host=${quote(c.host ?? "")}}`;

  return (
    <article className={s.page}>
      {c.host ? <BackLink to={`/hosts/${encodeURIComponent(c.host)}`} label={c.host} /> : <BackLink to="/" label={t("rail.overview")} />}
      <HostHeader
        name={c.name}
        state={c.enabled ? c.state : "unknown"}
        belowPlan={c.below_plan}
        host={c.host}
        actionsLabel={t("check.header_actions")}
        actions={
          (can(me, "operator") || (can(me, "admin") && c.type !== "local" && !editing)) && (
            <>
              <MaintenanceControl object={"check:" + c.id} name={c.host ? `${c.host}/${c.name}` : c.name} state={c.state} />
              {can(me, "admin") && c.type !== "local" && !editing && (
                <>
                  <button type="button" className={f.secondary} onClick={() => setEditing(true)}>
                    {t("checkform.edit")}
                  </button>
                  <RemoveCheck id={c.id} name={c.name} version={(c as unknown as CheckDraft).version} host={c.host} />
                </>
              )}
            </>
          )
        }
      >
        {c.host && (
          <Fact label={t("check.host")}>
            <Link to={`/hosts/${encodeURIComponent(c.host)}`} className={s.mono}>
              {c.host}
            </Link>
          </Fact>
        )}
        {beats.data && (
          <Fact label={t("beats.title")}>
            <Heartbeat beats={beats.data[String(c.id)]} name={c.name} />
          </Fact>
        )}
        <Fact label={t("check.type")}>{t("checkform.type_" + c.type, { defaultValue: c.type })}</Fact>
        <Fact label={t("check.last_result")}>
          {c.last_result_at ? <When at={c.last_result_at} now={now} exact align="left" /> : "–"}
        </Fact>
        {c.type === "speed" && c.download_mbps !== undefined && <Fact label={t("check.download")}>{mbit(c.download_mbps, i18n.language)}</Fact>}
        {c.type === "speed" && c.upload_mbps !== undefined && <Fact label={t("check.upload")}>{mbit(c.upload_mbps, i18n.language)}</Fact>}
        {c.state === "down" && c.last_error && <Fact label={t("check.error")}>{c.last_error}</Fact>}
      </HostHeader>
      <MaintenanceNote object={"check:" + c.id} name={c.name} state={c.state} />
      {c.lands_on && (
        <p className={s.muted}>
          <Trans
            i18nKey="check.lands_on"
            values={{ host: c.lands_on }}
            components={{ host: <Link to={`/hosts/${encodeURIComponent(c.lands_on)}`} className={s.mono} /> }}
          />
        </p>
      )}
      {can(me, "admin") && c.type === "local" && <p className={s.muted}>{t("checkform.local_note")}</p>}
      {editing && can(me, "admin") && c.type !== "local" && <CheckForm initial={toDraft(c as unknown as CheckDraft)} warnings={c.vantage_warnings} onDone={() => setEditing(false)} />}

      {(!serverOnly(c.vantages) || !!c.vantage_status?.length) && (
        <CheckVantageRows id={c.id} name={c.name} host={c.host} vantages={c.vantages} rule={c.vantage_rule} status={c.vantage_status} periodS={periodS} />
      )}

      <section aria-labelledby="latency" className={s.section}>
        <div className={s.sectionHead}>
          <h2 id="latency" className={s.heading}>
            {t("host.charts")}
          </h2>
          <div className={s.periods} role="group" aria-label={t("host.period")}>
            {periods.map((p) => (
              <button key={p.id} type="button" aria-pressed={p.id === period} onClick={() =>
                  setParams(
                    (q) => {
                      const next = new URLSearchParams(q);
                      next.set("period", p.id);
                      return next;
                    },
                    { replace: true },
                  )
                }>
                {t("period." + p.id)}
              </button>
            ))}
          </div>
        </div>
        {/* A speed check answers once every few hours: its response time would be a few dots, and its speed chart says more (#277). */}
        {c.type !== "speed" && (
          <Chart
            title={t("check.response_time")}
            queries={[{ expr: `epiak_check_latency_seconds${selector}` }]}
            unit="seconds"
            periodS={periodS}
            height={200}
            events={{ object: `check:${c.id}` }}
            baseline
          />
        )}
        {c.type === "speed" && (
          <Chart
            title={t("check.speed_title", { name: t("check.speed") })}
            queries={speedQueries(c)}
            unit="mbit"
            periodS={periodS}
            height={200}
            events={{ object: `check:${c.id}` }}
          />
        )}
        <Chart
          title={t("check.results")}
          queries={[{ expr: `epiak_check_up${selector}`, label: "check.results_series" }]}
          unit="none"
          periodS={periodS}
          height={120}
          events={{ object: `check:${c.id}` }}
        />
        <p className={s.muted}>{t("check.results_explain")}</p>
      </section>

      <KnowledgeSection object={"check:" + c.id} offered={proposals("check:" + c.id, c.host ? { name: c.host } : undefined)} />

      <section aria-labelledby="incidents" className={s.section}>
        <h2 id="incidents" className={s.heading}>
          {t("host.incidents")}
        </h2>
        {incidents.isPending ? (
          <p className={s.muted} role="status">
            {t("common.loading")}
          </p>
        ) : incidents.isError && !incidents.data ? (
          <p className={s.error} role="alert">
            {t("common.load_failed")}
          </p>
        ) : !incidents.data?.length ? (
          <p className={s.muted}>{t("host.no_incidents")}</p>
        ) : (
          <ul className={`${s.list} ${s.incidents}`}>
            {incidents.data.map((i) => {
              const title = i.title || i.root_name || i.reason;
              const sub = i.reason && i.reason !== title ? i.reason : null;
              return (
                <li key={i.id} className={s.incRow} data-rule={i.state === "resolved" ? "resolved" : asRuleSeverity(i.severity)}>
                  <SeverityBadge severity={i.severity} resolved={i.state === "resolved"} />
                  <span className={s.incBody}>
                    <Link to={`/incidents/${i.id}`} className={s.incTitle}>
                      {title}
                    </Link>
                    {sub && <span className={s.incReason}>{sub}</span>}
                  </span>
                  <span className={s.incState}>{t(stateKey(i))}</span>
                  <When at={i.opened_at} now={now} since />
                </li>
              );
            })}
          </ul>
        )}
      </section>
    </article>
  );
}

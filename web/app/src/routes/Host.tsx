// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { BackLink } from "../components/BackLink";
import * as Dialog from "@radix-ui/react-dialog";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useCallback, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams, useSearchParams } from "react-router";
import { Chart } from "../charts/Chart";
import { Pin } from "../charts/Pin";
import { format } from "../charts/query";
import { speedQueries } from "../charts/speed";
import { groupCharts, hostPlotHeight, periods, toQueries, type PackageChart, type PeriodId } from "../charts/host";
import { ApiError, get, post } from "../api/client";
import { serverNow } from "../api/clock";
import { refetchEvery, useLive } from "../api/live";
import { can, useMe } from "../api/session";
import { AgentUninstall } from "../components/AgentUninstall";
import { CopyText } from "../components/CopyText";
import { Heartbeat, useHeartbeats } from "../components/Heartbeat";
import { MaintenanceControl, MaintenanceNote, MaintenanceRow } from "../components/MaintenanceControl";
import { Segmented } from "../components/Segmented";
import { TimeZoneNote } from "../components/TimeZoneNote";
import { LabelChip } from "../components/LabelChip";
import { asRuleSeverity } from "../components/problemRule";
import { SeverityBadge, StateBadge } from "../components/Status";
import { HostPorts } from "../components/HostPorts";
import { HostServices } from "../components/HostServices";
import { dayTime, useTimeZone } from "../components/Time";
import { useNow } from "../components/useNow";
import { When } from "../components/When";
import { proposals } from "../api/knowledge";
import { KnowledgeSection } from "../components/KnowledgeSection";
import { BulkBar } from "../forms/BulkBar";
import { AgentAllows } from "./AgentAllows";
import { CheckForm, defaultsFor } from "./CheckForm";
import { HostForm, RemoveHost } from "./HostForm";
import { HostHeader, Fact } from "./HostHeader";
import { HostContainers } from "./HostContainers";
import { HostHealth } from "./HostHealth";
import { HostScoreFact } from "./HealthScore";
import { RenameHost } from "./HostRename";
import { DisableHost, StoppedNormal } from "./HostSwitches";
import { HostMetricsAll } from "./HostMetricsAll";
import { HostPresence } from "./HostPresence";
import { ForecastText, useForecasts } from "./Forecasts";
import { HostThresholds } from "./HostThresholds";
import { HostMatches } from "../components/HostMatches";
import { HostTraffic } from "./HostTraffic";
import { AskAgent } from "../components/AskAgent";
import { useAgent } from "../api/agent";
import { PackageChoice } from "./PackageChoice";
import { noPackageKind } from "./host-package";
import { fetchTemperature } from "./host-temperature";
import f from "./Form.module.css";
import { stateKey } from "./timeline-data";
import s from "./Host.module.css";

interface HostView {
  name: string;
  address: string;
  labels: Record<string, string>;
  depends_on: string[];
  host_check: string | null;
  state: string;
  package: string | null;
  package_chosen_by: "auto" | "admin";
  version: number;
  disabled: boolean; // spec 020: kept, but not monitored
  stopped_normal: boolean; // spec 020: its machine is normally off
  charts?: PackageChart[];
  proxmox?: { cluster: string; id: string; created: boolean } | null;
  coolify?: { instance: string; id: string; created: boolean } | null;
  plugin?: { plugin: string; id: string; created: boolean } | null;
  suggestion?: "add_proxmox_cluster" | "update_agent";
  hosted_on?: string[]; // what it runs on, nearest first
  epiak_runs_here?: boolean; // spec 111: Epiak's own host
}

interface CheckView {
  id: number;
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
  timeout_s: number;
  enabled: boolean;
}

interface AgentView {
  version: string;
  behind: boolean;
  connected: boolean;
  can_uninstall: boolean;
  last_seen_at: string | null;
  buffer: string;
  update: string | null;
}

interface IncidentRow {
  id: number;
  title?: string;
  root_name?: string;
  severity: string;
  state: string;
  reason: string;
  opened_at: string;
  resolved_at: string | null;
  resolution?: string | null;
}

interface Action {
  name: string;
  timeout_s: number;
}

interface Run {
  id: number;
  state: string;
  exit_code: number | null;
  output: string;
}

// Host is a host's page (US3): how it is, what checks it, its agent, its incidents and its charts.
const noneEmpty = new Set<string>();

export default function Host() {
  const { name = "" } = useParams();
  const { t, i18n } = useTranslation();
  const live = useLive();
  const me = useMe().data;
  const agentOn = !!useAgent().data?.on;
  const now = useNow();
  const tz = useTimeZone();
  const [params, setParams] = useSearchParams();
  // Opens on the last hour, live: the chart follows the minute (Chart.tsx), and the page refetches.
  const period = (periods.find((p) => p.id === params.get("period")) ?? periods[0]).id as PeriodId;
  const periodS = periods.find((p) => p.id === period)?.s ?? 86400;
  // "charts" (the package's, in sections) or "all": every metric the host has (spec 031).
  const view = params.get("view") === "all" ? "all" : "charts";
  // The charts with nothing to show are left out; a new period may have something, so they start over.
  const [emptyIn, setEmptyIn] = useState<{ period: string; ids: Set<string> }>({ period, ids: new Set() });
  // Another period starts with no chart known empty: one that had nothing an hour ago may have now.
  if (emptyIn.period !== period) setEmptyIn({ period, ids: new Set() });
  const empty = emptyIn.period === period ? emptyIn.ids : noneEmpty;
  const enc = encodeURIComponent(name);
  const every = refetchEvery(live);

  const host = useQuery({ queryKey: ["host", name], queryFn: () => get<HostView>(`/hosts/${enc}`), refetchInterval: every });
  const checks = useQuery({ queryKey: ["host", name, "checks"], queryFn: () => get<CheckView[]>(`/checks?host=${enc}`), refetchInterval: every });
  // The last results of the host's checks, one request for the whole list (spec 083).
  const beats = useHeartbeats((checks.data ?? []).filter((c) => c.enabled).map((c) => c.id));
  const agent = useQuery({
    queryKey: ["host", name, "agent"],
    queryFn: async () => {
      try {
        return await get<AgentView>(`/hosts/${enc}/agent`);
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) return null;
        throw e;
      }
    },
    refetchInterval: every,
  });
  const incidents = useQuery({
    queryKey: ["host", name, "incidents"],
    queryFn: () => get<IncidentRow[]>(`/incidents?object=${encodeURIComponent("host:" + name)}&state=all&limit=10`),
    refetchInterval: every,
  });
  // The temperature of the host itself or, failing that, of the machine under it (spec 013).
  const chain = [name, ...(host.data?.hosted_on ?? [])];
  const temperature = useQuery({
    queryKey: ["host", name, "temperature", chain.join("/")],
    queryFn: ({ signal }) => fetchTemperature(chain, signal),
    enabled: host.isSuccess,
    refetchInterval: 60_000,
    staleTime: 30_000,
    retry: 0,
  });
  // Spec 056: this host's imminent predictions, a line each in the header; never an alert.
  const forecasts = useForecasts(name);
  const editing = params.get("edit") === "1";
  const [adding, setAdding] = useState(false);
  const [picked, setPicked] = useState<Set<number>>(new Set());
  const setEditing = (on: boolean) =>
    setParams(
      (p) => {
        const next = new URLSearchParams(p);
        if (on) next.set("edit", "1");
        else next.delete("edit");
        return next;
      },
      { replace: true },
    );
  const markEmpty = useCallback(
    (id: string) => setEmptyIn((prev) => (prev.period === period && prev.ids.has(id) ? prev : { period, ids: new Set(prev.period === period ? prev.ids : []).add(id) })),
    [period],
  );

  if (host.isPending) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  // A failed refresh keeps the page on hand, form and all; the screens below are for no data at all.
  if (!host.data) {
    if (!(host.error instanceof ApiError && host.error.status === 404)) {
      return (
        <section>
          <p className={s.error} role="alert">
            {t("host.load_failed")}
          </p>
          <button type="button" className={s.secondary} onClick={() => void host.refetch()}>
            {t("common.retry")}
          </button>
        </section>
      );
    }
    return (
      <section>
        <h1>{t("host.not_found", { name })}</h1>
        <Link to="/">{t("notfound.back")}</Link>
      </section>
    );
  }
  const h = host.data;
  const noPackage = noPackageKind((checks.data ?? []).map((c) => c.type), !!agent.data);
  const all = h.charts ?? [];
  const sections = groupCharts(all, empty);
  // Spec 075, story 5: a speed check brings its chart with it, whatever the host's package.
  const speedChecks = (checks.data ?? []).filter((c) => c.type === "speed" && c.enabled);

  return (
    <article className={s.page}>
      <BackLink to="/hosts" label={t("rail.hosts")} />
      <HostHeader
        name={h.name}
        state={h.state}
        host={h.name}
        address={h.address}
        dependsOn={h.depends_on}
        labels={
          Object.keys(h.labels ?? {}).length > 0 ? (
            <p className={s.labels} aria-label={t("host.labels")}>
              {Object.entries(h.labels).map(([k, v]) => (
                <LabelChip key={k} name={k} value={v} withKey />
              ))}
            </p>
          ) : undefined
        }
        actions={
          agentOn || can(me, "operator") || (can(me, "admin") && !editing) ? (
            <>
              <AskAgent host={h.name} />
              {(can(me, "operator") || (can(me, "admin") && !editing)) && (
                <MaintenanceControl object={"host:" + h.name} name={h.name} state={h.state} stoppedNormal={h.stopped_normal} />
              )}
              {can(me, "admin") && !editing && (
                <>
              <button type="button" className={f.secondary} onClick={() => setEditing(true)}>
                {t("hostform.edit")}
              </button>
              <RenameHost host={h.name} version={h.version} />
              <DisableHost host={h} />
              <RemoveHost
                host={h.name}
                version={h.version}
                checks={checks.data?.length ?? 0}
                disabled={h.disabled}
                proxmox={!!h.proxmox}
                reader={h.proxmox ? t("host.reader_proxmox", { name: h.proxmox.cluster }) : h.coolify ? t("host.reader_coolify", { name: h.coolify.instance }) : h.plugin ? t("host.reader_plugin", { name: h.plugin.plugin }) : undefined}
              />
                </>
              )}
            </>
          ) : undefined
        }
      >
        <Fact label={t("host.package")}>
          <span>
            {h.package ? t("package." + h.package) : t(noPackage === "none" ? "host.no_package" : "host.no_package_" + noPackage)}
            <span className={s.muted}> · {t("host.package_by_" + h.package_chosen_by)}</span>
          </span>
          {can(me, "admin") && (
            <PackageChoice
              host={h.name}
              version={h.version}
              current={h.package_chosen_by === "auto" ? "auto" : h.package === "linux" || h.package === "windows" ? h.package : "none"}
              noPackage={noPackage}
            />
          )}
        </Fact>
        {h.coolify && (
          <Fact label={t("host.coolify")}>
            <span>{h.coolify.id}</span>
            <span className={s.muted}>{t(h.coolify.created ? "host.coolify_created" : "host.coolify_adopted", { instance: h.coolify.instance })}</span>
          </Fact>
        )}
        {h.plugin && (
          <Fact label={t("host.plugin")}>
            <span>{h.plugin.id}</span>
            <span className={s.muted}>{t(h.plugin.created ? "host.plugin_created" : "host.plugin_adopted", { plugin: h.plugin.plugin })}</span>
          </Fact>
        )}
        {h.proxmox && (
          <Fact label={t("host.proxmox")}>
            <span>{h.proxmox.id}</span>
            <span className={s.muted}>{t(h.proxmox.created ? "host.proxmox_created" : "host.proxmox_adopted", { cluster: h.proxmox.cluster })}</span>
          </Fact>
        )}
        {can(me, "admin") && !editing ? (
          <Fact label={t("hostswitch.stopped_normal")}>
            <StoppedNormal host={h} />
          </Fact>
        ) : (
          h.stopped_normal && (
            <Fact label={t("hostswitch.stopped_normal")}>{t("hostswitch.stopped_normal_on")}</Fact>
          )
        )}
        {h.epiak_runs_here && (
          <Fact label={t("host.epiak")} title={t("host.epiak_here_tip")}>
            {t("host.epiak_here")}
          </Fact>
        )}
        <HostScoreFact host={h.name} />
        {temperature.data && (
          <Fact
            label={temperature.data.host === name ? t("host.temperature") : t("host.temperature_host")}
            title={temperature.data.host === name ? undefined : t("host.temperature_host_tip", { host: temperature.data.host })}
          >
            {temperature.data.host !== name && (
              <Link to={`/hosts/${encodeURIComponent(temperature.data.host)}`}>{temperature.data.host}</Link>
            )}
            <span>{format(temperature.data.value, "celsius", i18n.language)}</span>
            {temperature.data.chip && <span className={s.muted}>{temperature.data.chip}</span>}
          </Fact>
        )}
        {forecasts.data && forecasts.data.length > 0 && (
          <Fact label={t("forecast.title")}>
            {forecasts.data.map((f) => (
              <span key={`${f.mountpoint}/${f.threshold}`}>
                <ForecastText forecast={f} />
              </span>
            ))}
          </Fact>
        )}
        <Fact label={t("host.agent")}>
          {agent.data
            ? agent.data.connected
              ? t("host.agent_connected", { version: agent.data.version })
              : t("host.agent_silent", {
                  version: agent.data.version,
                  when: agent.data.last_seen_at ? dayTime(agent.data.last_seen_at, i18n.language, tz, now) : "–",
                })
            : t("host.no_agent")}
        </Fact>
      </HostHeader>
      <>
        {editing && can(me, "admin") && (
          <HostForm host={h} checks={(checks.data ?? []).map((c) => c.name)} onDone={() => setEditing(false)} />
        )}
        {h.disabled && <p className={s.suggestion}>{t("hostswitch.banner")}</p>}
        <MaintenanceNote object={"host:" + h.name} name={h.name} state={h.state} stoppedNormal={h.stopped_normal} />
        <HostTraffic name={h.name} admin={can(me, "admin")} />
        {can(me, "admin") && <HostMatches host={h.name} />}
        {h.suggestion === "add_proxmox_cluster" && can(me, "admin") && (
          <p className={s.suggestion}>
            {t("host.suggest_proxmox")} <Link to="/proxmox/new">{t("overview.add_cluster")}</Link>
          </p>
        )}
      </>

      <HostHealth host={h.name} />
      <HostPorts host={h.name} operator={can(me, "operator")} />
      <HostServices host={h.name} operator={can(me, "operator")} hasAgent={Boolean(agent.data)} />

      <HostContainers host={h.name} />

      <section aria-labelledby="charts" className={s.section}>
        <div className={s.sectionHead}>
          <h2 id="charts" className={s.heading}>
            {t("host.charts")}
          </h2>
          <Segmented
            dense
            label={t("host.view")}
            value={view}
            options={[
              { value: "charts", label: t("host.view_charts") },
              { value: "all", label: t("host.view_all") },
            ]}
            onChange={(v) =>
              setParams(
                (q) => {
                  const next = new URLSearchParams(q);
                  if (v === "all") next.set("view", "all");
                  else next.delete("view");
                  return next;
                },
                { replace: true },
              )
            }
          />
          {view === "charts" && (
            <Segmented
              dense
              label={t("host.period")}
              value={period}
              options={periods.map((p) => ({ value: p.id, label: t("period." + p.id) }))}
              onChange={(id) =>
                setParams(
                  (q) => {
                    const next = new URLSearchParams(q);
                    next.set("period", id);
                    return next;
                  },
                  { replace: true },
                )
              }
            />
          )}
        </div>
        {view === "charts" && (checks.data ?? []).some((c) => c.type === "ping" && c.enabled) && <HostPresence host={h.name} periodS={periodS} />}
        {view === "charts" && speedChecks.length > 0 && (
          <section aria-labelledby="charts-speed" className={s.chartSection}>
            <h3 id="charts-speed" className={s.subheading}>
              {t("check.speed")}
            </h3>
            <div className={s.grid}>
              {speedChecks.map((c) => (
                <Chart
                  key={c.id}
                  title={t("check.speed_title", { name: c.name })}
                  queries={speedQueries({ ...c, host: h.name })}
                  unit="mbit"
                  periodS={periodS}
                  height={hostPlotHeight}
                  events={{ object: `check:${c.id}` }}
                />
              ))}
            </div>
          </section>
        )}
        {view === "all" ? (
          <HostMetricsAll host={h.name} />
        ) : sections.length === 0 && speedChecks.length === 0 ? (
          <p className={s.muted}>{t("host.no_metrics")}</p>
        ) : (
          sections.map((sec) => (
            <section key={sec.group} aria-labelledby={"charts-" + sec.group} className={s.chartSection}>
              <h3 id={"charts-" + sec.group} className={s.subheading}>
                {t("host.group." + sec.group)}
              </h3>
              <div className={s.grid}>
                {sec.charts.map((c) => (
                  <Chart
                    key={c.id}
                    title={t("chart.host." + c.id)}
                    queries={toQueries(c)}
                    unit={c.unit}
                    periodS={periodS}
                    height={hostPlotHeight}
                    onEmpty={() => markEmpty(c.id)}
                    events={{ object: "host:" + h.name }}
                    baseline
                    actions={<Pin chart={{ title: `${h.name} · ${t("chart.host." + c.id)}`, kind: "host", host: h.name, chart: c.id, period }} />}
                  />
                ))}
              </div>
            </section>
          ))
        )}
      </section>

      <section aria-labelledby="checks" className={s.section}>
        <div className={s.sectionHead}>
          <h2 id="checks" className={s.heading}>
            {t("host.checks", { count: checks.data?.length ?? 0 })}
          </h2>
          {can(me, "admin") && !adding && (
            <button type="button" className={f.secondary} onClick={() => setAdding(true)}>
              {t("checkform.add_title")}
            </button>
          )}
        </div>
        {adding && <CheckForm initial={defaultsFor("ping", h.name)} onDone={() => setAdding(false)} />}
        {picked.size > 0 && (
          <BulkBar
            selected={(checks.data ?? []).filter((c) => picked.has(c.id)).map((c) => ({ key: "check:" + c.id, name: h.name + "/" + c.name }))}
            onDone={() => setPicked(new Set())}
          />
        )}
        <ul className={[s.list, s.checks, can(me, "operator") ? s.pick : ""].join(" ")}>
          {(checks.data ?? []).map((c) => (
            <li key={c.id}>
              {can(me, "operator") && (
                <input
                  type="checkbox"
                  aria-label={t("bulk.select", { name: c.name })}
                  checked={picked.has(c.id)}
                  onChange={(e) =>
                    setPicked((p) => {
                      const next = new Set(p);
                      if (e.target.checked) next.add(c.id);
                      else next.delete(c.id);
                      return next;
                    })
                  }
                />
              )}
              <StateBadge state={c.enabled ? c.state : "unknown"} belowPlan={c.below_plan} host={h.name} />
              <Link to={`/checks/${c.id}`} className={s.mono}>
                {c.name}
              </Link>
              <span className={s.muted}>{c.type}</span>
              <span className={s.beats}>{c.enabled && beats.data && <Heartbeat beats={beats.data[String(c.id)]} name={c.name} />}</span>
              <span className={`${s.muted} ${s.measures}`}>
                {c.latency_ms !== null && `${Math.round(c.latency_ms)} ms`}
                {c.download_mbps !== undefined && ` · ↓ ${Math.round(c.download_mbps)} Mbit/s`}
                {c.upload_mbps !== undefined && ` ↑ ${Math.round(c.upload_mbps)} Mbit/s`}
                {c.state === "down" && c.last_error && ` · ${c.last_error}`}
              </span>
              <MaintenanceRow className={s.full} object={"check:" + c.id} name={c.name} state={c.state} />
            </li>
          ))}
        </ul>
      </section>

      {h.package && <HostThresholds host={h.name} pkg={h.package} admin={can(me, "admin")} />}

      {agent.data && <AgentAllows host={h.name} />}
      {can(me, "operator") && agent.data && <Actions host={h.name} />}
      {can(me, "admin") && <Install host={h.name} hasAgent={!!agent.data} />}
      {can(me, "admin") && agent.data && (
        <section aria-labelledby="remove-agent" className={s.section}>
          <h2 id="remove-agent" className={s.heading}>
            {t("agentremove.heading")}
          </h2>
          <p className={s.muted}>{t("agentremove.intro")}</p>
          <AgentUninstall host={h.name} agent={agent.data} />
        </section>
      )}


      <KnowledgeSection object={"host:" + h.name} offered={proposals("host:" + h.name, h, checks.data ?? [])} />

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
      <TimeZoneNote />
    </article>
  );
}

// Actions are the commands the host's own files allow (spec 003), run by name, by operators.
function Actions({ host }: { host: string }) {
  const { t } = useTranslation();
  const enc = encodeURIComponent(host);
  const list = useQuery({ queryKey: ["host", host, "actions"], queryFn: () => get<Action[]>(`/hosts/${enc}/actions`) });
  const [asked, setAsked] = useState<string | null>(null);
  const [runId, setRunId] = useState<number | null>(null);
  const run = useMutation({
    mutationFn: (action: string) => post<{ id: number }>(`/hosts/${enc}/actions/${encodeURIComponent(action)}/run`),
    onSuccess: (r) => {
      setAsked(null);
      setRunId(r.id);
    },
  });
  const status = useQuery({
    queryKey: ["run", runId],
    queryFn: () => get<Run>(`/action-runs/${runId}`),
    enabled: runId !== null,
    // Stops on an answer that is final; a failed lookup is asked again, but slowly, so a blip does not lose the result.
    refetchInterval: (q) => (q.state.data && q.state.data.state !== "sent" && q.state.data.state !== "running" ? false : q.state.status === "error" ? 5000 : 1000),
  });
  if (!list.data?.length) return null;
  return (
    <section aria-labelledby="actions" className={s.section}>
      <h2 id="actions" className={s.heading}>
        {t("host.actions")}
      </h2>
      <div className={s.actions}>
        {list.data.map((a) => (
          <button key={a.name} type="button" className={s.secondary} onClick={() => setAsked(a.name)}>
            {a.name}
          </button>
        ))}
      </div>
      {status.data && (
        <div className={s.run} role="status">
          <p>{t("run." + status.data.state)}</p>
          {status.data.output && <pre>{status.data.output}</pre>}
        </div>
      )}
      {run.error && <p className={s.error}>{(run.error as Error).message}</p>}
      <Dialog.Root open={asked !== null} onOpenChange={(o) => !o && setAsked(null)}>
        <Dialog.Portal>
          <Dialog.Overlay data-motion="fade" className={s.overlay} />
          <Dialog.Content className={s.dialog}>
            <Dialog.Title>{t("host.run_title", { action: asked, host })}</Dialog.Title>
            <Dialog.Description>{t("host.run_body")}</Dialog.Description>
            <div className={s.dialogButtons}>
              <Dialog.Close className={s.secondary}>{t("common.cancel")}</Dialog.Close>
              <button type="button" className={s.primary} disabled={run.isPending} onClick={() => asked && run.mutate(asked)}>
                {t("host.run")}
              </button>
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </section>
  );
}

// Install gives the one command that installs (or repairs) the host's agent; it is valid once,
// for an hour, so it is shown and not stored (spec 003).
function Install({ host, hasAgent }: { host: string; hasAgent: boolean }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const cmd = useMutation({
    mutationFn: () => post<{ command: string; expires_at: string }>(`/hosts/${encodeURIComponent(host)}/agent/install`),
  });
  return (
    <section aria-labelledby="install" className={s.section}>
      <h2 id="install" className={s.heading}>
        {hasAgent ? t("host.repair_agent") : t("host.install_agent")}
      </h2>
      {cmd.data ? (
        <div className={s.install}>
          <CopyText text={cmd.data.command} />
          <p className={s.muted}>{t("host.install_expires", { time: dayTime(cmd.data.expires_at, i18n.language, tz, serverNow()) })}</p>
        </div>
      ) : (
        <>
          <p className={s.muted}>{t("host.install_explain")}</p>
          <button type="button" className={s.secondary} onClick={() => cmd.mutate()} disabled={cmd.isPending}>
            {t("host.install_button")}
          </button>
        </>
      )}
      {cmd.error && <p className={s.error}>{(cmd.error as Error).message}</p>}
    </section>
  );
}

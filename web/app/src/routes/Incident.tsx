// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { BackLink } from "../components/BackLink";
import * as Dialog from "@radix-ui/react-dialog";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";
import { ApiError, get, post } from "../api/client";
import { serverNow } from "../api/clock";
import { refetchEvery, useLive } from "../api/live";
import { can, useMe } from "../api/session";
import { Chart } from "../charts/Chart";
import { Mark } from "../components/Mark";
import { SeverityBadge, severityTone } from "../components/Status";
import { dayTime, useTimeZone } from "../components/Time";
import { TimeZoneNote } from "../components/TimeZoneNote";
import { useNow } from "../components/useNow";
import { When } from "../components/When";
import { proposals } from "../api/knowledge";
import { KnowledgeSection } from "../components/KnowledgeSection";
import { DiagnosePanel } from "../components/DiagnosePanel";
import { AskAgent } from "../components/AskAgent";
import { InvestigatePanel } from "../components/InvestigatePanel";
import { ProbableCause, type CauseRating, type CauseRatings, type ProbableCauseData } from "../components/ProbableCause";
import { WatchPanel } from "../components/WatchPanel";
import { KernelFaultPanel } from "../components/KernelFaultPanel";
import type { KernelFaultView } from "../components/kernelFaultModel";
import { StopMonitoring } from "../components/HostServices";
import { serviceOfIncident } from "./hostServicesModel";
import { timelineWhat, formatValue, type WatchView } from "../components/watchModel";
import { affected, closedNotResolved, closing, dataStopped, joinClosing, namesText, story, type StoryLine, type StoryNotice } from "./incident-story";
import { formatDuration } from "../forms/fields";
import { duration, stateKey } from "./timeline-data";
import s from "./Incident.module.css";

interface Impact {
  object: string;
  name: string;
  since: string;
  recovered_at: string | null;
}

interface TimelineEvent {
  id?: number;
  at: string;
  kind: string;
  actor: string;
  detail: Record<string, unknown>;
}

export interface IncidentDetail {
  id: number;
  root: string;
  root_name: string;
  // The host the incident is about, whatever its object (#424).
  host?: string;
  severity: string;
  state: string;
  reason: string;
  maintenance: boolean;
  impacted_count: number;
  acknowledged_by: string | null;
  acknowledged_at: string | null;
  opened_at: string;
  resolved_at: string | null;
  resolution: string | null;
  merged_into: number | null;
  title?: string; // MESSAGES.md: the situation, and how it ended in two sentences
  closing?: string;
  closing_tail?: string;
  subject?: string; // who it is about, by kind: "O host web1"
  merged_into_title?: string; // the incident it became part of, by its title
  impacted: Impact[];
  timeline: TimelineEvent[];
  notifications?: StoryNotice[];
  probable_cause?: ProbableCauseData | null;
  cause_rating?: CauseRating | null;
  kernel_fault?: KernelFaultView | null; // spec 121: for a kernel fault incident
  cause_ratings?: CauseRatings; // spec 090: one per author
  watch?: WatchView | null; // spec 090
}

// Durations offered for maintenance from an incident, in minutes.
const durations = [30, 60, 120, 240] as const;

// objectLink is the screen of an incident's object, when it has one.
export function objectLink(key: string): string | null {
  if (key.startsWith("host:")) return "/hosts/" + encodeURIComponent(key.slice(5));
  if (key.startsWith("check:")) return "/checks/" + key.slice(6);
  if (key.startsWith("agent:")) return "/hosts/" + encodeURIComponent(key.slice(6));
  return null;
}

// incidentLinks are the incident page's ways out (#424): its object's own screen when that is not
// its host's, and always the host it is about.
export function incidentLinks(root: string, host: string | undefined): { object: string | null; host: string | null } {
  const hostPage = host ? "/hosts/" + encodeURIComponent(host) : null;
  const object = objectLink(root);
  return { object: object === hostPage ? null : object, host: hostPage };
}

// hostOf is the host behind an incident's object, when it is one, for the chart of its pings.
function hostOf(key: string): string | null {
  if (key.startsWith("host:")) return key.slice(5);
  if (key.startsWith("agent:")) return key.slice(6);
  return null;
}

// pingOf is the latency of a host's ping check, a label value quoted for PromQL.
function pingOf(host: string): string {
  const v = host.replaceAll("\\", "\\\\").replaceAll('"', '\\"');
  return `epiak_check_latency_seconds{host="${v}",type="ping"}`;
}

// Incident is the screen of the "Open in Epiak" link (US1): designed for a phone first. It tells
// the incident's story: what failed and for how long, what happened in order, and the host's pings
// around it.
export default function Incident() {
  const { id } = useParams();
  const { t, i18n } = useTranslation();
  const live = useLive();
  const me = useMe().data;
  const now = useNow();
  const tz = useTimeZone();
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: ["incident", id],
    queryFn: () => get<IncidentDetail>(`/incidents/${id}`),
    refetchInterval: refetchEvery(live),
    retry: (n, e) => !(e instanceof ApiError && e.status === 404) && n < 1,
  });
  const [minutes, setMinutes] = useState<number>(30);
  const [confirming, setConfirming] = useState(false);
  const [notice, setNotice] = useState("");

  const ack = useMutation({
    mutationFn: () => post(`/incidents/${id}/ack`),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["incident", id] });
      void qc.invalidateQueries({ queryKey: ["overview"] });
      void qc.invalidateQueries({ queryKey: ["incidents"] });
    },
  });
  const maintain = useMutation({
    mutationFn: (inc: IncidentDetail) => {
      const start = new Date(serverNow());
      const end = new Date(start.getTime() + minutes * 60_000);
      return post<{ ends_at: string }>("/maintenance", {
        object: inc.root,
        kind: "once",
        starts_at: start.toISOString(),
        ends_at: end.toISOString(),
        note: t("incident.maintenance_note", { id: inc.id }),
      });
    },
    onSuccess: (m) => {
      setConfirming(false);
      setNotice(t("incident.maintenance_until", { time: dayTime(m.ends_at, i18n.language, tz, now) }));
      void qc.invalidateQueries({ queryKey: ["incident", id] });
      void qc.invalidateQueries({ queryKey: ["overview"] });
    },
  });

  if (q.isPending) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  if (q.isError || !q.data) {
    const gone = q.error instanceof ApiError && q.error.status === 404;
    return (
      <section className={s.page}>
        <h1>{gone ? t("incident.not_found") : t("incident.load_failed")}</h1>
        <Link to="/">{t("notfound.back")}</Link>
      </section>
    );
  }
  const inc = q.data;
  const resolved = inc.state === "resolved";
  const operator = can(me, "operator");
  const links = incidentLinks(inc.root, inc.host);
  const host = hostOf(inc.root);
  const service = serviceOfIncident(inc.root_name); // spec 118: a failed service's way out
  const reached = affected(inc.impacted, inc.root_name);
  // Open: what is still failing; resolved: everything it reached.
  const failing = inc.state === "resolved" ? reached : reached.filter((a) => !a.recovered);
  // The error of whichever action was taken last: an old failure does not outlive a later success.
  const error = (ack.submittedAt > maintain.submittedAt ? ack.error : maintain.error) as Error | null;
  const when = (iso: string) => `${dayOf(iso, i18n.language, tz)} ${clock(iso, i18n.language, tz)}`;
  const lines = story(inc.timeline, inc.notifications ?? [], inc.root_name, Object.fromEntries(inc.impacted.map((i) => [i.object, i.name])));
  const closed = closedNotResolved(inc.resolution);
  const openedS = Date.parse(inc.opened_at) / 1000;
  const endS = inc.resolved_at ? Date.parse(inc.resolved_at) / 1000 : now / 1000;
  // The incident with time on each side, so the chart shows before, during and after.
  const margin = Math.max(30 * 60, (endS - openedS) / 2);
  const range: [number, number] = [Math.floor(openedS - margin), Math.ceil(Math.min(now / 1000, endS + margin))];

  return (
    <article className={s.page} data-state={inc.state} data-severity={inc.severity}>
      <BackLink to="/incidents" label={t("rail.incidents")} />
      <header className={s.head}>
        <div className={s.headMain}>
          <div className={s.badges}>
            <SeverityBadge severity={inc.severity} resolved={resolved} />
            <Mark>{t(stateKey(inc))}</Mark>
            {inc.maintenance && <Mark tone="maintenance">{t("incident.in_maintenance")}</Mark>}
          </div>
          <h1 className={s.title}>{inc.title || inc.root_name}</h1>
          <p className={s.reason}>{inc.reason}</p>
          {resolved && inc.closing && <p className={s.reason}>{joinClosing(inc.closing, inc.closing_tail)}</p>}
        </div>
        <div className={s.headSide}>
          {!resolved && operator && (
            <div className={s.actions} role="group" aria-label={t("incident.actions")}>
              {!inc.acknowledged_by && (
                <button type="button" className={s.primary} onClick={() => ack.mutate()} disabled={ack.isPending} title={t(inc.severity === "info" ? "incident.seen_hint" : "incident.ack_hint")}>
                  {t(inc.severity === "info" ? "incident.seen" : "incident.ack")}
                </button>
              )}
              {service && <StopMonitoring host={service.host} unit={service.unit} task={service.task} />}
              <div className={s.maintain}>
                <label>
                  <span className="visually-hidden">{t("incident.duration")}</span>
                  <select value={minutes} onChange={(e) => setMinutes(Number(e.target.value))}>
                    {durations.map((m) => (
                      <option key={m} value={m}>
                        {t("incident.minutes", { count: m })}
                      </option>
                    ))}
                  </select>
                </label>
                <button
                  type="button"
                  className={s.secondary}
                  disabled={maintain.isPending}
                  onClick={() => (inc.impacted_count > 0 ? setConfirming(true) : maintain.mutate(inc))}
                >
                  {t("incident.maintenance")}
                </button>
              </div>
            </div>
          )}
          {links.object && (
            <Link className={s.objectLink} to={links.object}>
              {t("incident.go_object", { name: inc.root_name })}
            </Link>
          )}
          {links.host && (
            <Link className={s.objectLink} to={links.host}>
              {t("incident.go_host", { name: inc.host })}
            </Link>
          )}
          <AskAgent incident={inc.id} />
        </div>
        <dl className={s.facts}>
          <div>
            <dt>{t("incident.opened_at")}</dt>
            <dd>
              <When at={inc.opened_at} now={now} exact align="left" />
            </dd>
          </div>
          {resolved && inc.resolved_at && (
            <>
              <div>
                <dt>{t(closed ? "incident.closed_at" : "incident.resolved_at")}</dt>
                <dd>
                  <When at={inc.resolved_at} now={now} exact align="left" />
                </dd>
              </div>
              <div>
                <dt>{t("incident.lasted")}</dt>
                <dd>{duration(new Date(inc.opened_at), new Date(inc.resolved_at))}</dd>
              </div>
            </>
          )}
          {/* An info incident nobody has seen yet has nobody to name, and nothing to wait for (spec 117, FR-002). */}
          {(inc.severity !== "info" || inc.acknowledged_by || resolved) && (
            <div>
              <dt>{t(inc.severity === "info" ? (resolved ? "incident.seen_resolved" : "incident.seen_by") : resolved ? "incident.taken_resolved" : "incident.taken")}</dt>
              <dd data-nobody={inc.acknowledged_by ? undefined : ""}>
                {inc.acknowledged_by ? (
                  inc.severity === "info" && inc.acknowledged_at ? (
                    <>
                      {inc.acknowledged_by} · <When at={inc.acknowledged_at} now={now} exact align="left" />
                    </>
                  ) : (
                    inc.acknowledged_by
                  )
                ) : resolved ? (
                  t("incident.nobody_resolved")
                ) : (
                  <Mark tone={severityTone(inc.severity)} pulse>
                    {t("incident.nobody")}
                  </Mark>
                )}
              </dd>
            </div>
          )}
          <div>
            <dt>{t("incident.affected")}</dt>
            <dd data-zero={failing.length === 0 ? "" : undefined} title={reached.length === 0 ? t("incident.no_impacted") : undefined}>
              {failing.length}
            </dd>
          </div>
        </dl>
      </header>

      {notice && (
        <p className={s.notice} role="status">
          {notice}
        </p>
      )}
      {error && !(confirming && error === maintain.error) && (
        <p className={s.error} role="alert">
          {error.message}
        </p>
      )}

      <ProbableCause
        incident={inc.id}
        cause={inc.probable_cause ?? null}
        ratings={inc.cause_ratings ?? { rules: null, model: null }}
        canRate={operator}
        admin={can(me, "admin")}
      />

      {inc.watch && <WatchPanel incident={inc.id} view={inc.watch} canEdit={operator} />}

      <KernelFaultPanel incident={inc.id} view={inc.kernel_fault} open={!resolved} canEdit={can(me, "admin")} />

      {!resolved && operator && host && <DiagnosePanel host={host} incident={inc.id} />}

      <InvestigatePanel incident={inc.id} operator={operator} resolved={resolved} />

      <div className={s.body} data-solo={!host && reached.length === 0 ? "" : undefined}>
        <section className={s.panel} aria-labelledby="timeline">
          <div className={s.panelHead}>
            <h2 id="timeline">{t("incident.timeline")}</h2>
            <span className={s.hint}>{t("timeline24.summary", { count: lines.length })}</span>
          </div>
          <ol className={s.timeline}>
            {lines.map((line, i) => {
              const ev = line.event;
              const prev = lines[i - 1];
              const day = dayOf(ev.at, i18n.language, tz);
              return (
                <li key={i} id={ev.id ? "event-" + ev.id : undefined} data-mark={markOf(ev.kind)} data-severity={inc.severity}>
                  <time dateTime={ev.at}>
                    {(!prev || dayOf(prev.event.at, i18n.language, tz) !== day) && <span className={s.day}>{day}</span>}
                    {clock(ev.at, i18n.language, tz)}
                  </time>
                  <span className={s.mark} aria-hidden="true" />
                  <span className={s.what}>{describe(t, line, inc, (iso) => when(iso), (iso) => clock(iso, i18n.language, tz))}</span>
                </li>
              );
            })}
          </ol>
        </section>

        {(host || reached.length > 0) && (
          <div className={s.side}>
            {host && (
              <Chart
                key={inc.id}
                title={t("incident.chart_ping", { name: inc.root_name })}
                queries={[{ expr: pingOf(host), label: "ping" }]}
                unit="seconds"
                periodS={range[1] - range[0]}
                range={range}
                band={{ from: openedS, to: endS, color: severityToken(inc.severity) }}
                height={200}
              />
            )}
            {reached.length > 0 && (
              <section className={s.panel} aria-labelledby="impacted">
                <div className={s.panelHead}>
                  <h2 id="impacted">{t("incident.impacted", { count: failing.length })}</h2>
                </div>
                <ul className={s.list}>
                  {reached.map((a) => (
                    <li key={a.name} data-recovered={a.recovered ? "" : undefined}>
                      <span className={s.impName}>{a.name}</span>
                      <span className={s.muted}>{a.recovered ? t("incident.recovered") : <When at={a.since} now={now} />}</span>
                    </li>
                  ))}
                </ul>
              </section>
            )}
          </div>
        )}
      </div>

      <KnowledgeSection object={inc.root} incident={inc.id} offered={proposals(inc.root, host ? { name: host } : undefined)} />
      <TimeZoneNote />

      <Dialog.Root open={confirming} onOpenChange={setConfirming}>
        <Dialog.Portal>
          <Dialog.Overlay data-motion="fade" className={s.overlay} />
          <Dialog.Content className={s.dialog}>
            <Dialog.Title>{t("incident.confirm_title")}</Dialog.Title>
            <Dialog.Description>{t("incident.confirm_body", { name: inc.root_name, count: inc.impacted_count, minutes })}</Dialog.Description>
            {maintain.error && (
              <p className={s.error} role="alert">
                {(maintain.error as Error).message}
              </p>
            )}
            <div className={s.dialogButtons}>
              <Dialog.Close className={s.secondary}>{t("common.cancel")}</Dialog.Close>
              <button type="button" className={s.primary} onClick={() => maintain.mutate(inc)} disabled={maintain.isPending}>
                {t("incident.maintenance")}
              </button>
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </article>
  );
}

function severityToken(sev: string): string {
  return sev === "critical" ? "--crit" : sev === "high" ? "--high" : sev === "medium" ? "--med" : "--low";
}

// dayOf is a short day, "16/10", so a time and its day fit one line.
function dayOf(iso: string, lang: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(lang, { day: "2-digit", month: "2-digit", timeZone }).format(new Date(iso));
}

function clock(iso: string, lang: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(lang, { hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23", timeZone }).format(
    new Date(iso),
  );
}

// markOf is the symbol of a timeline entry (DESIGN.md §4): a diamond in the severity's color for
// the opening and what changes the incident, a hollow diamond for information, a square for someone
// taking it, a green dot for its resolution.
export function markOf(kind: string): "severity" | "info" | "ack" | "resolved" {
  switch (kind) {
    case "opened":
    case "unstable":
    case "escalated":
    case "still_down":
    case "impacted":
    case "maintenance_ended":
    case "watch_broken":
      return "severity";
    case "acknowledged":
      return "ack";
    case "resolved":
    case "impact_recovered":
      return "resolved";
    default:
      return "info";
  }
}

type T = (key: string, opts?: Record<string, unknown>) => string;

// describe says in words what a line of the timeline was; a notice names the channels it went to,
// and a run of reminders says how many and until when.
function describe(t: T, line: StoryLine, inc: IncidentDetail, when: (iso: string) => string, hm: (iso: string) => string): ReactNode {
  const ev = line.event;
  const d = ev.detail ?? {};
  switch (ev.kind) {
    case "opened":
      return (
        <>
          <b>{inc.title || inc.root_name}</b>
          {inc.reason ? " · " + inc.reason : ""}
        </>
      );
    case "notified": {
      const event = String(d.event ?? "opened");
      const sent = line.notices;
      if (sent.length === 0) return <span className={s.muted}>{t("timeline.no_delivery")}</span>;
      return (
        <>
          {line.count > 1 && line.until
            ? t("timeline.reminders", { count: line.count, until: when(line.until) })
            : t("timeline.notified." + event)}{" "}
          {t("timeline.via")}{" "}
          {sent.map((n, i) => (
            <span key={i} className={s.via} data-state={n.state}>
              {i > 0 && ", "}
              {t("channel_kind." + n.channel_kind)} <code>{n.channel}</code>
              {n.state !== "sent" && ` (${t("timeline.via_" + n.state)})`}
            </span>
          ))}
        </>
      );
    }
    case "acknowledged":
      return (
        <>
          <b>{ev.actor}</b> {t(inc.severity === "info" ? "timeline.saw_it" : "timeline.took_it")}
        </>
      );
    case "impacted":
      return t("timeline.impacted_line", { count: line.names.length, names: namesText(line.names, t) });
    case "impact_recovered":
      return t(d.reason === "on_demand" ? "timeline.impact_off" : "timeline.impact_back", { count: line.names.length, names: namesText(line.names, t) });
    case "change":
      return line.count > 1 && line.until
        ? t("timeline.changes", { count: line.count, from: hm(ev.at), until: hm(line.until), subject: inc.subject || inc.root_name })
        : t("timeline.change", { subject: inc.subject || inc.root_name });
    case "resolved":
      return inc.closing ? joinClosing(inc.closing, inc.closing_tail) : closing(d, t, inc.subject || inc.root_name);
    case "data_stopped":
      return dataStopped(t, d.why, String(d.host ?? "") || hostOf(inc.root) || "", typeof d.since === "string" && d.since ? hm(d.since) : "");
    case "escalated":
      return t("timeline.escalated", {
        from: t("severity." + String(d.from ?? "")),
        to: t("severity." + String(d.to ?? "")),
        count: Number(d.count ?? 0),
        window: formatDuration(Number(d.window_s ?? 0)),
      });
    case "merged":
      return inc.merged_into_title
        ? t("timeline.merged", { id: String(d.into ?? ""), title: inc.merged_into_title })
        : t("timeline.merged_untitled", { id: String(d.into ?? "") });
    case "diagnostic":
      return (
        <>
          <b>{t("timeline.diagnostic", { what: lowerFirst(t("diagnose.kind." + String(d.action ?? "disk"))) })}</b>
          {typeof d.param === "string" && d.param ? <> · <code>{d.param}</code></> : null}
          {" · "}
          {t("run." + String(d.state ?? "done"))}
          {typeof d.output === "string" && d.output ? <pre className={s.output}>{d.output}</pre> : null}
        </>
      );
    case "verification": {
      const failing = typeof d.failing === "string" ? d.failing : "";
      return (
        <>
          <b>{t("timeline.verification", { action: String(d.action ?? "") })}</b>
          {" · "}
          {d.fixed === true
            ? t("timeline.verification_fixed", { count: Number(d.rechecked ?? 0) })
            : t("timeline.verification_failing", { names: failing })}
        </>
      );
    }
    case "cause_rated":
      return t((d.of === "model" ? "timeline.cause_rated_model_" : "timeline.cause_rated_") + (d.verdict === "down" ? "down" : "up"), { who: ev.actor });
    case "watch_started":
      return (
        <>
          {t("timeline.watch_started", { what: timelineWhat(t, d) })}
          {typeof d.note === "string" && d.note ? " " + t("watch.note", { note: d.note }) : ""}
        </>
      );
    case "fix_held":
      return (
        <>
          {t("timeline.fix_held", { what: timelineWhat(t, d) })}
          {typeof d.note === "string" && d.note ? " " + t("watch.note", { note: d.note }) : ""}
        </>
      );
    case "watch_broken": {
      const name = typeof d.measure === "string" && d.measure ? d.measure : String(d.name ?? "");
      if (d.kind === "check_passes") return t("timeline.watch_broken_check", { name });
      if (d.event === true) return t("timeline.watch_broken_event");
      return t("timeline.watch_broken_metric", { name, value: formatValue(typeof d.at_value === "number" ? d.at_value : null, String(d.unit ?? "")) });
    }
    case "watch_stopped":
      return t("timeline.watch_stopped", { who: ev.actor });
    case "ai_investigated":
      return typeof d.problem === "string" && d.problem
        ? t("timeline.ai_investigated", { who: aiWho(t, ev.actor), problem: d.problem })
        : t("timeline.ai_investigated_nothing", { who: aiWho(t, ev.actor), end: t("investigate.end." + String(d.end ?? "finding")) });
    case "repair_ran": {
      const commands = Array.isArray(d.commands) ? (d.commands as string[]).join("; ") : "";
      const key = d.automatic === true ? "timeline.repair_ran_auto" : "timeline.repair_ran";
      return (
        <>
          {t(key + (d.ok === true ? "" : "_failed"), { who: ev.actor, host: String(d.host ?? "") })}
          {commands ? <> · <code>{commands}</code></> : null}
        </>
      );
    }
    case "repair_declined":
      return typeof d.reason === "string" && d.reason
        ? t("timeline.repair_declined_reason", { who: ev.actor, reason: d.reason })
        : t("timeline.repair_declined", { who: ev.actor });
    default:
      return t("timeline." + ev.kind, { subject: inc.subject || inc.root_name });
  }
}

// aiWho is who started an AI session: a person, or Epiak by itself.
function aiWho(t: T, actor: string): string {
  return actor === "auto" || actor === "" ? t("investigate.epiak") : actor;
}

// lowerFirst puts a label inside a sentence: "Uso de disco" becomes "uso de disco".
function lowerFirst(s: string): string {
  return s.charAt(0).toLowerCase() + s.slice(1);
}

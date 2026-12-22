// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useAgent } from "../api/agent";
import { get, post } from "../api/client";
import { Empty } from "./Empty";
import { LoadFailed } from "./LoadFailed";
import { Mark, type MarkTone } from "./Mark";
import { useNow } from "./useNow";
import { When } from "./When";
import { canDecide, canStart, classTone, endKey, evidence, folded, outcome, proposalState, running, type CommandClass, type Investigations, type Proposal, type Session, type Step } from "./investigateModel";
import s from "./InvestigatePanel.module.css";

// InvestigatePanel is "Investigate with the AI" on an incident's page (spec 104): the AI looks
// around the host over SSH, one command at a time, and says what is wrong. Every command shows
// Epiak's own classification; the outputs are for operators only.
export function InvestigatePanel({ incident, operator, resolved }: { incident: number; operator: boolean; resolved: boolean }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const key = ["incident", String(incident), "investigations"];
  // Without an agent plugin on there is no investigation (spec 109): nothing is asked, nothing drawn.
  const agent = useAgent();
  const list = useQuery({
    enabled: agent.data?.on === true,
    queryKey: key,
    queryFn: () => get<Investigations>(`/incidents/${incident}/investigations`),
    refetchInterval: (q) => (running(q.state.data) ? 3000 : false),
  });
  const busy = running(list.data);
  // When a session ends, the incident may have changed: fetched again once, not at every mount.
  const wasBusy = useRef(false);
  useEffect(() => {
    if (wasBusy.current && !busy) void qc.invalidateQueries({ queryKey: ["incident", String(incident)], exact: true });
    wasBusy.current = busy;
  }, [busy, incident, qc]);
  const start = useMutation({
    mutationFn: () => post<Session>(`/incidents/${incident}/investigations`),
    onSuccess: () => qc.invalidateQueries({ queryKey: key }),
  });
  if (agent.data?.on && !list.data) return <LoadFailed query={list} />; // nothing while it loads; a failed read says so
  if (!agent.data?.on || !list.data || (!list.data.available && list.data.sessions.length === 0)) return null;
  const sessions = list.data.sessions;
  return (
    <section className={s.panel} aria-labelledby="investigate">
      <div className={s.head}>
        <h2 id="investigate">{t("investigate.title")}</h2>
        {list.data.available && <span className={s.hint}>{t("investigate.mode." + list.data.mode)}</span>}
        {canStart(list.data, operator, resolved) && (
          <button type="button" className={s.start} disabled={start.isPending} aria-busy={start.isPending} onClick={() => start.mutate()}>
            {t(sessions.length ? "investigate.again" : "investigate.start")}
          </button>
        )}
      </div>
      <div className={s.body}>
        {sessions.length === 0 && <Empty inPanel>{t("investigate.explain")}</Empty>}
        {start.error && (
          <p className={s.error} role="alert">
            {(start.error as Error).message}
          </p>
        )}
        {sessions.map((x) => (
          <SessionView key={x.id} session={x} operator={operator} listKey={key} />
        ))}
      </div>
    </section>
  );
}

function SessionView({ session, operator, listKey }: { session: Session; operator: boolean; listKey: string[] }) {
  const { t } = useTranslation();
  const now = new Date(useNow());
  const who = session.trigger === "auto" ? t("investigate.by_itself") : session.trigger;
  return (
    <article aria-label={t("investigate.session", { id: session.id })}>
      <p className={s.line} role="status">
        {t("investigate.started", { who, host: session.host })} · <When at={session.started_at} inline /> · {t(endKey(session))}
        {session.model ? " · " + session.model : ""}
      </p>
      <ol className={s.steps}>
        {session.steps.map((st, i) => (
          <StepView key={st.id} step={st} n={i + 1} outputs={session.outputs} />
        ))}
      </ol>
      {session.finding && (
        <div className={s.finding}>
          <h3>{t("investigate.finding")}</h3>
          <p>{session.finding.problem}</p>
          {evidence(session).length > 0 && (
            <p className={s.line}>{t("investigate.evidence", { steps: evidence(session).map((e) => e.n).join(", ") })}</p>
          )}
          {session.finding.fix && <p>{t("investigate.fix", { fix: session.finding.fix })}</p>}
          {operator && <Rating session={session} listKey={listKey} />}
        </div>
      )}
      {session.proposal && <ProposalView session={session} p={session.proposal} operator={operator} now={now} listKey={listKey} />}
    </article>
  );
}

// What waits for a person is --med; everything else is plain (DESIGN.md §4, "Mark").
function markTone(c: CommandClass): MarkTone {
  return classTone(c) === "warn" ? "medium" : "plain";
}

function stateTone(state: string): MarkTone {
  if (state === "waiting") return "medium";
  if (state === "failed" || state === "refused") return "high";
  return "plain";
}

// Rating keeps an operator's 👍/👎 of the finding (FR-008), as the probable cause has.
function Rating({ session, listKey }: { session: Session; listKey: string[] }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const rate = useMutation({
    mutationFn: (verdict: "up" | "down") => post<Session>(`/investigations/${session.id}/rating`, { verdict }),
    onSuccess: () => qc.invalidateQueries({ queryKey: listKey }),
  });
  return (
    <>
      <div className={s.buttons} role="group" aria-label={t("investigate.rate")}>
        {(["up", "down"] as const).map((v) => (
          <button key={v} type="button" className={s.secondary} aria-pressed={session.rating === v} disabled={rate.isPending} onClick={() => rate.mutate(v)}>
            {t("investigate.rate_" + v)}
          </button>
        ))}
      </div>
      {rate.error && (
        <p className={s.error} role="alert">
          {(rate.error as Error).message}
        </p>
      )}
    </>
  );
}

function StepView({ step, n, outputs }: { step: Step; n: number; outputs: boolean }) {
  const { t } = useTranslation();
  const o = outcome(step);
  return (
    <li className={s.step}>
      <code className={s.command}>
        {n}. {step.command}
      </code>
      <p className={s.line}>
        <Mark tone={markTone(step.class)}>{t("investigate.class." + step.class)}</Mark>
        {step.phase === "repair" && <Mark>{t("investigate.repair_step")}</Mark>}
        <span>{t(o.key, o.values)}</span>
      </p>
      {step.reason && <p className={s.line}>{t("investigate.why", { reason: step.reason })}</p>}
      {!step.ran && <p className={s.line}>{t("hostcmd.rule." + (step.refusal ?? step.rule))}</p>}
      {outputs && step.output ? (
        folded(step.output) ? (
          <details>
            <summary>{t("investigate.output", { count: step.output.split("\n").length })}</summary>
            <pre className={s.output}>{step.output}</pre>
          </details>
        ) : (
          <pre className={s.output}>{step.output}</pre>
        )
      ) : null}
      {outputs && step.cut > 0 && <p className={s.line}>{t("investigate.cut", { count: step.cut })}</p>}
    </li>
  );
}

function ProposalView({ session, p, operator, now, listKey }: { session: Session; p: Proposal; operator: boolean; now: Date; listKey: string[] }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [reason, setReason] = useState("");
  const decide = useMutation({
    mutationFn: (what: "approve" | "decline") =>
      post<Session>(`/investigations/${session.id}/${what}`, what === "decline" ? { reason } : undefined),
    onSuccess: () => qc.invalidateQueries({ queryKey: listKey }),
  });
  const state = proposalState(p, now);
  return (
    <div className={s.proposal} data-state={state}>
      <h3>{t("investigate.proposal")}</h3>
      <p className={s.line}>
        <Mark tone={stateTone(state)}>{t("investigate.proposal_mark." + state)}</Mark>
        <span>{t("investigate.proposal_state." + state, { who: p.decided_by ?? "", rule: p.refusal ?? "" })}</span>
      </p>
      {state === "refused" && p.refusal && <p className={s.line}>{t("hostcmd.rule." + p.refusal)}</p>}
      <ol className={s.steps}>
        {p.commands.map((c, i) => (
          <li key={i} className={s.step}>
            <code className={s.command}>{c.command}</code>
            <p className={s.line}>
              <Mark tone={markTone(c.class)}>{t("investigate.class." + c.class)}</Mark>
              {c.what && <span>{c.what}</span>}
            </p>
          </li>
        ))}
      </ol>
      {p.expect && <p>{t("investigate.expect", { expect: p.expect })}</p>}
      {p.risk && <p>{t("investigate.risk", { risk: p.risk })}</p>}
      {canDecide(p, operator, now) && (
        <div className={s.buttons}>
          <button type="button" className={s.secondary} disabled={decide.isPending} aria-busy={decide.isPending} onClick={() => decide.mutate("approve")}>
            {t("investigate.approve")}
          </button>
          <label>
            <span className={s.hint}>{t("investigate.decline_reason")}</span>
            <input value={reason} onChange={(e) => setReason(e.target.value)} maxLength={500} />
          </label>
          <button type="button" className={s.secondary} disabled={decide.isPending} onClick={() => decide.mutate("decline")}>
            {t("investigate.decline")}
          </button>
        </div>
      )}
      {decide.error && (
        <p className={s.error} role="alert">
          {(decide.error as Error).message}
        </p>
      )}
    </div>
  );
}

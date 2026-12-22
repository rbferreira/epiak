// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { AgentBody, CommandBody, Fact, ProposalBody, ToolBody } from "../api/agent";
import { Mark } from "../components/Mark";
import { PlanCard } from "../components/PlanCard";
import { When } from "../components/When";
import { asksOf, canDecide, canDecideChange, changeNote, changeTone, classTone, consulted, factKind, span, stateTone, type Turn } from "./agentModel";
import s from "./Agent.module.css";

// A fact's link is a place of this site; anything else is only text.
const inside = (to: string | undefined): to is string => !!to && to.startsWith("/") && !to.startsWith("//") && !to.startsWith("/\\");

const lines = (text: string) => text.split("\n").length;

// Deciding is the one decision in flight or last answered: its error is said on the card it is
// about (`seq`), and while one is in flight no card takes another.
export interface Deciding {
  seq: number | null;
  pending: boolean;
  error: string | null;
}

// Turns is the conversation as the drawing shows it: the person's messages at the right, and the
// agent's answers, each with what it consulted behind one folded line.
export function Turns({
  turns,
  name,
  canRun,
  onDecide,
  deciding,
  onChoose,
  busy = false,
}: {
  turns: Turn[];
  name: string;
  canRun: boolean;
  onDecide: (seq: number, what: "approve" | "reject") => void;
  deciding: Deciding;
  onChoose?: (choice: string) => void;
  busy?: boolean;
}) {
  const { t } = useTranslation();
  return (
    <>
      {turns.map((turn, i) =>
        turn.kind === "person" ? (
          <div key={"p" + turn.seq} className={s.me}>
            <p className={s.meText}>
              <span className="visually-hidden">{t("agent.you")}: </span>
              {turn.text}
            </p>
            <When at={turn.at} inline />
          </div>
        ) : (
          <article key={"a" + turn.seq} className={s.bot} aria-label={name}>
            <span className={s.who}>
              <i aria-hidden="true" />
              {name}
              {turn.closedAt && <When at={turn.closedAt} inline />}
            </span>
            {turn.steps.length > 0 && <Steps turn={turn} />}
            {turn.answer && <Answer a={turn.answer} onChoose={i === turns.length - 1 ? onChoose : undefined} busy={busy} />}
            {turn.proposal && <Proposal seq={turn.proposal.seq} p={turn.proposal.body} canRun={canRun} onDecide={onDecide} deciding={deciding} />}
            {turn.plan && <PlanCard id={turn.plan.id} />}
            {turn.change && <Change seq={turn.change.seq} b={turn.change.body} canRun={canRun} onDecide={onDecide} deciding={deciding} />}
            {turn.note && (
              <p className={s.note} role="note">
                {turn.note.body.text}
              </p>
            )}
          </article>
        ),
      )}
    </>
  );
}

// Steps is the folded line "Consulted 4 things in 6 s", and behind it the tools and the commands.
function Steps({ turn }: { turn: Extract<Turn, { kind: "agent" }> }) {
  const { t } = useTranslation();
  const c = consulted(turn);
  const things = t("agent.things", { count: c.count });
  let label: string;
  if (c.seconds === null) label = t("agent.consulted_so_far", { things });
  else {
    const sp = span(c.seconds);
    label = t("agent.consulted", { things, span: sp.minutes > 0 ? t("agent.span_ms", { m: sp.minutes, s: sp.seconds }) : t("agent.span_s", { s: sp.seconds }) });
  }
  return (
    <details className={s.steps}>
      <summary>{label}</summary>
      <ol className={s.stepList}>
        {turn.steps.map((st) => (
          <li key={st.seq}>{st.kind === "tool" ? <Tool b={st.body} /> : <Command b={st.body} />}</li>
        ))}
      </ol>
    </details>
  );
}

function Tool({ b }: { b: ToolBody }) {
  const { t } = useTranslation();
  return (
    <span>
      <span className={s.what}>{b.what}</span>
      {b.summary ? `: ${b.summary}` : ""} {!b.ok && <Mark>{t("agent.tool_failed")}</Mark>}
    </span>
  );
}

function Command({ b }: { b: CommandBody }) {
  const { t } = useTranslation();
  return (
    <>
      <code className={s.cmd}>
        <span className={s.host}>{b.host}</span> {b.command}
      </code>
      {b.reason && <span className={s.line}>{t("agent.why", { reason: b.reason })}</span>}
      <span className={s.line}>
        <Mark tone={classTone(b.class)}>{t("agent.class." + b.class)}</Mark>
        {b.ran ? b.exit !== undefined && <span className="num">{t("agent.exit", { code: b.exit })}</span> : <span>{b.refused || t("agent.not_run")}</span>}
      </span>
      {b.ran && b.output && (
        <details className={s.sub}>
          <summary>{t("agent.output", { count: lines(b.output) })}</summary>
          <pre className={s.out}>{b.output}</pre>
        </details>
      )}
      {b.ran && (b.cut ?? 0) > 0 && <span className={s.line}>{t("agent.cut", { count: b.cut })}</span>}
    </>
  );
}

// Answer: the conclusion first, what to check first under it, the facts as links with their kind
// as a mark, then plain text and any question choices Epibot asks.
function Answer({ a, onChoose, busy }: { a: AgentBody; onChoose?: (choice: string) => void; busy: boolean }) {
  const { t } = useTranslation();
  const asked = asksOf(a.asks);
  return (
    <>
      {a.conclusion && (
        <div className={s.concl}>
          <span className={s.k}>{t("agent.conclusion")}</span>
          <p className={s.main}>{a.conclusion}</p>
          {a.check_first && (
            <p className={s.first}>
              <strong>{t("agent.check_first")}</strong> {a.check_first}
            </p>
          )}
        </div>
      )}
      {a.facts && a.facts.length > 0 && (
        <ul className={s.facts}>
          {a.facts.map((f) => (
            <FactRow key={f.ref} f={f} />
          ))}
        </ul>
      )}
      {a.text && <p className={s.text}>{a.text}</p>}
      {asked && (
        <div className={s.asks}>
          {asked.question && asked.question !== (a.text ?? "").trim() && <p className={s.text}>{asked.question}</p>}
          {asked.choices.length > 0 && (
            <div className={s.sugg} role="group" aria-label={t("agent.asks_choices")}>
              {asked.choices.map((choice) => (
                <button
                  key={choice}
                  type="button"
                  className={`${s.secondary} ${s.suggest}`}
                  disabled={busy || !onChoose}
                  onClick={() => onChoose?.(choice)}
                >
                  {choice}
                </button>
              ))}
            </div>
          )}
        </div>
      )}
      {(a.dropped ?? 0) > 0 && <p className={s.quietLine}>{t("agent.dropped", { count: a.dropped })}</p>}
    </>
  );
}

function FactRow({ f }: { f: Fact }) {
  const { t } = useTranslation();
  const kind = factKind(f.ref);
  return (
    <li>
      {kind ? <Mark>{t("agent.kind." + kind)}</Mark> : <span />}
      {inside(f.to) ? <Link to={f.to}>{f.text}</Link> : <span>{f.text}</span>}
    </li>
  );
}

// Proposal: the problem, each command with what it does and its class, what should be true after,
// the risk, and Approve and Reject while it waits. Afterwards its state, what each command did and
// whether the check recovered.
function Proposal({
  seq,
  p,
  canRun,
  onDecide,
  deciding,
}: {
  seq: number;
  p: ProposalBody;
  canRun: boolean;
  onDecide: (seq: number, what: "approve" | "reject") => void;
  deciding: Deciding;
}) {
  const { t } = useTranslation();
  const outcome = p.outcome ?? [];
  return (
    <section className={s.proposal} aria-label={t("agent.proposal_title", { host: p.host })} data-state={p.state}>
      <div className={s.proposalHead}>
        <h3>{t("agent.proposal_title", { host: p.host })}</h3>
        <Mark tone={stateTone(p.state)} dot>
          {t("agent.proposal_state." + p.state)}
        </Mark>
      </div>
      <p>{p.problem}</p>
      <div>
        <span className={s.label}>{t("agent.commands")}</span>
        <ol className={s.cmds}>
          {p.commands.map((c, i) => (
            <li key={i}>
              <code className={s.cmd}>{c.command}</code>
              <span className={s.line}>
                <Mark tone={classTone(c.class)}>{t("agent.class." + c.class)}</Mark>
                {c.what && <span>{c.what}</span>}
              </span>
            </li>
          ))}
        </ol>
      </div>
      {p.expect && (
        <p>
          <span className={s.label}>{t("agent.expect")}</span>
          <br />
          {p.expect}
        </p>
      )}
      {p.risk && (
        <p>
          <span className={s.label}>{t("agent.risk")}</span>
          <br />
          {p.risk}
        </p>
      )}
      {p.state === "refused" && <p className={s.quietLine}>{p.refused || t("agent.proposal_note.refused")}</p>}
      {p.state !== "refused" && <p className={s.quietLine}>{t("agent.proposal_note." + p.state)}</p>}
      {canDecide(p, canRun) && (
        <div className={s.buttons}>
          <button type="button" className={s.secondary} disabled={deciding.pending} aria-busy={deciding.pending && deciding.seq === seq} onClick={() => onDecide(seq, "approve")}>
            {t("agent.approve")}
          </button>
          <button type="button" className={s.secondary} disabled={deciding.pending} onClick={() => onDecide(seq, "reject")}>
            {t("agent.reject")}
          </button>
        </div>
      )}
      {p.state === "waiting" && !canRun && <p className={s.quietLine}>{t("agent.only_operator")}</p>}
      {deciding.error && deciding.seq === seq && (
        <p className={s.error} role="alert">
          {deciding.error}
        </p>
      )}
      {outcome.length > 0 && (
        <details className={s.steps}>
          <summary>{t("agent.outcome", { count: outcome.length })}</summary>
          <ol className={s.stepList}>
            {outcome.map((o, i) => (
              <li key={i}>
                <code className={s.cmd}>{o.command}</code>
                <span className={s.line}>
                  <span className="num">{t("agent.exit", { code: o.exit })}</span>
                </span>
                {o.output && <pre className={s.out}>{o.output}</pre>}
              </li>
            ))}
          </ol>
        </details>
      )}
      {p.recovered !== undefined && <p className={s.quietLine}>{t(p.recovered ? "agent.recovered_yes" : "agent.recovered_no")}</p>}
    </section>
  );
}


// Change: a change to Epiak the agent asked for (spec 113), in Epiak's own words, with Approve and
// Reject while it waits; afterwards its state and what came of it.
function Change({
  seq,
  b,
  canRun,
  onDecide,
  deciding,
}: {
  seq: number;
  b: ToolBody;
  canRun: boolean;
  onDecide: (seq: number, what: "approve" | "reject") => void;
  deciding: Deciding;
}) {
  const { t } = useTranslation();
  const state = b.change ?? "waiting";
  const note = changeNote(b);
  return (
    <section className={s.proposal} aria-label={t("agent.change_title")} data-state={state}>
      <div className={s.proposalHead}>
        <h3>{t("agent.change_title")}</h3>
        <Mark tone={changeTone(state)} dot>
          {t("agent.change_state." + state)}
        </Mark>
      </div>
      <p>{b.what}</p>
      <p className={s.quietLine}>{"text" in note ? note.text : t(note.key)}</p>
      {canDecideChange(b, canRun) && (
        <div className={s.buttons}>
          <button type="button" className={s.secondary} disabled={deciding.pending} aria-busy={deciding.pending && deciding.seq === seq} onClick={() => onDecide(seq, "approve")}>
            {t("agent.approve")}
          </button>
          <button type="button" className={s.secondary} disabled={deciding.pending} onClick={() => onDecide(seq, "reject")}>
            {t("agent.reject")}
          </button>
        </div>
      )}
      {state === "waiting" && !canRun && <p className={s.quietLine}>{t("agent.only_operator")}</p>}
      {deciding.error && deciding.seq === seq && (
        <p className={s.error} role="alert">
          {deciding.error}
        </p>
      )}
    </section>
  );
}

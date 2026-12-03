// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { post } from "../api/client";
import { Icon } from "./Icon";
import { Mark, type MarkTone } from "./Mark";
import { dayTime, stamp, useTimeZone } from "./Time";
import { useNow } from "./useNow";
import { When } from "./When";
import {
  answerNotes,
  checkFirstText,
  factLink,
  factWords,
  formatClaimIndex,
  reasoningCounts,
  type Fact,
  type ModelAnswer,
} from "./causeModel";
import s from "./ProbableCause.module.css";

export interface Candidate {
  kind: "dependency" | "nearby" | "change" | "event" | "metric";
  at: string;
  text: string;
  ref: string;
}

export interface ProbableCauseData {
  found_at: string;
  candidates: Candidate[];
  model_text: string | null;
  model_skipped?: string | null;
  model: string | null;
  model_at: string | null;
  model_answer?: ModelAnswer | null;
}

export interface CauseRating {
  of?: "rules" | "model";
  verdict: "up" | "down";
  source: string;
  rated_by: string;
  rated_at: string;
}

export interface CauseRatings {
  rules: CauseRating | null;
  model: CauseRating | null;
}

function confidenceTone(confidence: ModelAnswer["confidence"]): MarkTone {
  return confidence === "high" ? "plain" : "medium";
}

// refLink is the screen a candidate's evidence is on: another incident, the audit log (for those
// who may read it), or the host whose chart moved or that rebooted. A candidate's ref is its fact id
// (spec 090).
export function refLink(ref: string, admin: boolean): string | null {
  const to = factLink(ref, admin);
  return to && ["incident:", "audit:", "chart:", "host_event:"].some((k) => ref.startsWith(k)) ? to : null;
}

// Rate is a thumb up / down for one author of the cause (spec 090: the rules and the model apart).
function Rate({ incident, of, rating }: { incident: number; of: "rules" | "model"; rating: CauseRating | null }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const rate = useMutation({
    mutationFn: (verdict: "up" | "down") => post<CauseRating>(`/incidents/${incident}/cause/rating`, { verdict, of }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["incident", String(incident)] }),
  });
  const label = (v: "up" | "down") => t((of === "model" ? "cause.rate_model_" : "cause.rate_") + v);
  return (
    <>
      <div className={s.rate} role="group" aria-label={t(of === "model" ? "cause.rate_model" : "cause.rate")}>
        {(["up", "down"] as const).map((v) => (
          <button key={v} type="button" className={s.rateBtn} aria-pressed={rating?.verdict === v} aria-busy={rate.isPending && rate.variables === v} disabled={rate.isPending} onClick={() => rate.mutate(v)} title={label(v)}>
            <Icon name={v === "up" ? "thumbUp" : "thumbDown"} size={16} />
            <span className="visually-hidden">{label(v)}</span>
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

// ProbableCause is spec 010's block on the incident page, with spec 090's split: the rules' cause
// always, and beside it what a model wrote, each claim with the facts it rests on in Epiak's words.
export function ProbableCause({
  incident,
  cause,
  ratings,
  canRate,
  admin,
}: {
  incident: number;
  cause: ProbableCauseData | null;
  ratings: CauseRatings;
  canRate: boolean;
  admin: boolean;
}) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const now = useNow();
  if (!cause || (cause.candidates.length === 0 && !cause.model_answer && !cause.model_text && !cause.model_skipped)) return null;
  const [first, ...rest] = cause.candidates;
  const item = (c: Candidate) => {
    const to = refLink(c.ref, admin);
    return (
      <li key={c.ref + c.at} data-kind={c.kind}>
        <Mark>{t("cause.kind." + c.kind)}</Mark>
        {to ? (
          <Link to={to} className={s.candText}>
            {c.text}
          </Link>
        ) : (
          <span className={s.candText}>{c.text}</span>
        )}
        <When at={c.at} now={now} since />
      </li>
    );
  };
  const fact = (f: Fact) => {
    const to = factLink(f.id, admin);
    const words = factWords(f, cause.candidates);
    return (
      <li key={f.id} data-fact={f.id}>
        <Mark>{t("cause.fact_kind." + f.kind, { defaultValue: f.kind })}</Mark>
        {to === null ? <span>{words}</span> : to.startsWith("#") ? <a href={to}>{words}</a> : <Link to={to}>{words}</Link>}
      </li>
    );
  };
  const answer = cause.model_answer ?? null;
  const hasModel = !!answer || !!cause.model_text || !!cause.model_skipped;
  const nextCheck = answer ? checkFirstText(answer) : null;
  const counts = answer ? reasoningCounts(answer.claims) : null;
  return (
    <section className={s.panel} aria-labelledby="probable-cause">
      <div className={s.head}>
        <h2 id="probable-cause">{t("cause.title")}</h2>
      </div>
      <div className={s.pair} data-model={hasModel ? "" : undefined}>
        <div className={s.block} role="group" aria-labelledby="cause-rules">
          <div className={s.blockHead}>
            <h3 id="cause-rules">{t("cause.by_rules")}</h3>
            {canRate && first && <Rate incident={incident} of="rules" rating={ratings.rules} />}
          </div>
          {first ? <ul className={s.first}>{item(first)}</ul> : <p className={s.by}>{t("cause.no_rules")}</p>}
          {ratings.rules && <p className={s.by}>{t("cause.rated_" + ratings.rules.verdict, { who: ratings.rules.rated_by })}</p>}
          {rest.length > 0 && (
            <>
              <h4 className={s.also}>{t("cause.also")}</h4>
              <ul className={s.list}>{rest.map(item)}</ul>
            </>
          )}
        </div>
        {hasModel && (
          <div className={s.block} role="group" aria-labelledby="cause-model">
            <div className={s.blockHead}>
              <h3 id="cause-model">{cause.model ? t("cause.written_by", { model: cause.model }) : t("cause.model_title")}</h3>
              <div className={s.blockTools}>
                {answer && (
                  <Mark
                    tone={confidenceTone(answer.confidence)}
                    dot={answer.confidence !== "high"}
                    data-confidence={answer.confidence}
                    title={t("cause.confidence." + answer.confidence)}
                  >
                    {t("cause.confidence_short." + answer.confidence)}
                  </Mark>
                )}
                {canRate && (cause.model_text || answer) && <Rate incident={incident} of="model" rating={ratings.model} />}
              </div>
            </div>
            {answer ? (
              <div className={s.modelBody}>
                <div className={s.conclusion}>
                  <span className={s.kicker}>
                    {t("cause.conclusion")}
                    {" · "}
                    <time dateTime={answer.at} title={stamp(answer.at, i18n.language, tz)}>
                      {dayTime(answer.at, i18n.language, tz, now)}
                    </time>
                  </span>
                  <p className={s.summary}>{answer.summary}</p>
                  {nextCheck && (
                    <p className={s.checkFirst}>
                      <strong>{t("cause.check_first")}</strong> {nextCheck}
                    </p>
                  )}
                </div>
                {answer.claims.length > 0 && counts && (
                  <details className={s.details}>
                    <summary>
                      <span className={s.sumLeft}>
                        <span className={s.chev} aria-hidden="true">▸</span>
                        <span>{t("cause.show_reasoning")}</span>
                      </span>
                      <Mark mono>
                        {t("cause.reasoning_points", { count: counts.claims })}
                        {" · "}
                        {t("cause.reasoning_facts", { count: counts.facts })}
                      </Mark>
                    </summary>
                    <ol className={s.claims}>
                      {answer.claims.map((c, i) => (
                        <li key={i} className={s.claimItem}>
                          <span className={s.claimIdx} aria-hidden="true">
                            {formatClaimIndex(i)}
                          </span>
                          <div className={s.claimContent}>
                            <p className={s.claimText}>{c.text}</p>
                            {c.facts.length > 0 && <ul className={s.facts}>{c.facts.map(fact)}</ul>}
                          </div>
                        </li>
                      ))}
                    </ol>
                  </details>
                )}
                {answerNotes(answer).map((n) => (
                  <p key={n.key} className={s.note}>
                    {t(n.key, { count: n.count })}
                  </p>
                ))}
              </div>
            ) : (
              cause.model_text && (
                <div className={s.modelBody}>
                  <div className={s.conclusion}>
                    <p className={s.summary}>{cause.model_text}</p>
                  </div>
                </div>
              )
            )}
            {!cause.model_text && !answer && cause.model_skipped && (
              <p className={s.by}>{t(cause.model_skipped === "bad_answer" ? "cause.bad_answer" : "cause.model_skipped")}</p>
            )}
            {ratings.model && <p className={s.by}>{t("cause.rated_model_" + ratings.model.verdict, { who: ratings.model.rated_by })}</p>}
          </div>
        )}
      </div>
    </section>
  );
}

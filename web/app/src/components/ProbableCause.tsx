// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { post } from "../api/client";
import { Icon } from "./Icon";
import { formatTime, useTimeZone } from "./Time";
import { answerNotes, factLink, factWords, type Fact, type ModelAnswer } from "./causeModel";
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
  if (!cause || (cause.candidates.length === 0 && !cause.model_text && !cause.model_skipped)) return null;
  const [first, ...rest] = cause.candidates;
  const item = (c: Candidate) => {
    const to = refLink(c.ref, admin);
    return (
      <li key={c.ref + c.at} data-kind={c.kind}>
        <time dateTime={c.at}>{formatTime(c.at, i18n.language, tz)}</time>
        <span className={s.kind}>{t("cause.kind." + c.kind)}</span>
        {to ? <Link to={to}>{c.text}</Link> : <span>{c.text}</span>}
      </li>
    );
  };
  const fact = (f: Fact) => {
    const to = factLink(f.id, admin);
    const words = factWords(f, cause.candidates);
    return (
      <li key={f.id} data-fact={f.id}>
        <span className={s.kind}>{t("cause.fact_kind." + f.kind, { defaultValue: f.kind })}</span>
        {to === null ? <span>{words}</span> : to.startsWith("#") ? <a href={to}>{words}</a> : <Link to={to}>{words}</Link>}
      </li>
    );
  };
  const answer = cause.model_answer ?? null;
  const hasModel = !!answer || !!cause.model_text || !!cause.model_skipped;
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
              {canRate && cause.model_text && <Rate incident={incident} of="model" rating={ratings.model} />}
            </div>
            {answer ? (
              <>
                <p className={s.by}>
                  <time dateTime={answer.at}>{formatTime(answer.at, i18n.language, tz)}</time> · {t("cause.confidence." + answer.confidence)}
                </p>
                <p className={s.cause}>{answer.summary}</p>
                {answer.claims.length > 0 && (
                  <ol className={s.claims}>
                    {answer.claims.map((c, i) => (
                      <li key={i}>
                        <p className={s.claim}>{c.text}</p>
                        <span className={s.rests}>{t("cause.rests_on")}</span>
                        <ul className={s.facts}>{c.facts.map(fact)}</ul>
                      </li>
                    ))}
                  </ol>
                )}
                {answerNotes(answer).map((n) => (
                  <p key={n.key} className={s.note}>
                    {t(n.key, { count: n.count })}
                  </p>
                ))}
              </>
            ) : (
              cause.model_text && <p className={s.cause}>{cause.model_text}</p>
            )}
            {!cause.model_text && cause.model_skipped && (
              <p className={s.by}>{t(cause.model_skipped === "bad_answer" ? "cause.bad_answer" : "cause.model_skipped")}</p>
            )}
            {ratings.model && <p className={s.by}>{t("cause.rated_model_" + ratings.model.verdict, { who: ratings.model.rated_by })}</p>}
          </div>
        )}
      </div>
    </section>
  );
}

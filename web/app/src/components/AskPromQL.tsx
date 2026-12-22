// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation } from "@tanstack/react-query";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { post } from "../api/client";
import f from "../routes/Form.module.css";
import { labelsText, reviewParts, type ChatRequest, type Suggestion } from "./askPromqlModel";
import s from "./AskPromQL.module.css";

// AskPromQL is "Ask in plain language" (spec 072): the person's question becomes a PromQL query the
// model proposes. Nothing leaves before the person has read exactly what is sent, and nothing is
// used until the person presses Use; the query fills the field above, and runs only from there.
export function AskPromQL({ onUse }: { onUse: (query: string) => void }) {
  const { t } = useTranslation();
  const ids = { question: useId(), query: useId(), title: useId() };
  const [question, setQuestion] = useState("");
  const [review, setReview] = useState<{ question: string; request: ChatRequest } | null>(null);
  const [proposal, setProposal] = useState<Suggestion | null>(null);
  const [edit, setEdit] = useState("");
  const [rated, setRated] = useState<"up" | "down" | null>(null);
  const q = question.trim();
  // The review is of this question only: changing the question asks for a new review.
  const reviewed = review !== null && review.question === q ? review.request : null;

  const preview = useMutation({
    // The question is the variable: the answer belongs to what was asked, not to what the box says by then.
    mutationFn: (asked: string) => post<{ request: ChatRequest }>("/ai/promql/preview", { question: asked }),
    onSuccess: (p, asked) => setReview({ question: asked, request: p.request }),
  });
  const ask = useMutation({
    mutationFn: () => post<Suggestion>("/ai/promql", { question: review?.question ?? q }),
    onSuccess: (sug) => {
      setProposal(sug);
      setEdit(sug.query);
      setRated(null);
    },
  });
  const rate = useMutation({
    mutationFn: (verdict: "up" | "down") => post("/ai/promql/rating", { token: proposal?.token ?? "", verdict }).then(() => verdict),
    onSuccess: (verdict) => setRated(verdict),
  });

  const parts = reviewed ? reviewParts(reviewed) : null;

  return (
    <section className={s.box} aria-labelledby={ids.title}>
      <h2 id={ids.title}>{t("promql_ask.title")}</h2>
      <p className={f.hint}>{t("promql_ask.explain")}</p>
      <div className={f.field}>
        <label htmlFor={ids.question}>{t("promql_ask.label")}</label>
        <textarea
          id={ids.question}
          className={s.question}
          value={question}
          rows={2}
          maxLength={1000}
          onChange={(e) => {
            setQuestion(e.target.value);
            setProposal(null);
          }}
        />
      </div>
      <div className={s.row}>
        <button type="button" className={s.secondary} onClick={() => preview.mutate(q)} disabled={!q || preview.isPending}>
          {t("promql_ask.review")}
        </button>
      </div>
      {preview.error && (
        <p className={s.error} role="alert">
          {preview.error.message}
        </p>
      )}

      {parts && (
        <div className={s.review}>
          <h3>{t("promql_ask.review_title")}</h3>
          <p className={s.hint}>{t("promql_ask.model", { model: reviewed?.model ?? "" })}</p>
          <h4>{t("promql_ask.system")}</h4>
          <pre className={s.pre} tabIndex={0} role="region" aria-label={t("promql_ask.system")}>
            {parts.system}
          </pre>
          <h4>{t("promql_ask.user")}</h4>
          <pre className={s.pre} tabIndex={0} role="region" aria-label={t("promql_ask.user")}>
            {parts.user}
          </pre>
          <div className={s.row}>
            <button type="button" className={f.primary} onClick={() => ask.mutate()} disabled={ask.isPending}>
              {ask.isPending ? t("promql_ask.waiting") : t("promql_ask.send")}
            </button>
          </div>
        </div>
      )}
      {ask.error && (
        <p className={s.error} role="alert">
          {ask.error.message}
        </p>
      )}

      {proposal && (
        <div className={s.proposal}>
          <h3>{t("promql_ask.proposal", { model: proposal.model })}</h3>
          <div className={f.field}>
            <label htmlFor={ids.query}>{t("promql_ask.query")}</label>
            <textarea id={ids.query} className={s.query} value={edit} rows={3} spellCheck={false} onChange={(e) => setEdit(e.target.value)} />
          </div>
          {proposal.check.error ? (
            <p className={s.error} role="alert">
              {t("promql_ask.run_failed", { detail: proposal.check.error })}
            </p>
          ) : (
            <>
              <p className={s.hint}>{t("promql_ask.series", { count: proposal.check.series })}</p>
              <ul className={s.sample}>
                {proposal.check.sample.map((l, i) => (
                  <li key={i}>{labelsText(l)}</li>
                ))}
              </ul>
            </>
          )}
          <div className={s.row}>
            <button type="button" className={f.primary} onClick={() => onUse(edit.trim())} disabled={!edit.trim()}>
              {t("promql_ask.use")}
            </button>
            <button
              type="button"
              className={s.secondary}
              onClick={() => {
                setProposal(null);
                setEdit("");
              }}
            >
              {t("promql_ask.discard")}
            </button>
          </div>
          <div className={s.row} role="group" aria-label={t("promql_ask.rate")}>
            <span className={s.hint}>{t("promql_ask.rate")}</span>
            <button type="button" className={s.secondary} aria-pressed={rated === "up"} onClick={() => rate.mutate("up")} disabled={rate.isPending}>
              {t("promql_ask.rate_up")}
            </button>
            <button type="button" className={s.secondary} aria-pressed={rated === "down"} onClick={() => rate.mutate("down")} disabled={rate.isPending}>
              {t("promql_ask.rate_down")}
            </button>
            {rated && <span role="status">{t("promql_ask.rated")}</span>}
          </div>
          {rate.error && (
            <p className={s.error} role="alert">
              {rate.error.message}
            </p>
          )}
        </div>
      )}
    </section>
  );
}

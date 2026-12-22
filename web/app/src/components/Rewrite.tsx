// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Fragment, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, post } from "../api/client";
import { fieldsOf, type Entry } from "../api/knowledge";
import s from "./Knowledge.module.css";
import r from "./Rewrite.module.css";

interface Proposal {
  rewrite: string;
  model: string;
  title: string;
  body: string;
  fields: Record<string, string>;
}

// Rewrite is spec 010's "Rewrite with AI" on a draft: the model's proposal beside the current
// text, and nothing changes until the person accepts it.
export function Rewrite({ entry }: { entry: Entry }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [proposal, setProposal] = useState<Proposal | null>(null);
  const ask = useMutation({
    mutationFn: () => post<Proposal>(`/knowledge/${entry.id}/rewrite`, undefined, { ifMatch: entry.version }),
    onSuccess: setProposal,
  });
  const accept = useMutation({
    mutationFn: (p: Proposal) => post<Entry>(`/knowledge/${entry.id}/rewrite/accept`, { rewrite: p.rewrite }, { ifMatch: entry.version }),
    onSuccess: () => {
      setProposal(null);
      void qc.invalidateQueries({ queryKey: ["knowledge"] });
    },
  });
  // The proposal arriving takes the Ask button away, and leaving gives it back: the focus follows.
  const askBtn = useRef<HTMLButtonElement>(null);
  const acceptBtn = useRef<HTMLButtonElement>(null);
  const hadProposal = useRef(false);
  const has = proposal !== null;
  useEffect(() => {
    if (has && !hadProposal.current) acceptBtn.current?.focus();
    if (!has && hadProposal.current) askBtn.current?.focus();
    hadProposal.current = has;
  }, [has]);
  const err = (ask.error ?? accept.error) as Error | null;
  const keys = fieldsOf[entry.type];

  const column = (title: string, heading: string, body: string, fields: Record<string, string>) => (
    <div className={r.column}>
      <h3>{heading}</h3>
      <p className={r.title}>{title}</p>
      <dl className={s.dl}>
        {keys
          .filter((k) => fields[k])
          .map((k) => (
            <Fragment key={k}>
              <dt>{t("knowledge.field." + k)}</dt>
              <dd className={s.text}>{fields[k]}</dd>
            </Fragment>
          ))}
      </dl>
      {body && <p className={s.text}>{body}</p>}
    </div>
  );

  return (
    <section className={s.panel} aria-labelledby="rewrite">
      <div className={s.head}>
        <h2 id="rewrite">{t("rewrite.title")}</h2>
        {!proposal && (
          <div className={s.tools}>
            <button ref={askBtn} type="button" className={s.secondary} onClick={() => ask.mutate()} disabled={ask.isPending} aria-busy={ask.isPending}>
              {ask.isPending ? t("rewrite.waiting") : t("rewrite.ask")}
            </button>
          </div>
        )}
      </div>
      {err && (
        <p className={s.error} role="alert">
          {err instanceof ApiError && err.code === "rewrite_expired" ? t("rewrite.expired") : err.message}
        </p>
      )}
      {!proposal && !ask.isPending && <p className={r.explain}>{t("rewrite.explain")}</p>}
      {ask.isPending && (
        <p className={r.explain} role="status">
          {t("rewrite.waiting_explain")}
        </p>
      )}
      {proposal && (
        <>
          <div className={r.compare}>
            {column(entry.title, t("rewrite.current"), entry.body, entry.fields)}
            {column(proposal.title, t("rewrite.proposal", { model: proposal.model }), proposal.body, proposal.fields)}
          </div>
          <div className={r.buttons}>
            <button ref={acceptBtn} type="button" className={s.primary} onClick={() => accept.mutate(proposal)} disabled={accept.isPending} aria-busy={accept.isPending}>
              {t("rewrite.accept")}
            </button>
            <button type="button" className={s.secondary} onClick={() => setProposal(null)} disabled={accept.isPending}>
              {t("rewrite.discard")}
            </button>
          </div>
        </>
      )}
    </section>
  );
}

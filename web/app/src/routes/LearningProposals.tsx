// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError } from "../api/client";
import { notesQueryKey, proposalsQueryKey, type Proposal, type ProposalsResponse } from "../api/learning";
import { Empty } from "../components/Empty";
import { Mark } from "../components/Mark";
import { PlanCard } from "../components/PlanCard";
import { planTitle } from "../components/planWords";
import { When } from "../components/When";
import s from "./Learning.module.css";
import c from "./settings/Lists.module.css";

const open = (p: Proposal) => p.state === "waiting" || p.state === "running";

// LearningProposals are the cards of the weekly study (spec 115): what waits, whole, to approve or
// decline, and one line for each decided before. A card that was open on this screen stays whole
// when it settles: what failed, the Undo and "decided elsewhere" are told there, not in a line.
export function LearningProposals({ data, isPending, error, onRetry }: { data: ProposalsResponse | undefined; isPending: boolean; error: unknown; onRetry: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [seen, setSeen] = useState<ReadonlySet<number>>(() => new Set());
  useEffect(() => {
    const ids = (data?.proposals ?? []).filter(open).map((p) => p.id);
    setSeen((prev) => (ids.every((id) => prev.has(id)) ? prev : new Set([...prev, ...ids])));
  }, [data]);
  if (isPending)
    return (
      <p className={c.empty} role="status" data-motion="wait">
        {t("common.loading")}
      </p>
    );
  if (error)
    return (
      <div className={c.empty}>
        <p className={s.error} role="alert">
          {error instanceof ApiError ? error.message : t("common.network_error")}
        </p>
        <button type="button" className={s.secondary} onClick={onRetry}>
          {t("learning.retry")}
        </button>
      </div>
    );
  const list = data?.proposals ?? [];
  const waiting = list.filter((p) => open(p) || seen.has(p.id));
  const past = list.filter((p) => !waiting.includes(p));
  const settled = () => {
    void qc.invalidateQueries({ queryKey: proposalsQueryKey });
    void qc.invalidateQueries({ queryKey: notesQueryKey });
    void qc.invalidateQueries({ queryKey: ["knowledge"] });
  };
  return (
    <div className={s.proposals}>
      <p className={s.lead}>{t("learning.proposals_lead")}</p>
      {waiting.length === 0 && <Empty>{t("learning.proposals_none")}</Empty>}
      {waiting.map((p) => (
        <PlanCard key={p.id} id={p.id} why={(count) => t(p.action === "accept_rewrites" ? "learning.why_rewrites" : "learning.why_archive", { count })} onSettled={settled} />
      ))}
      {past.length > 0 && (
        <section className={s.panel} aria-labelledby="past-proposals">
          <header className={s.groupHead}>
            <h2 id="past-proposals" className={s.groupTitle}>
              {t("learning.proposals_past")}
            </h2>
          </header>
          <ul className={s.noteList}>
            {past.map((p) => (
              <li key={p.id} className={s.noteRow} data-quiet="">
                <div className={s.noteBody}>
                  <p className={s.noteText}>{planTitle(p.action, p.items, t).text}</p>
                  {p.decided_by && <p className={s.noteMeta}>{p.decided_by}</p>}
                </div>
                <div className={s.noteActions}>
                  <Mark>{t("plan.state." + p.state)}</Mark>
                  <When at={p.created_at} since />
                </div>
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  );
}

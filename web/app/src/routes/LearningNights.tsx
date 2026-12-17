// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError } from "../api/client";
import { nightsQueryKey, notesQueryKey, undoNight, type Night, type NightsResponse } from "../api/learning";
import { can, useMe } from "../api/session";
import { Empty } from "../components/Empty";
import { Mark } from "../components/Mark";
import { When } from "../components/When";
import { Confirm } from "../forms/Confirm";
import { nightCountParts } from "./learningModel";
import s from "./Learning.module.css";
import c from "./settings/Lists.module.css";

interface LearningNightsProps {
  data: NightsResponse | undefined;
  isPending: boolean;
  isError: boolean;
  error: unknown;
  onRetry: () => void;
}

export function LearningNights({ data, isPending, isError, error, onRetry }: LearningNightsProps) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const me = useMe().data;
  const operator = can(me, "operator");
  const [undoing, setUndoing] = useState<Night | null>(null);
  const fmt = new Intl.NumberFormat(i18n.language);

  const undoMut = useMutation({
    mutationFn: (night: Night) => undoNight(night.id),
    onSuccess: () => {
      setUndoing(null);
      void qc.invalidateQueries({ queryKey: nightsQueryKey });
      void qc.invalidateQueries({ queryKey: notesQueryKey });
    },
  });

  if (isPending) {
    return (
      <p className={c.empty} role="status" data-motion="wait">
        {t("common.loading")}
      </p>
    );
  }

  if (isError) {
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
  }

  const nights = data?.nights ?? [];
  const modeOn = data?.next !== null && data?.next !== undefined;
  const hasUndoCol = operator && nights.some((n) => n.can_undo);

  if (nights.length === 0) {
    return (
      <Empty>
        {data?.studying
          ? t("learning.status_studying")
          : modeOn
            ? t("learning.nights_empty_on")
            : t("learning.nights_empty_off")}
      </Empty>
    );
  }

  return (
    <>
      <div className={c.wrap} role="region" aria-label={t("learning.nights_list")}>
        <table className={c.table}>
          <colgroup>
            <col className={s.colWhen} />
            <col className={s.colKind} />
            <col />
            <col className={s.colTokens} />
            {hasUndoCol && <col className={s.colNightAct} />}
          </colgroup>
          <thead>
            <tr>
              <th scope="col">{t("learning.col_when")}</th>
              <th scope="col">{t("learning.col_kind")}</th>
              <th scope="col">{t("learning.col_result")}</th>
              <th scope="col" className={c.right}>
                {t("learning.col_tokens")}
              </th>
              {hasUndoCol && (
                <th scope="col" className={c.right}>
                  <span className={c.sr}>{t("lists.col_actions")}</span>
                </th>
              )}
            </tr>
          </thead>
          <tbody>
            {nights.map((night) => {
              const parts = nightCountParts(night.counts).map((p) => t(p.key, { count: p.count }));
              const didText = parts.join(", ");
              const quiet = night.state === "missed" || night.state === "undone" || (night.state === "done" && parts.length === 0);
              const whenAt = night.started_at || night.due_at || night.ended_at;
              return (
                <tr key={night.id} className={c.row} data-quiet={quiet ? "" : undefined}>
                  <td className={c.cellFact}>
                    <When at={whenAt} since align="left" />
                  </td>
                  <td className={c.cellFact}>
                    <Mark>{t("learning.night_kind." + night.kind)}</Mark>
                  </td>
                  <td className={c.cellMain}>
                    <div className={s.nightLine}>
                      {night.state === "done" && (
                        <span className={didText ? s.nightSummary : s.nightQuiet}>
                          {didText || t("learning.night_nothing")}
                        </span>
                      )}
                      {night.state === "partial" && (
                        <>
                          <Mark tone="medium" dot>
                            {t("learning.night_state.partial")}
                          </Mark>
                          <span className={didText ? s.nightSummary : s.nightQuiet}>
                            {didText || t("learning.night_nothing")}
                          </span>
                        </>
                      )}
                      {night.state === "failed" && (
                        <Mark tone="high" dot>
                          {t("learning.night_state.failed")}
                        </Mark>
                      )}
                      {night.state === "missed" && <Mark>{t("learning.night_state.missed")}</Mark>}
                      {night.state === "undone" && (
                        <>
                          <Mark>{t("learning.night_state.undone")}</Mark>
                          <span className={s.nightQuiet}>
                            {night.undone_by ? t("learning.undone_by", { who: night.undone_by }) : t("learning.undone")}
                            {night.undone_at && (
                              <>
                                {" · "}
                                <When at={night.undone_at} inline />
                              </>
                            )}
                          </span>
                        </>
                      )}
                    </div>
                    {night.why && (
                      <span className={s.nightWhy}>
                        {t("learning.night_why." + night.why, { defaultValue: t("learning.night_why.model_failed") })}
                      </span>
                    )}
                  </td>
                  <td className={`${c.cellFact} ${c.right} ${c.mono}`}>
                    {night.tokens > 0 ? fmt.format(night.tokens) : <span className={c.muted}>—</span>}
                  </td>
                  {hasUndoCol && (
                    <td className={c.cellActions}>
                      {night.can_undo && (
                        <button type="button" className={s.actCompact} onClick={() => setUndoing(night)}>
                          {t("learning.undo")}
                        </button>
                      )}
                    </td>
                  )}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>

      <Confirm
        open={undoing !== null}
        title={t("learning.undo_title")}
        body={t("learning.undo_body")}
        consequences={[t("learning.undo_reverts"), t("learning.undo_keeps")]}
        action={t("learning.undo")}
        busy={undoMut.isPending}
        error={undoMut.error ? (undoMut.error instanceof ApiError ? undoMut.error.message : t("common.network_error")) : null}
        onConfirm={() => undoing && undoMut.mutate(undoing)}
        onCancel={() => {
          undoMut.reset();
          setUndoing(null);
        }}
      />
    </>
  );
}

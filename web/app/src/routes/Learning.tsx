// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import { useAgent } from "../api/agent";
import { ApiError } from "../api/client";
import { listNights, listProposals, nightsQueryKey, notesQueryKey, proposalsQueryKey, studyNow, type NightsResponse } from "../api/learning";
import { can, useMe } from "../api/session";
import { BackLink } from "../components/BackLink";
import { Segmented } from "../components/Segmented";
import { ago, useTimeZone } from "../components/Time";
import { useNow } from "../components/useNow";
import { formatClockHour, lastCompletedNight, nightCountParts } from "./learningModel";
import { LearningNights } from "./LearningNights";
import { LearningNotes } from "./LearningNotes";
import { LearningProposals } from "./LearningProposals";
import s from "./Learning.module.css";

export type LearningTab = "notes" | "nights" | "proposals";

const tabPaths: Record<LearningTab, string> = {
  notes: "/conversations/notes",
  nights: "/conversations/nights",
  proposals: "/conversations/proposals",
};

// Learning hosts the tabs of Epibot's learning mode (spec 115): What Epibot knows
// (/conversations/notes), Nights (/conversations/nights) and, for who may decide them, Proposals
// (/conversations/proposals), reached from Conversations.
export default function Learning({ tab }: { tab: LearningTab }) {
  const { t, i18n } = useTranslation();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const tz = useTimeZone();
  const now = useNow();
  const me = useMe().data;
  const admin = can(me, "admin");
  const agent = useAgent();
  const agentName = agent.data?.name || "Epibot";
  const [studyError, setStudyError] = useState<string | null>(null);

  const nights = useQuery({
    queryKey: nightsQueryKey,
    queryFn: listNights,
    refetchInterval: (q) => (q.state.data?.studying ? 2_000 : false),
  });

  // Only who may decide them sees the proposals.
  const operator = can(me, "operator");
  const proposals = useQuery({ queryKey: proposalsQueryKey, queryFn: listProposals, enabled: operator });
  const waiting = proposals.data?.waiting ?? 0;

  // When a running study finishes, refresh the notes list too.
  const wasStudying = useRef(false);
  const isStudying = Boolean(nights.data?.studying);
  useEffect(() => {
    if (wasStudying.current && !isStudying) {
      void qc.invalidateQueries({ queryKey: notesQueryKey });
    }
    wasStudying.current = isStudying;
  }, [isStudying, qc]);

  const runStudy = useMutation({
    mutationFn: studyNow,
    onSuccess: () => {
      setStudyError(null);
      void qc.invalidateQueries({ queryKey: nightsQueryKey });
    },
    onError: (e) => setStudyError(e instanceof ApiError ? e.message : t("common.network_error")),
  });

  const data = nights.data;
  const modeOn = Boolean(data?.next);
  const studying = isStudying || runStudy.isPending;

  return (
    <div className={s.page}>
      <BackLink to="/conversations" label={t("agent.list")} />
      <header className={s.head}>
        <div className={s.titleBlock}>
          <h1>{t("learning.title", { name: agentName })}</h1>
          <StatusLine data={data} admin={admin} lang={i18n.language} tz={tz} now={now} />
        </div>
        {tab === "nights" && admin && (
          <div className={s.headActions}>
            <button
              type="button"
              className={s.primary}
              disabled={studying || (data !== undefined && !data.can_study)}
              aria-busy={studying}
              onClick={() => runStudy.mutate()}
            >
              {studying ? t("learning.studying_now") : t("learning.study_now")}
            </button>
          </div>
        )}
      </header>

      {tab === "nights" && admin && data && !data.can_study && data.why_not && (
        <p className={s.whyNotNote}>{t("learning.why_not_short." + data.why_not)}</p>
      )}
      {tab === "nights" && studyError && (
        <p className={s.error} role="alert">
          {studyError}
        </p>
      )}

      <div className={s.tabs}>
        <Segmented<LearningTab>
          label={t("learning.tabs")}
          value={tab}
          onChange={(v) => navigate(tabPaths[v])}
          options={[
            { value: "notes", label: t("learning.tab_notes") },
            { value: "nights", label: t("learning.tab_nights") },
            ...(operator ? [{ value: "proposals" as const, label: waiting > 0 ? t("learning.tab_proposals_n", { count: waiting }) : t("learning.tab_proposals") }] : []),
          ]}
        />
      </div>

      {tab === "proposals" && operator ? (
        <LearningProposals data={proposals.data} isPending={proposals.isPending} error={proposals.error} onRetry={() => void proposals.refetch()} />
      ) : tab === "notes" || tab === "proposals" ? (
        <LearningNotes modeOn={modeOn} hasNights={(data?.nights.length ?? 0) > 0} />
      ) : (
        <LearningNights
          data={data}
          isPending={nights.isPending}
          isError={nights.isError}
          error={nights.error}
          onRetry={() => void nights.refetch()}
        />
      )}
    </div>
  );
}

function StatusLine({
  data,
  admin,
  lang,
  tz,
  now,
}: {
  data: NightsResponse | undefined;
  admin: boolean;
  lang: string;
  tz: string | undefined;
  now: number;
}) {
  const { t } = useTranslation();
  if (!data) return null;

  if (data.studying) {
    return (
      <p className={s.statusLine} role="status">
        {t("learning.status_studying")}
      </p>
    );
  }

  if (data.next) {
    const time = formatClockHour(data.next, tz);
    const last = lastCompletedNight(data.nights);
    if (!last) {
      return <p className={s.statusLine}>{t("learning.status_on_none", { time })}</p>;
    }
    const when = ago(last.ended_at, now, lang);
    const added = last.counts?.added ?? 0;
    let did: string;
    if (added > 0) {
      did = t("learning.status_wrote", { count: added });
    } else {
      const parts = nightCountParts(last.counts).map((p) => t(p.key, { count: p.count }));
      did = parts.length > 0 ? t("learning.status_changed", { what: parts.join(", ") }) : t("learning.status_nothing");
    }
    return <p className={s.statusLine}>{t("learning.status_on_last", { time, ago: when, did })}</p>;
  }

  const where = `${t("nav.settings")} › ${t("settings.area.ai.title")}`;
  return (
    <p className={s.statusLine}>
      {t("learning.status_off_prefix")}{" "}
      {admin ? <Link to="/settings/ai">{where}</Link> : where}
      {t("learning.status_off_suffix")}
    </p>
  );
}

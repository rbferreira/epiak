// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, get, post } from "../api/client";
import { LiveProvider, refetchEvery, useLive } from "../api/live";
import type { Me } from "../api/session";
import { Brand } from "../components/Brand";
import { bySeverity, SeverityBadge, StateBadge } from "../components/Status";
import { formatTime, Since } from "../components/Time";
import { holdLook } from "../theme/theme";
import { useNow } from "../components/useNow";
import { useAlertsNow } from "../components/useAlertsNow";
import { activeAlerts, allWell, ordered, type Overview } from "./overview-data";
import { ChartGrid, ChartsWall, type BoardAnswer, type BoardChart } from "./PanelBoard";
import s from "./Panel.module.css";

type Phase = "claiming" | "ready" | "refused" | "revoked" | "none";

// Panel is the overview, a board of charts, or both on a wall (US5, spec 024): opened once with the
// link's code, then read-only and live for as long as the access is not revoked. It never asks for
// a login.
export default function Panel() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [phase, setPhase] = useState<Phase>("claiming");

  // A wall is always Instrument, solid and plain, whatever look this device chose (DESIGN.md §8).
  useEffect(() => holdLook("instrument"), []);

  useEffect(() => {
    const code = window.location.hash.slice(1);
    // The code leaves the address bar at once: it worked or not, it never works twice.
    if (code) window.history.replaceState(null, "", "/panel");
    const go = async () => {
      if (code) {
        try {
          await post("/panels/claim", { code }, { quiet401: true });
        } catch (e) {
          setPhase(e instanceof ApiError && e.status === 401 ? "refused" : "none");
          return;
        }
      }
      try {
        const me = await get<Me>("/me", { quiet401: true });
        setPhase(me.kind === "panel" ? "ready" : "none");
      } catch {
        setPhase("none");
      }
    };
    void go();
  }, []);

  const onBye = useCallback(
    (reason: string) => {
      if (reason === "revoked" || reason === "session_ended") {
        setPhase("revoked");
        qc.clear();
      }
    },
    [qc],
  );

  if (phase === "claiming") return <Message text={t("common.loading")} />;
  if (phase === "refused") return <Message title={t("panel.refused_title")} text={t("panel.refused")} />;
  if (phase === "revoked") return <Message title={t("panel.revoked_title")} text={t("panel.revoked")} />;
  if (phase === "none") return <Message title={t("panel.none_title")} text={t("panel.none")} />;
  return (
    <LiveProvider onBye={onBye}>
      <Display onRevoked={() => setPhase("revoked")} />
    </LiveProvider>
  );
}

// Display asks what the panel shows, and draws that: the overview as it always was, a board of
// charts, or the overview's verdict and incidents above a board.
function Display({ onRevoked }: { onRevoked: () => void }) {
  const live = useLive();
  const q = useQuery({
    queryKey: ["panel-board"],
    queryFn: () => get<BoardAnswer>("/panel/charts", { quiet401: true }),
    refetchInterval: refetchEvery(live),
    retry: (n, e) => !(e instanceof ApiError && e.status === 401) && n < 2,
  });
  useEffect(() => {
    if (q.error instanceof ApiError && q.error.status === 401) onRevoked();
  }, [q.error, onRevoked]);
  const { t } = useTranslation();
  if (!q.data) return <Message text={t("common.loading")} />;
  if (q.data.content === "charts") return <ChartsWall charts={q.data.charts} updatedAt={q.dataUpdatedAt} />;
  return <Wall onRevoked={onRevoked} board={q.data.content === "charts_alerts" ? q.data.charts : null} />;
}

function Message({ title, text }: { title?: string; text: string }) {
  return (
    <main className={s.message}>
      <Brand />
      {title && <h1>{title}</h1>}
      <p>{text}</p>
    </main>
  );
}

// Wall is the overview laid out to be read from across a room: the verdict, the incidents, and
// every object as a tile, problems first.
function Wall({ onRevoked, board }: { onRevoked: () => void; board: BoardChart[] | null }) {
  const { t, i18n } = useTranslation();
  const live = useLive();
  const now = useNow();
  const q = useQuery({
    queryKey: ["overview"],
    queryFn: () => get<Overview>("/overview", { quiet401: true }),
    refetchInterval: refetchEvery(live),
    retry: (n, e) => !(e instanceof ApiError && e.status === 401) && n < 2,
  });
  const [lastUpdate, setLastUpdate] = useState<number>(0);
  useEffect(() => {
    if (q.dataUpdatedAt) setLastUpdate(q.dataUpdatedAt);
  }, [q.dataUpdatedAt]);
  useEffect(() => {
    if (q.error instanceof ApiError && q.error.status === 401) onRevoked();
  }, [q.error, onRevoked]);
  const data = q.data;
  const rows = useMemo(() => (data ? ordered(data.objects) : []), [data]);
  const alertsNow = useAlertsNow(data?.incidents ?? []);
  const incidents = useMemo(() => (data ? activeAlerts(data.incidents, alertsNow).sort(bySeverity) : []), [data, alertsNow]);
  if (!data) return <Message text={t("common.loading")} />;
  const ok = allWell(data, alertsNow);
  const stale = live !== "live";

  return (
    <main className={s.wall} data-ok={ok ? "" : undefined}>
      <header className={s.top}>
        <p className={s.verdict}>
          {ok && !data.counts.up && !data.counts.maintenance && !data.counts.restarting && data.counts.unknown
            ? t("overview.waiting", { count: data.counts.unknown })
            : ok
            ? t("overview.all_well", { count: (data.counts.up ?? 0) + (data.counts.maintenance ?? 0) + (data.counts.restarting ?? 0) })
            : t("overview.problems", { count: incidents.length })}
        </p>
        <p className={stale ? s.stale : s.fresh} role="status">
          {stale
            ? t("panel.not_live", { time: lastUpdate ? formatTime(new Date(lastUpdate).toISOString(), i18n.language) : "–" })
            : t("live.live")}
        </p>
      </header>
      {incidents.length > 0 && (
        <ol className={s.incidents}>
          {incidents.map((i) => (
            <li key={i.id} data-severity={i.severity}>
              <SeverityBadge severity={i.severity} />
              <strong>{i.title || i.root_name}</strong>
              <span>{i.reason}</span>
              <Since iso={i.opened_at} now={now} />
              {i.acknowledged_by && <span className={s.taken}>{t("overview.taken_by", { name: i.acknowledged_by })}</span>}
            </li>
          ))}
        </ol>
      )}
      {board ? (
        <ChartGrid charts={board} />
      ) : (
        <ul className={s.tiles}>
          {rows.map((r) => (
            <li key={r.key} data-state={r.state} data-problems={r.problems > 0 ? "" : undefined}>
              <span className={s.name}>{r.name}</span>
              <StateBadge state={r.state} belowPlan={r.below_plan} kind={r.restart_kind} />
              {r.problems > 0 && <span className={s.problems}>{t("overview.parts_failing", { count: r.problems })}</span>}
            </li>
          ))}
        </ul>
      )}
    </main>
  );
}

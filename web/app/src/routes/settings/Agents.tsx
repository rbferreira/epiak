// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, get, post } from "../../api/client";
import { ago, dayTime, formatTime, useTimeZone } from "../../components/Time";
import { useNow } from "../../components/useNow";
import { SettingsFrame } from "../../components/SettingsFrame";
import f from "../Form.module.css";
import { useView, ViewCounters } from "./ListParts";
import c from "./Lists.module.css";
import { agentViews, finished, inView, reasons, sorted, viewCounts, type AgentRow, type AgentView } from "./agentsModel";

interface Agent extends AgentRow {
  arch?: string;
}

interface Update {
  id: number;
  host: string;
  from_version: string;
  to_version: string;
  wave: number;
  state: string;
  finished_at: string | null;
  error: string;
}

// Agents lists the agents with their versions and updates them one by one or all in waves, followed
// live (spec 006 story 6, ADR-0008), as a list of things (spec 079): it opens on the agents that need
// someone, silent or behind, when there is one; a current agent is one line with its version.
export default function Agents() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const qc = useQueryClient();
  const now = useNow();
  const updates = useQuery({
    queryKey: ["agent-updates"],
    queryFn: () => get<Update[]>("/agent-updates?limit=50"),
    // While one runs, read every 3 s (research R12).
    refetchInterval: (q) => ((q.state.data ?? []).some((u) => !finished(u)) ? 3000 : false),
  });
  const running = (updates.data ?? []).some((u) => !finished(u));
  // The agents' versions are read as often while updates run, and once more when they end: an
  // updated agent must not still show its old version and an Update button.
  const agents = useQuery({ queryKey: ["agents"], queryFn: () => get<Agent[]>("/agents"), refetchInterval: running ? 3000 : false });
  useEffect(() => {
    if (!running) void qc.invalidateQueries({ queryKey: ["agents"] });
  }, [running, qc]);
  const [error, setError] = useState<string | null>(null);
  const run = async (path: string) => {
    setError(null);
    try {
      await post(path);
      await qc.invalidateQueries({ queryKey: ["agent-updates"] });
      await qc.invalidateQueries({ queryKey: ["agents"] });
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  const latest = new Map<string, Update>();
  for (const u of updates.data ?? []) if (!latest.has(u.host)) latest.set(u.host, u);
  const last = (host: string) => latest.get(host);
  const all = agents.data ?? [];
  const n = viewCounts(all, last);
  const behind = all.filter((a) => a.behind).length;
  const versions = new Set(all.filter((a) => !a.behind).map((a) => a.version));
  const [view, choose] = useView<AgentView>(agentViews, agents.isSuccess ? (n.attention > 0 ? "attention" : "all") : null);
  const list = view ? sorted(all, last).filter((a) => inView(a, last(a.host), view)) : [];

  return (
    <SettingsFrame
      area="agents"
      description={behind ? t("agents.behind", { count: behind }) : t("agents.all_current")}
      actions={
        behind > 0 && !running ? (
          <button type="button" className={f.primary} onClick={() => void run("/agents/update")}>
            {t("agents.update_all")}
          </button>
        ) : undefined
      }
    >
      {error && (
        <p className={f.error} role="alert">
          {error}
        </p>
      )}
      {agents.isSuccess && all.length === 0 ? (
        <p className={c.empty}>{t("agents.none")}</p>
      ) : (
        <>
          <ViewCounters<AgentView>
            label={t("agents.views")}
            view={view}
            onChoose={choose}
            views={[
              { view: "attention", label: t("agents.view_attention"), count: agents.isSuccess ? n.attention : undefined, alert: true, context: t("agents.ctx_attention") },
              { view: "current", label: t("agents.view_current"), count: agents.isSuccess ? n.current : undefined, context: [...versions].sort().join(" · ") },
              { view: "all", label: t("agents.view_all"), count: agents.isSuccess ? n.all : undefined, context: "" },
            ]}
          />
          {view && list.length === 0 ? (
            <p className={c.empty}>{t("agents.empty_" + view)}</p>
          ) : (
            <div className={c.wrap} role="region" aria-label={t("agents.list")} aria-live="polite">
              <table className={c.table}>
                <colgroup>
                  <col />
                  <col style={{ width: 150 }} />
                  <col style={{ width: 210 }} />
                  <col style={{ width: 150 }} />
                </colgroup>
                <thead>
                  <tr>
                    <th scope="col">{t("agents.col_agent")}</th>
                    <th scope="col">{t("agents.col_version")}</th>
                    <th scope="col">{t("agents.col_link")}</th>
                    <th scope="col">
                      <span className={c.sr}>{t("lists.col_actions")}</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {list.map((a) => {
                    const u = last(a.host);
                    const why = reasons(a, u);
                    const updating = u && !finished(u);
                    // The second line only says something: why it needs someone, or the update going on.
                    const facts: string[] = [];
                    if (updating) facts.push(t("agents.update_running", { wave: u.wave, to: u.to_version }));
                    else if (u?.state === "failed") facts.push(t("agents.update_failed", { to: u.to_version, error: u.error }));
                    if (!a.connected && a.last_seen_at) facts.push(t("agents.seen_at", { when: dayTime(a.last_seen_at, i18n.language, tz) }));
                    if (why.length > 0 && a.arch) facts.push(a.arch);
                    return (
                      <tr key={a.host} className={c.row} data-attention={why.length > 0 ? "" : undefined}>
                        <td className={c.cellMain}>
                          <span className={c.line1}>
                            <Link to={`/hosts/${encodeURIComponent(a.host)}`} className={c.name}>
                              {a.host}
                            </Link>
                            {why.map((r) => (
                              <span key={r} className={c.badge} data-level={r === "failed" ? "critical" : "medium"}>
                                {t("agents.why_" + r)}
                              </span>
                            ))}
                          </span>
                          {facts.length > 0 && (
                            <span className={c.sub} title={facts.join(" · ")}>
                              {facts.join(" · ")}
                            </span>
                          )}
                        </td>
                        <td className={c.cellFact}>
                          <span className={c.mono}>{updating ? `${u.from_version} → ${u.to_version}` : a.version}</span>
                        </td>
                        <td className={c.cellFact}>
                          {a.connected ? (
                            <span className={c.muted}>{t("agents.connected")}</span>
                          ) : (
                            <span title={a.last_seen_at ? formatTime(a.last_seen_at, i18n.language, tz) : undefined}>
                              {a.last_seen_at ? t("agents.silent_for", { when: ago(a.last_seen_at, now, i18n.language) }) : t("agents.never_seen")}
                            </span>
                          )}
                        </td>
                        <td className={c.cellActions}>
                          {a.behind && a.connected && !updating && (
                            <button type="button" className={f.secondary} onClick={() => void run(`/hosts/${encodeURIComponent(a.host)}/agent/update`)}>
                              {t("agents.update")}
                            </button>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
    </SettingsFrame>
  );
}

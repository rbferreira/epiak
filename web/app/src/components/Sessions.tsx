// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, del, get, post } from "../api/client";
import { LoadFailed } from "./LoadFailed";
import { Mark } from "./Mark";
import { dayTime, Since, useTimeZone } from "./Time";
import { useNow } from "./useNow";
import { describeAgent, sortSessions, type SessionInfo } from "./sessionsModel";
import c from "../routes/settings/Lists.module.css";
import f from "../routes/Form.module.css";

// Sessions lists the active sessions of the signed-in user (userId omitted) or, for an
// administrator, of another user (spec 089, US7), as a list of things (DESIGN.md §4): this session
// first, then the most recently used, two lines each, one action per row. Ending one takes effect
// at its next request.
export function Sessions({ userId, name }: { userId?: number; name?: string }) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const now = useNow();
  const tz = useTimeZone();
  const base = userId === undefined ? "/me/sessions" : `/users/${userId}/sessions`;
  const key = ["sessions", userId ?? "me"];
  const list = useQuery({ queryKey: key, queryFn: () => get<SessionInfo[]>(base) });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(""); // what is being ended: a session's id, or "others"
  const table = useRef<HTMLTableElement>(null);
  const refresh = () => qc.invalidateQueries({ queryKey: key });
  const act = async (what: string, fn: () => Promise<unknown>) => {
    setError("");
    setBusy(what);
    try {
      await fn();
      await refresh();
      table.current?.focus(); // the row that had the button is gone: the focus stays on the list
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setBusy("");
    }
  };
  const rows = sortSessions(list.data ?? []);
  const others = rows.filter((s) => !s.current).length;
  const describe = (s: SessionInfo) => {
    const { browser, os } = describeAgent(s.user_agent);
    if (browser && os) return t("sessions.browser_on", { browser, os });
    return browser || os || t("sessions.unknown_browser");
  };
  return (
    <div className={f.form}>
      {list.isPending && (
        <p role="status" data-motion="wait">
          {t("common.loading")}
        </p>
      )}
      <LoadFailed query={list} />
      {list.data && rows.length === 0 && <p className={c.empty}>{t("sessions.none")}</p>}
      {rows.length > 0 && (
        <div className={c.wrap}>
          <table ref={table} tabIndex={-1} className={c.table} aria-label={name ? t("sessions.of", { name }) : t("sessions.title")}>
            <colgroup>
              <col />
              <col style={{ width: "9rem" }} />
              <col style={{ width: "8rem" }} />
            </colgroup>
            <thead>
              <tr>
                <th scope="col">{t("sessions.col_session")}</th>
                <th scope="col">{t("sessions.col_last_used")}</th>
                <th scope="col">
                  <span className={c.sr}>{t("sessions.col_action")}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((s) => (
                <tr key={s.id} className={c.row} data-testid="session-row">
                  <td>
                    <div className={c.line1}>
                      <span className={c.name}>{describe(s)}</span>
                      {s.current && <Mark data-level="quiet">{t("sessions.this_one")}</Mark>}
                      {s.second_factor === "recovery" && <Mark tone="medium">{t("sessions.by_recovery")}</Mark>}
                    </div>
                    <div className={c.meta}>
                      <span>{s.source}</span>
                      <span>{t("sessions.started", { when: dayTime(s.created_at, i18n.language, tz) })}</span>
                      {s.second_factor === "totp" && <span>{t("sessions.with_code")}</span>}
                    </div>
                  </td>
                  <td className={c.mono}>
                    <Since iso={s.last_seen_at} now={now} />
                  </td>
                  <td className={c.cellActions}>
                    {!s.current && (
                      <button type="button" className={f.secondary} aria-busy={busy === s.id} disabled={busy !== ""} onClick={() => void act(s.id, () => del(`${base}/${encodeURIComponent(s.id)}`))}>
                        {t("sessions.end")}
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {others > 0 && (
        <div className={f.buttons}>
          <button
            type="button"
            className={f.secondary}
            aria-busy={busy === "others"}
            disabled={busy !== ""}
            onClick={() => void act("others", () => (userId === undefined ? post("/me/sessions/end-others") : del(base)))}
          >
            {userId === undefined ? t("sessions.end_others", { count: others }) : t("sessions.end_all", { count: others })}
          </button>
        </div>
      )}
      {error && (
        <p className={f.error} role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

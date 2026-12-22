// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { get } from "../../api/client";
import { Empty } from "../../components/Empty";
import { LoadFailed } from "../../components/LoadFailed";
import { formatTime, useTimeZone } from "../../components/Time";
import { SettingsFrame } from "../../components/SettingsFrame";
import f from "../Form.module.css";
import h from "../Host.module.css";

export interface Channel {
  id: number;
  name: string;
  kind: "telegram" | "webhook" | "email" | "ntfy" | "discord" | "slack";
  language: string;
  chat_id?: string;
  url?: string;
  host?: string; // email (spec 037)
  port?: number;
  security?: string;
  username?: string;
  from?: string;
  to?: string[];
  topic?: string; // ntfy
  url_has_credentials?: boolean;
  has_secret: boolean;
  templates: Record<string, string>;
  enabled: boolean;
  version: number;
  secret_once?: string;
  quiet_hours?: { from: string; to: string; days: number[]; always_from: string } | null; // spec 080
  status?: { last_sent_at: string | null; last_error: string; pending: number; held?: number };
}

// Channels lists who is told (spec 006 story 2): each channel with its last delivery, and the way
// to add another.
export default function Channels() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const list = useQuery({ queryKey: ["channels"], queryFn: () => get<Channel[]>("/channels") });
  return (
    <SettingsFrame
      area="channels"
      wide
      actions={
        <Link to="/channels/new" className={f.primary}>
          {t("channels.add")}
        </Link>
      }
    >
      <LoadFailed query={list} />
      {list.data && list.data.length === 0 ? (
        <Empty>{t("channels.none")}</Empty>
      ) : (
        <ul className={`${h.list} ${h.stack}`}>
          {(list.data ?? []).map((c) => (
            <li key={c.id}>
              <Link to={`/settings/channels/${c.id}`} className={h.mono}>
                {c.name}
              </Link>
              <span className={h.muted}>
                {t("channels.kind_" + c.kind)} · {t("language." + c.language)}
                {!c.enabled && ` · ${t("channels.disabled")}`}
                {c.quiet_hours && ` · ${t("channels.quiet_short", { from: c.quiet_hours.from, to: c.quiet_hours.to })}`}
              </span>
              <span className={c.status?.last_error ? f.error : h.muted}>
                {c.status?.last_error
                  ? t("channels.last_error", { error: c.status.last_error })
                  : c.status?.last_sent_at
                    ? t("channels.last_sent", { when: formatTime(c.status.last_sent_at, i18n.language, tz) })
                    : t("channels.never_sent")}
              </span>
            </li>
          ))}
        </ul>
      )}
    </SettingsFrame>
  );
}

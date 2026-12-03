// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, post } from "../../api/client";
import s from "../../forms/Forms.module.css";
import f from "../Form.module.css";
import type { Channel } from "./Channels";

export interface Templates {
  variables: string[];
  events: { event: string; defaults: Record<string, string> }[];
}

// The events a person writes for; the rest (headers, lines, lifecycle) keep their defaults here
// and are still editable through the API and the configuration file.
export const editableEvents = ["opened", "reminder", "unstable", "still_down", "resolved", "watch", "test"];

// debounce returns value once it has stopped changing for ms.
export function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const id = setTimeout(() => setV(value), ms);
    return () => clearTimeout(id);
  }, [value, ms]);
  return v;
}

// TemplateEditor edits a channel's messages with the result beside them (ADR-0005, FR-006): the
// preview is the server's own rendering of an example incident, in the channel's language, 300 ms
// after typing stops; a mistake says what is wrong before anything is saved. Saving goes through
// the Channel screen's single SaveBar.
export function TemplateEditor({
  channel,
  catalog,
  drafts,
  onChange,
}: {
  channel: Channel;
  catalog: Templates | undefined;
  drafts: Record<string, string>;
  onChange: (next: Record<string, string>) => void;
}) {
  const { t } = useTranslation();
  const id = useId();
  const events = (catalog?.events ?? []).filter((e) => editableEvents.includes(e.event));
  const [event, setEvent] = useState("opened");
  const defaultText = events.find((e) => e.event === event)?.defaults[channel.language] ?? "";
  const text = drafts[event] ?? defaultText;
  const typed = useDebounced(text, 300);
  const preview = useQuery({
    queryKey: ["channel", channel.id, "preview", event, typed],
    queryFn: () => post<{ text: string }>(`/channels/${channel.id}/preview`, { event, template: typed }),
    enabled: catalog !== undefined,
    retry: false,
  });

  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("templates.title")}</h2>
        <p>{t("templates.explain")}</p>
        {catalog && (
          <p className={s.example}>
            {catalog.variables.map((v) => `{${v}}`).join(" ")}
          </p>
        )}
      </div>
      <div className={f.box}>
        <div className={f.field}>
          <label htmlFor={id + "-event"}>{t("templates.event")}</label>
          <select id={id + "-event"} value={event} onChange={(e) => setEvent(e.target.value)}>
            {events.map((e) => (
              <option key={e.event} value={e.event}>
                {t("templates.event_" + e.event)}
                {drafts[e.event] !== undefined && drafts[e.event] !== e.defaults[channel.language] ? " •" : ""}
              </option>
            ))}
          </select>
        </div>
        <div className={f.field}>
          <label htmlFor={id + "-text"}>{t("templates.text")}</label>
          <textarea id={id + "-text"} rows={6} value={text} onChange={(e) => onChange({ ...drafts, [event]: e.target.value })} spellCheck={false} />
        </div>
        <div className={f.field}>
          <span className={f.legend}>{t("templates.preview")}</span>
          {preview.isError ? (
            <p className={s.fieldError} role="alert">
              {preview.error instanceof ApiError ? preview.error.message : t("common.network_error")}
            </p>
          ) : (
            <pre className={s.preview} aria-live="polite">
              {preview.data?.text ?? "…"}
            </pre>
          )}
        </div>
        <div className={f.buttons}>
          <button
            type="button"
            className={f.secondary}
            disabled={drafts[event] === undefined}
            onClick={() => onChange(Object.fromEntries(Object.entries(drafts).filter(([e]) => e !== event)))}
          >
            {t("templates.back_to_default")}
          </button>
        </div>
      </div>
    </section>
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, get, patch, post } from "../../api/client";
import { useUnsaved } from "../../forms/useUnsaved";
import f from "../Form.module.css";
import s from "../../forms/Forms.module.css";
import type { Channel } from "./Channels";

interface Templates {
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
// after typing stops; a mistake says what is wrong before anything is saved.
export function TemplateEditor({ channel }: { channel: Channel }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const id = useId();
  const catalog = useQuery({ queryKey: ["templates"], queryFn: () => get<Templates>("/templates") });
  const events = (catalog.data?.events ?? []).filter((e) => editableEvents.includes(e.event));
  const [event, setEvent] = useState("opened");
  const defaultText = events.find((e) => e.event === event)?.defaults[channel.language] ?? "";
  const [drafts, setDrafts] = useState<Record<string, string>>(channel.templates ?? {});
  const text = drafts[event] ?? defaultText;
  const typed = useDebounced(text, 300);
  const preview = useQuery({
    queryKey: ["channel", channel.id, "preview", event, typed],
    queryFn: () => post<{ text: string }>(`/channels/${channel.id}/preview`, { event, template: typed }),
    enabled: catalog.isSuccess,
    retry: false,
  });
  const [saved, setSaved] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const dirty = JSON.stringify(drafts) !== JSON.stringify(channel.templates ?? {});
  const leave = useUnsaved(dirty);

  const save = async () => {
    setError(null);
    try {
      const out = Object.fromEntries(Object.entries(drafts).filter(([e, v]) => v !== events.find((x) => x.event === e)?.defaults[channel.language]));
      await patch(`/channels/${channel.id}`, { templates: out }, { ifMatch: channel.version });
      await qc.invalidateQueries({ queryKey: ["channel", String(channel.id)] });
      setSaved(t("templates.saved"));
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };

  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("templates.title")}</h2>
        <p>{t("templates.explain")}</p>
        {catalog.data && (
          <p className={s.example}>
            {catalog.data.variables.map((v) => `{${v}}`).join(" ")}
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
          <textarea id={id + "-text"} rows={6} value={text} onChange={(e) => setDrafts({ ...drafts, [event]: e.target.value })} spellCheck={false} />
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
        {error && (
          <p className={f.error} role="alert">
            {error}
          </p>
        )}
        {saved && !dirty && (
          <p className={f.ok} role="status">
            {saved}
          </p>
        )}
        <div className={f.buttons}>
          <button type="button" className={f.primary} disabled={!dirty} onClick={save}>
            {t("templates.save")}
          </button>
          <button type="button" className={f.secondary} disabled={!dirty} onClick={() => setDrafts(channel.templates ?? {})}>
            {t("common.cancel")}
          </button>
          <button
            type="button"
            className={f.secondary}
            disabled={drafts[event] === undefined}
            onClick={() => setDrafts(Object.fromEntries(Object.entries(drafts).filter(([e]) => e !== event)))}
          >
            {t("templates.back_to_default")}
          </button>
        </div>
      </div>
      {leave}
    </section>
  );
}

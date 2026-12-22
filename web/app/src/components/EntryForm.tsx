// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useId, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { fieldsOf, longFields, missing, types, withType, type EntryInput, type EntryType } from "../api/knowledge";
import s from "./Knowledge.module.css";

interface Props {
  initial: EntryInput;
  // offered: subjects proposed as boxes to tick (the object, its host, labels, checks).
  offered: string[];
  // confirming: the submit makes it knowledge, so a resolution needs its fix.
  confirming: boolean;
  submitLabel: string;
  busy?: boolean;
  error?: string;
  onSubmit: (input: EntryInput) => void;
  onCancel?: () => void;
  extra?: ReactNode; // more buttons beside the submit (discard)
}

// EntryForm writes one knowledge entry: its type, then the type's fields, what it is about, and a
// free text. The server checks again; this only says early what is missing.
export function EntryForm({ initial, offered, confirming, submitLabel, busy, error, onSubmit, onCancel, extra }: Props) {
  const { t } = useTranslation();
  const id = useId();
  const [input, setInput] = useState<EntryInput>(initial);
  const [extraSubject, setExtraSubject] = useState("");
  const [tried, setTried] = useState(false);
  const all = [...offered, ...input.subjects.filter((x) => !offered.includes(x))];
  const lacking = missing(input, confirming);
  // What the summary of what is missing names, the control says too: invalid, and described by it.
  const flag = (k: string) => (tried && lacking.includes(k) ? { "aria-invalid": true as const, "aria-describedby": id + "missing" } : {});

  const setField = (k: string, v: string) => setInput((p) => ({ ...p, fields: { ...p.fields, [k]: v } }));
  const toggle = (subject: string, on: boolean) =>
    setInput((p) => ({ ...p, subjects: on ? [...p.subjects, subject] : p.subjects.filter((x) => x !== subject) }));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setTried(true);
    if (lacking.length === 0) onSubmit(input);
  };

  return (
    <form className={s.form} onSubmit={submit} noValidate>
      <div className={s.field}>
        <label htmlFor={id + "type"}>{t("knowledge.form.type")}</label>
        <select id={id + "type"} value={input.type} onChange={(e) => setInput((p) => withType(p, e.target.value as EntryType))}>
          {types.map((ty) => (
            <option key={ty} value={ty}>
              {t("knowledge.type." + ty)}
            </option>
          ))}
        </select>
        <p className={s.hint}>{t("knowledge.type_hint." + input.type)}</p>
      </div>
      <div className={s.field}>
        <label htmlFor={id + "title"}>{t("knowledge.form.title")}</label>
        <input id={id + "title"} type="text" maxLength={200} {...flag("title")} value={input.title} onChange={(e) => setInput((p) => ({ ...p, title: e.target.value }))} />
      </div>
      {fieldsOf[input.type].map((k) => (
        <div className={s.field} key={k}>
          <label htmlFor={id + k}>{t("knowledge.field." + k)}</label>
          {longFields.has(k) ? (
            <textarea id={id + k} maxLength={4000} {...flag(k)} value={input.fields[k] ?? ""} onChange={(e) => setField(k, e.target.value)} />
          ) : (
            <input
              id={id + k}
              type={k === "url" ? "url" : k === "until" ? "date" : "text"}
              maxLength={k === "url" ? 2000 : 4000}
              {...flag(k)}
              value={input.fields[k] ?? ""}
              onChange={(e) => setField(k, e.target.value)}
            />
          )}
        </div>
      ))}
      <fieldset className={s.subjects} {...flag("subjects")}>
        <legend className={s.legend}>{t("knowledge.form.subjects")}</legend>
        {all.map((subject) => (
          <label key={subject}>
            <input type="checkbox" checked={input.subjects.includes(subject)} onChange={(e) => toggle(subject, e.target.checked)} />
            {subject}
          </label>
        ))}
        <div className={s.addSubject}>
          <input
            type="text"
            aria-label={t("knowledge.form.other_subject")}
            placeholder={t("knowledge.form.other_subject")}
            value={extraSubject}
            onChange={(e) => setExtraSubject(e.target.value)}
          />
          <button
            type="button"
            className={s.secondary}
            disabled={!extraSubject.trim()}
            onClick={() => {
              const v = extraSubject.trim();
              if (v && !input.subjects.includes(v)) setInput((p) => ({ ...p, subjects: [...p.subjects, v] }));
              setExtraSubject("");
            }}
          >
            {t("knowledge.form.add_subject")}
          </button>
        </div>
        <p className={s.hint}>{t("knowledge.form.subjects_hint")}</p>
      </fieldset>
      <div className={s.field}>
        <label htmlFor={id + "body"}>{t("knowledge.form.body")}</label>
        <textarea id={id + "body"} maxLength={20000} value={input.body} onChange={(e) => setInput((p) => ({ ...p, body: e.target.value }))} />
      </div>
      {tried && lacking.length > 0 && (
        <p id={id + "missing"} className={s.error} role="alert">
          {t("knowledge.form.missing", { fields: lacking.map((k) => t(k === "title" ? "knowledge.form.title" : k === "subjects" ? "knowledge.form.subjects" : "knowledge.field." + k)).join(", ") })}
        </p>
      )}
      {error && (
        <p className={s.error} role="alert">
          {error}
        </p>
      )}
      <div className={s.buttons}>
        <button type="submit" className={s.primary} aria-busy={busy} disabled={busy}>
          {submitLabel}
        </button>
        {extra}
        {onCancel && (
          <button type="button" className={s.secondary} onClick={onCancel}>
            {t("common.cancel")}
          </button>
        )}
      </div>
    </form>
  );
}

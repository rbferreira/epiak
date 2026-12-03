// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { del, post, put } from "../api/client";
import { formatTime, useTimeZone } from "./Time";
import { body, formErrors, formFor, formTarget, formatValue, isMetric, MAX_NOTE, progress, what, type Condition, type Form, type Watch, type WatchView } from "./watchModel";
import s from "./WatchPanel.module.css";

// WatchPanel is spec 090's "watching the fix" on the incident page: the condition in words, how
// long it held, what the person did, and the form to watch another condition. It records; the
// incident closes by its own rule.
export function WatchPanel({ incident, view, canEdit }: { incident: number; view: WatchView; canEdit: boolean }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const qc = useQueryClient();
  const id = useId();
  const [form, setForm] = useState<Form | null>(null);
  const done = () => {
    setForm(null);
    void qc.invalidateQueries({ queryKey: ["incident", String(incident)] });
  };
  const start = useMutation({ mutationFn: (b: Record<string, unknown>) => put<Watch>(`/incidents/${incident}/watch`, b), onSuccess: done });
  const stop = useMutation({ mutationFn: () => del(`/incidents/${incident}/watch`), onSuccess: done });
  const accept = useMutation({ mutationFn: () => post<Watch>(`/incidents/${incident}/watch/accept`), onSuccess: done });
  const cur = view.current;
  if (!cur && view.targets.length === 0 && !view.proposal) return null;
  const watching = cur?.state === "watching";
  const target = formTarget(form, view.targets);
  const errors = form && target ? formErrors(form, target) : {};
  const failed = (start.error ?? stop.error ?? accept.error) as Error | null;
  const clock = (iso: string) => formatTime(iso, i18n.language, tz);
  const open = (c: Condition) => {
    start.reset();
    setForm(formFor(c, cur));
  };
  const first = view.targets.find((c) => c.target === cur?.target) ?? view.default ?? view.targets[0];

  return (
    <section className={s.panel} aria-labelledby={id + "-title"} data-state={cur?.state ?? "none"}>
      <div className={s.head}>
        <h2 id={id + "-title"}>{t("watch.title")}</h2>
        {canEdit && view.allowed && !target && first && (
          <div className={s.actions}>
            <button type="button" className={s.secondary} onClick={() => open(first)}>
              {watching ? t("watch.change") : t("watch.start")}
            </button>
            {watching && (
              <button type="button" className={s.secondary} onClick={() => stop.mutate()} aria-busy={stop.isPending} disabled={stop.isPending}>
                {t("watch.stop")}
              </button>
            )}
          </div>
        )}
      </div>
      <div className={s.main}>
        {cur && <Current w={cur} clock={clock} />}
        {!cur && view.default && <p className={s.muted}>{t("watch.can_watch", { what: conditionFor(t, view.default) })}</p>}
        {view.proposal && (
          <div className={s.proposal}>
            <p>{t("watch.proposal", { model: view.proposal.model ?? "", what: conditionFor(t, view.proposal) })}</p>
            {canEdit && view.allowed && (
              <button type="button" className={s.secondary} onClick={() => accept.mutate()} aria-busy={accept.isPending} disabled={accept.isPending}>
                {t("watch.accept")}
              </button>
            )}
          </div>
        )}
        {form && target && (
          <form
            className={s.form}
            aria-label={t("watch.start")}
            onSubmit={(ev) => {
              ev.preventDefault();
              if (Object.keys(errors).length === 0) start.mutate(body(form, target));
            }}
          >
            {view.targets.length > 1 && (
              <label className={s.field}>
                <span>{t("watch.form.target")}</span>
                <select value={form.target} onChange={(e) => setForm(formFor(view.targets.find((c) => c.target === e.target.value) ?? target, cur))}>
                  {view.targets.map((c) => (
                    <option key={c.target} value={c.target}>
                      {c.target_name}
                    </option>
                  ))}
                </select>
              </label>
            )}
            {isMetric(target) ? (
              <div className={s.row}>
                <label className={s.field}>
                  <span>{t(target.kind === "metric_above" ? "watch.form.value_above" : "watch.form.value_below")}</span>
                  <span className={s.with}>
                    <input inputMode="decimal" value={form.value} aria-invalid={!!errors.value} onChange={(e) => setForm({ ...form, value: e.target.value })} />
                    <span className={s.unit}>{formatValue(1, target.unit).replace(/^1\s?/, "")}</span>
                  </span>
                  {errors.value && <em className={s.error}>{t(errors.value)}</em>}
                </label>
                <label className={s.field}>
                  <span>{t("watch.form.minutes")}</span>
                  <input inputMode="numeric" value={form.minutes} aria-invalid={!!errors.minutes} onChange={(e) => setForm({ ...form, minutes: e.target.value })} />
                  {errors.minutes && <em className={s.error}>{t(errors.minutes)}</em>}
                </label>
              </div>
            ) : (
              <label className={s.field}>
                <span>{t("watch.form.times", { seconds: target.interval_s ?? 0 })}</span>
                <input inputMode="numeric" value={form.times} aria-invalid={!!errors.times} onChange={(e) => setForm({ ...form, times: e.target.value })} />
                {errors.times && <em className={s.error}>{t(errors.times)}</em>}
              </label>
            )}
            <label className={s.field}>
              <span>{t("watch.form.note")}</span>
              <textarea rows={2} maxLength={MAX_NOTE + 1} value={form.note} aria-invalid={!!errors.note} onChange={(e) => setForm({ ...form, note: e.target.value })} />
              <small className={s.muted}>{t("watch.form.note_hint")}</small>
              {errors.note && <em className={s.error}>{t(errors.note)}</em>}
            </label>
            <div className={s.actions}>
              <button type="submit" className={s.primary} aria-busy={start.isPending} disabled={start.isPending || Object.keys(errors).length > 0}>
                {t("watch.form.save")}
              </button>
              <button type="button" className={s.secondary} onClick={() => setForm(null)}>
                {t("common.cancel")}
              </button>
            </div>
          </form>
        )}
        {failed && (
          <p className={s.error} role="alert">
            {failed.message}
          </p>
        )}
        <p className={s.muted}>{t("watch.records")}</p>
      </div>
    </section>
  );
}

type T = (key: string, opts?: Record<string, unknown>) => string;

// conditionFor is a condition with its length: "disk on nas1 stays under 83% for 15 min".
function conditionFor(t: T, c: Condition): string {
  return isMetric(c) && c.minutes ? t("watch.for_minutes", { what: what(t, c), minutes: c.minutes }) : what(t, c);
}

function Current({ w, clock }: { w: Watch; clock: (iso: string) => string }) {
  const { t } = useTranslation();
  const p = progress(w);
  const by = w.source === "model" ? t("watch.source.model", { model: w.model ?? "", who: w.started_by ?? "" }) : w.source === "rule" ? t("watch.source.rule") : t("watch.source.person", { who: w.started_by ?? "" });
  if (w.state !== "watching") {
    const time = w.last_data_at ? clock(w.last_data_at) : "";
    const text =
      w.state === "held"
        ? t("watch.ended.held", { what: conditionFor(t, w) })
        : w.state !== "broken"
          ? t("watch.ended." + w.state)
          : !isMetric(w)
            ? t("watch.ended.broken_check", { name: w.measure || w.target_name, time })
            : w.event
              ? t("watch.ended.broken_event", { time })
              : t("watch.ended.broken_metric", { name: w.measure || w.target_name, value: formatValue(w.last_value, w.unit), time });
    return (
      <div className={s.current}>
        <p className={s.what} data-state={w.state}>
          {text}
        </p>
        {w.note && <p className={s.note}>{t("watch.note", { note: w.note })}</p>}
        <p className={s.muted}>{by}</p>
      </div>
    );
  }
  const label = p.unit === "min" ? t("watch.held_for", { done: p.done, of: p.of }) : t("watch.passes", { done: p.done, of: p.of });
  return (
    <div className={s.current}>
      <p className={s.what}>{isMetric(w) ? t("watch.watching_metric", { what: what(t, w), minutes: w.minutes ?? 0 }) : t("watch.watching_check", { what: what(t, w) })}</p>
      <p className={s.progress}>
        <span className={s.count}>{label}</span>
        <span className={s.meter} role="progressbar" aria-label={t("watch.title")} aria-valuemin={0} aria-valuemax={p.of} aria-valuenow={p.done} aria-valuetext={label}>
          <span style={{ width: `${p.of > 0 ? Math.round((p.done / p.of) * 100) : 0}%` }} />
        </span>
      </p>
      {!w.fresh && w.last_data_at && <p className={s.note}>{t("watch.stale", { time: clock(w.last_data_at) })}</p>}
      {w.fresh && p.done === 0 && <p className={s.muted}>{t("watch.waiting")}</p>}
      {w.note && <p className={s.note}>{t("watch.note", { note: w.note })}</p>}
      <p className={s.muted}>{by}</p>
    </div>
  );
}

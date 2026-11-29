// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import { ClockField, Select, Toggle } from "../../forms/fields";
import f from "../Form.module.css";
import s from "../../forms/Forms.module.css";
import q from "./QuietHours.module.css";
import { blankQuiet, normalizeClock, quietErrors, quietLines, quietSentence, toggleDay, type Quiet } from "./quietModel";
import { weekdayKeys } from "./routingModel";

type Props = {
  value: Quiet | null;
  onChange: (q: Quiet | null) => void;
  errors: Record<string, string | undefined>; // the server's, by field
  held?: number; // notices the channel holds now
};

// QuietHoursFields is a channel's quiet hours (spec 080): a daily window in 24-hour times, the days
// it starts on as one row of toggles, and the lowest severity that still goes through; beside them,
// as a result, the sentence that says what it will do.
export function QuietHoursFields({ value, onChange, errors, held = 0 }: Props) {
  const { t } = useTranslation();
  const local = value ? quietErrors(value) : {};
  const fromError = local.from ? t(local.from) : errors["quiet_hours.from"];
  const toError = local.to ? t(local.to) : errors["quiet_hours.to"];
  const set = (patch: Partial<Quiet>) => value && onChange({ ...value, ...patch });
  return (
    <section className={q.quiet} aria-labelledby="quiet-title">
      <span className={f.legend} id="quiet-title">
        {t("quiet.title")}
      </span>
      <div className={f.rows}>
        <Toggle label={t("quiet.enable")} hint={t("quiet.enable_hint")} checked={value !== null} onChange={(on) => onChange(on ? blankQuiet() : null)} />
      </div>
      {value && (
        <div className={q.body}>
          <div className={q.fields}>
            <div className={q.times}>
              <ClockField label={t("quiet.from")} normalize={normalizeClock} value={value.from} onChange={(v) => set({ from: v })} error={fromError} required />
              <ClockField label={t("quiet.to")} normalize={normalizeClock} value={value.to} onChange={(v) => set({ to: v })} error={toError} required />
            </div>
            <fieldset className={q.days}>
              <legend className={f.legend}>{t("quiet.days")}</legend>
              <p className={f.hint}>{t("quiet.days_hint")}</p>
              <div className={q.dayRow}>
                {weekdayKeys.map((key, day) => (
                  <label key={key} className={q.day}>
                    <input type="checkbox" checked={value.days.includes(day)} onChange={(e) => set({ days: toggleDay(value.days, day, e.target.checked) })} />
                    <span>{t("weekday." + key)}</span>
                  </label>
                ))}
              </div>
              {errors["quiet_hours.days"] && (
                <p className={s.fieldError} role="alert">
                  {errors["quiet_hours.days"]}
                </p>
              )}
            </fieldset>
            <Select
              label={t("quiet.always_from")}
              hint={t("quiet.always_from_hint")}
              value={value.always_from}
              onChange={(v) => set({ always_from: v })}
              error={errors["quiet_hours.always_from"]}
              options={quietLines.map((l) => ({ value: l, label: t("quiet.always_" + l) }))}
            />
          </div>
          {!fromError && !toError && (
            <div className={q.result} role="status" data-testid="quiet-preview-box">
              <strong>{t("quiet.result")}</strong>
              <p data-testid="quiet-preview">{quietSentence(value, t)}</p>
              {held > 0 && <p className={q.note}>{t("quiet.held_now", { count: held })}</p>}
            </div>
          )}
        </div>
      )}
    </section>
  );
}

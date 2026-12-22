// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { get, patch } from "../../api/client";
import { Mark } from "../../components/Mark";
import { SettingsFrame } from "../../components/SettingsFrame";
import { LoadFailed } from "../../components/LoadFailed";
import { severityTone } from "../../components/Status";
import { ChoiceRow } from "../../forms/ChoiceRow";
import { Conflict } from "../../forms/Conflict";
import { DurationField, NumberField, Select } from "../../forms/fields";
import { useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import f from "../Form.module.css";
import { unitText, useThresholdName, withUnit, type Threshold } from "../HostThresholds";
import { Rules } from "./Rules";
import { useDebounced } from "../../components/useDebounced";
import s from "./Thresholds.module.css";

interface Full extends Threshold {
  defaults: { value: number; for_s: number; severity: string };
}

// Backtest is the estimate of spec 053 for the values in the form, beside the real count.
interface Backtest {
  estimated_incidents: number;
  real_incidents: number;
  series_truncated: boolean;
}

type Draft = Omit<Pick<Full, "value" | "for_s" | "severity" | "enabled" | "version">, "value"> & { value: number | null }; // null while the field is empty
const toDraft = (t: Full): Draft => ({ value: t.value, for_s: t.for_s, severity: t.severity, enabled: t.enabled, version: t.version });

// Thresholds is where the packages' thresholds are changed for every host at once (spec 006
// story 2, AS3): value, how long, severity, on or off, or back to what the package ships. A host's
// own values are on its page.
export default function Thresholds() {
  const { t } = useTranslation();
  const list = useQuery({ queryKey: ["thresholds"], queryFn: () => get<Full[]>("/thresholds") });
  const packages = [...new Set((list.data ?? []).map((x) => x.package))].sort();
  return (
    <SettingsFrame area="thresholds" wide>
      <LoadFailed query={list} />
      <div className={f.sections}>
        {packages.map((p) => (
          <section key={p} className={f.section} aria-labelledby={"pkg-" + p}>
            <div className={f.about}>
              <h2 id={"pkg-" + p}>{t("package." + p, { defaultValue: p.charAt(0).toUpperCase() + p.slice(1) })}</h2>
            </div>
            <ul className={s.list}>
              {(list.data ?? [])
                .filter((x) => x.package === p)
                .map((x) => (
                  <ThresholdRow key={x.id + ":" + x.version} threshold={x} />
                ))}
            </ul>
          </section>
        ))}
        <Rules />
      </div>
    </SettingsFrame>
  );
}

// Unsaved holds a navigation away while its form has edits; it is mounted only while a row's form is
// open, so a closed row never takes part in blocking.
function Unsaved({ dirty }: { dirty: boolean }) {
  return useUnsaved(dirty);
}

function ThresholdRow({ threshold: th }: { threshold: Full }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const name = useThresholdName();
  const [open, setOpen] = useState(false);
  const form = useForm(toDraft(th), async () => toDraft(await get<Full>(`/thresholds/${th.id}`)), t("common.network_error"));
  const d = form.draft;
  // The estimate follows the values once they stop changing for 300 ms, and only while the form is open.
  const value = useDebounced(d.value, 300);
  const forS = useDebounced(d.for_s, 300);
  const estimate = useQuery({
    queryKey: ["thresholds", th.id, "backtest", value, forS],
    queryFn: () => get<Backtest>(`/thresholds/${th.id}/backtest?${new URLSearchParams({ value: String(value), for_s: String(forS) })}`),
    enabled: open && Number.isFinite(value) && Number.isInteger(forS) && forS >= 0,
    retry: false,
  });
  const changed = th.value !== th.defaults.value || th.for_s !== th.defaults.for_s || th.severity !== th.defaults.severity;
  const send = async (body: Record<string, unknown>) =>
    form.submit(async (draft) => {
      const out = await patch<Full>(`/thresholds/${th.id}`, body, { ifMatch: draft.version });
      await qc.invalidateQueries({ queryKey: ["thresholds"] });
      return toDraft(out);
    });
  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    if (await send({ value: d.value, for_s: d.for_s, severity: d.severity, enabled: d.enabled })) setOpen(false);
  };
  const discard = () => {
    form.revert();
    setOpen(false);
  };
  return (
    <li>
      <span className={s.title}>
        <strong className={s.name}>{name(th)}</strong>
        {changed && <span className={s.changed}>{t("thresholds.changed")}</span>}
      </span>
      <span className={s.limit}>{th.enabled ? withUnit(`${th.op} ${th.value}`, th.unit) : t("thresholds.off")}</span>
      <span className={s.severity}>
        <Mark
          tone={severityTone(th.severity)}
          dot
          upper={th.severity === "critical" || th.severity === "high"}
          data-severity={th.severity}
        >
          {t("severity." + th.severity)}
        </Mark>
      </span>
      <span className={s.action}>
        {!open && (
          <button type="button" className={f.secondary} onClick={() => setOpen(true)}>
            {t("hostthresholds.change")}
          </button>
        )}
      </span>
      {open && (
        <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={name(th)}>
          <NumberField
            label={t("thresholds.value")}
            hint={t("hostthresholds.package_value", { value: th.defaults.value, unit: unitText(th.unit) })}
            unit={unitText(th.unit)}
            value={d.value}
            onChange={(v) => form.set("value", v)}
            error={form.errors.value ?? (d.value === null ? t("form.required") : undefined)}
          />
          <DurationField label={t("thresholds.for")} hint={t("thresholds.for_hint")} value={d.for_s} onChange={(v) => form.set("for_s", v)} error={form.errors.for_s} />
          <Select
            label={t("checkform.severity")}
            value={d.severity}
            onChange={(v) => form.set("severity", v)}
            error={form.errors.severity}
            options={["critical", "high", "medium", "info"].map((sv) => ({ value: sv, label: t("severity." + sv) }))}
          />
          <ChoiceRow label={t("thresholds.enabled")} hint={t("thresholds.enabled_hint")} checked={d.enabled} onChange={(v) => form.set("enabled", v)} />
          <p className={f.hint} aria-live="polite">
            {estimate.isError && t("thresholds.backtest.error")}
            {!estimate.isError && !estimate.data && t("thresholds.backtest.loading")}
            {estimate.data && (
              <>
                {t("thresholds.backtest.estimate", { estimated: estimate.data.estimated_incidents, real: estimate.data.real_incidents })}{" "}
                {t("thresholds.backtest.note")}
                {estimate.data.series_truncated && <> {t("thresholds.backtest.truncated")}</>}
              </>
            )}
          </p>
          {form.formError && (
            <p className={f.error} role="alert">
              {form.formError}
            </p>
          )}
          {form.conflict && (
            <Conflict
              mine={d}
              theirs={form.conflict}
              label={(k) => t(({ value: "thresholds.value", for_s: "thresholds.for", severity: "checkform.severity", enabled: "thresholds.enabled" } as Record<string, string>)[k] ?? "thresholds.value")}
              onReload={form.takeTheirs}
              onOverwrite={form.keepMine}
            />
          )}
          <div className={f.buttons}>
            <button className={f.primary} aria-busy={form.saving} disabled={form.saving || !form.dirty || d.value === null}>
              {t("form.save")}
            </button>
            <button type="button" className={f.secondary} onClick={discard}>
              {t("form.discard")}
            </button>
            {changed && (
              <button type="button" className={f.secondary} onClick={() => void send({ restore_default: true }).then((ok) => ok && setOpen(false))}>
                {t("thresholds.restore")}
              </button>
            )}
          </div>
          <Unsaved dirty={form.dirty} />
        </form>
      )}
    </li>
  );
}

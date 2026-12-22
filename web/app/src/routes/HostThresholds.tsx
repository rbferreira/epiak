// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { del, get, put } from "../api/client";
import { ChoiceRow } from "../forms/ChoiceRow";
import { Conflict } from "../forms/Conflict";
import { NumberField } from "../forms/fields";
import { useForm } from "../forms/useForm";
import f from "./Form.module.css";
import s from "./Host.module.css";

export interface Threshold {
  id: number;
  package: string;
  name: string;
  op: string;
  unit: string;
  value: number;
  for_s: number;
  severity: string;
  enabled: boolean;
  version: number;
}

interface Override {
  threshold_id: number;
  own: boolean;
  value: number;
  for_s: number;
  enabled: boolean;
  version: number;
}

// thresholdName is a threshold's name in the reader's language; one the catalogs do not know (a
// threshold of a package added later) shows as written.
export function useThresholdName() {
  const { t } = useTranslation();
  return (th: Pick<Threshold, "package" | "name">) => t(`threshold.name.${th.package}_${th.name}`, { defaultValue: th.name });
}

// unitText writes a unit the way a value reads: "%" for percent, nothing for a count.
export function unitText(unit: string): string {
  return unit === "percent" ? "%" : unit;
}

// withUnit writes a value with its unit: "> 90%", "> 48 h", "> 0".
export function withUnit(v: string, unit: string): string {
  const u = unitText(unit);
  return u === "%" ? v + u : u ? `${v} ${u}` : v;
}

// HostThresholds lists the thresholds of the host's package with the value this host uses, and
// lets an administrator give the host its own value or go back to the package's (spec 005 FR-005,
// spec 006 story 1).
export function HostThresholds({ host, pkg, admin }: { host: string; pkg: string; admin: boolean }) {
  const { t } = useTranslation();
  const name = useThresholdName();
  const enc = encodeURIComponent(host);
  const all = useQuery({ queryKey: ["thresholds"], queryFn: () => get<Threshold[]>("/thresholds") });
  const mine = (all.data ?? []).filter((th) => th.package === pkg);
  const overrides = useQueries({
    queries: mine.map((th) => ({ queryKey: ["host", host, "threshold", th.id], queryFn: () => get<Override>(`/thresholds/${th.id}/hosts/${enc}`) })),
  });
  const [editing, setEditing] = useState<number | null>(null);
  if (mine.length === 0) return null;
  return (
    <section aria-labelledby="thresholds" className={s.section}>
      <h2 id="thresholds" className={s.heading}>
        {t("hostthresholds.title")}
      </h2>
      <p className={s.muted}>{t("hostthresholds.explain")}</p>
      <ul className={s.list}>
        {mine.map((th, i) => {
          const ov = overrides[i];
          const o = ov?.data;
          return (
            <li key={th.id}>
              <strong>{name(th)}</strong>
              {o ? (
                <>
                  <span className={s.mono}>{o.enabled ? withUnit(`${th.op} ${o.value}`, th.unit) : t("hostthresholds.off")}</span>
                  <span className={s.muted}>{o.own ? t("hostthresholds.own") : t("hostthresholds.package")}</span>
                </>
              ) : ov?.isError ? (
                // The package's value is not shown in its place: it would be a guess, labelled as fact.
                <span className={s.error} role="alert">
                  {t("common.load_failed")}
                </span>
              ) : (
                <span className={s.muted} role="status">
                  {t("common.loading")}
                </span>
              )}
              {admin && o && editing !== th.id && (
                <button type="button" className={f.secondary} onClick={() => setEditing(th.id)}>
                  {t("hostthresholds.change")}
                </button>
              )}
              {admin && o && editing === th.id && <OverrideForm host={host} threshold={th} current={o} onDone={() => setEditing(null)} />}
            </li>
          );
        })}
      </ul>
    </section>
  );
}

interface OverrideDraft {
  value: number | null;
  enabled: boolean;
  version: number;
}

const toOverrideDraft = (o: Override): OverrideDraft => ({
  value: o.value,
  enabled: o.enabled,
  version: o.own ? o.version : 0,
});

function OverrideForm({ host, threshold, current, onDone }: { host: string; threshold: Threshold; current: Override; onDone: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const path = `/thresholds/${threshold.id}/hosts/${encodeURIComponent(host)}`;
  const [own, setOwn] = useState(current.own);
  const reload = async () => {
    const fresh = await get<Override>(path);
    setOwn(fresh.own);
    return toOverrideDraft(fresh);
  };
  const form = useForm(toOverrideDraft(current), reload, t("common.network_error"));
  const d = form.draft;
  const done = async () => {
    await qc.invalidateQueries({ queryKey: ["host", host, "threshold", threshold.id] });
    onDone();
  };
  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const ok = await form.submit(async (draft) => {
      const out = await put<Override>(path, { value: draft.value, enabled: draft.enabled }, { ifMatch: draft.version });
      return out && typeof out.version === "number" ? toOverrideDraft(out) : draft;
    });
    if (ok) await done();
  };
  const backToPackage = async () => {
    const ok = await form.submit(async (draft) => {
      await del(path, { ifMatch: draft.version });
      return draft;
    });
    if (ok) await done();
  };
  const formError = form.formError ?? form.errors.enabled ?? null;
  return (
    <form className={f.form} onSubmit={save}>
      {form.conflict && (
        <Conflict
          mine={d}
          theirs={form.conflict}
          label={(k) => t("hostthresholds." + k)}
          onReload={form.takeTheirs}
          onOverwrite={form.keepMine}
        />
      )}
      <NumberField
        label={t("hostthresholds.value")}
        hint={t("hostthresholds.package_value", { value: threshold.value, unit: unitText(threshold.unit) })}
        unit={unitText(threshold.unit)}
        value={d.value}
        onChange={(v) => form.set("value", v)}
        error={form.errors.value}
      />
      <ChoiceRow label={t("hostthresholds.enabled")} hint={t("hostthresholds.enabled_hint")} checked={d.enabled} onChange={(v) => form.set("enabled", v)} />
      {formError && (
        <p className={f.error} role="alert">
          {formError}
        </p>
      )}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={form.saving} disabled={form.saving}>
          {t("form.save")}
        </button>
        <button type="button" className={f.secondary} onClick={onDone}>
          {t("form.discard")}
        </button>
        {own && (
          <button type="button" className={f.secondary} aria-busy={form.saving} disabled={form.saving} onClick={() => void backToPackage()}>
            {t("hostthresholds.back_to_package")}
          </button>
        )}
      </div>
    </form>
  );
}

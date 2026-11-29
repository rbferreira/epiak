// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { del, get, put } from "../api/client";
import { NumberField, Toggle } from "../forms/fields";
import { placeError } from "../forms/useForm";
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
          const o = overrides[i]?.data;
          const used = o ?? { value: th.value, for_s: th.for_s, enabled: th.enabled, own: false };
          return (
            <li key={th.id}>
              <strong>{name(th)}</strong>
              <span className={s.mono}>
                {used.enabled ? withUnit(`${th.op} ${used.value}`, th.unit) : t("hostthresholds.off")}
              </span>
              <span className={s.muted}>{used.own ? t("hostthresholds.own") : t("hostthresholds.package")}</span>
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

function OverrideForm({ host, threshold, current, onDone }: { host: string; threshold: Threshold; current: Override; onDone: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [value, setValue] = useState<number | null>(current.value);
  const [enabled, setEnabled] = useState(current.enabled);
  const [error, setError] = useState<string | null>(null);
  const path = `/thresholds/${threshold.id}/hosts/${encodeURIComponent(host)}`;
  const done = async () => {
    await qc.invalidateQueries({ queryKey: ["host", host, "threshold", threshold.id] });
    onDone();
  };
  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    try {
      await put(path, { value, enabled }, { ifMatch: current.own ? current.version : 0 });
      await done();
    } catch (err) {
      const p = placeError(err, t("common.network_error"));
      setError(Object.values(p.fields)[0] ?? p.form ?? t("form.conflict_title"));
    }
  };
  const backToPackage = async () => {
    try {
      await del(path, { ifMatch: current.version });
      await done();
    } catch (err) {
      setError(placeError(err, t("common.network_error")).form);
    }
  };
  return (
    <form className={f.form} onSubmit={save}>
      <NumberField
        label={t("hostthresholds.value")}
        hint={t("hostthresholds.package_value", { value: threshold.value, unit: unitText(threshold.unit) })}
        unit={unitText(threshold.unit)}
        value={value}
        onChange={setValue}
      />
      <div className={f.rows}>
        <Toggle label={t("hostthresholds.enabled")} hint={t("hostthresholds.enabled_hint")} checked={enabled} onChange={setEnabled} />
      </div>
      {error && (
        <p className={f.error} role="alert">
          {error}
        </p>
      )}
      <div className={f.buttons}>
        <button className={f.primary}>{t("form.save")}</button>
        {current.own && (
          <button type="button" className={f.secondary} onClick={backToPackage}>
            {t("hostthresholds.back_to_package")}
          </button>
        )}
        <button type="button" className={f.secondary} onClick={onDone}>
          {t("common.cancel")}
        </button>
      </div>
    </form>
  );
}

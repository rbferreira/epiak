// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, del, get, patch, post } from "../../api/client";
import { ChoiceRow } from "../../forms/ChoiceRow";
import { Conflict } from "../../forms/Conflict";
import { Confirm } from "../../forms/Confirm";
import { DurationField, LabelsField, Select, TextField, formatDuration } from "../../forms/fields";
import { useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import f from "../Form.module.css";
import h from "../Host.module.css";

// An alert rule written in PromQL (spec 062): an expression that returns the series in breach.
interface Rule {
  id: number;
  name: string;
  expr: string;
  for_s: number;
  severity: string;
  labels: Record<string, string>;
  enabled: boolean;
  version: number;
}

interface Check {
  series: number;
  sample: Record<string, string>[];
}

type Draft = Pick<Rule, "name" | "expr" | "for_s" | "severity" | "labels" | "enabled" | "version">;

const blank: Draft = { name: "", expr: "", for_s: 0, severity: "medium", labels: {}, enabled: true, version: 0 };
const toDraft = (r: Rule): Draft => ({ name: r.name, expr: r.expr, for_s: r.for_s, severity: r.severity, labels: r.labels ?? {}, enabled: r.enabled, version: r.version });

// Rules is the Advanced section of the Thresholds screen, below the packages' thresholds and
// closed until it is wanted (Principle V): a person who never writes a rule never sees a form.
export function Rules() {
  const { t } = useTranslation();
  const list = useQuery({ queryKey: ["alert-rules"], queryFn: () => get<Rule[]>("/alert-rules") });
  const [adding, setAdding] = useState(false);
  const rules = list.data ?? [];
  return (
    <section className={f.section} aria-labelledby="rules-title">
      <details open={rules.length > 0 || undefined}>
        <summary id="rules-title">{t("rules.title")}</summary>
        <p className={h.muted}>{t("rules.explain")}</p>
        <ul className={h.list}>
          {rules.map((r) => (
            <RuleRow key={r.id + ":" + r.version} rule={r} />
          ))}
        </ul>
        {rules.length === 0 && !adding && <p className={h.muted}>{t("rules.empty")}</p>}
        {adding ? (
          <RuleForm initial={blank} onDone={() => setAdding(false)} />
        ) : (
          <p>
            <button type="button" className={f.secondary} onClick={() => setAdding(true)}>
              {t("rules.add")}
            </button>
          </p>
        )}
      </details>
    </section>
  );
}

function RuleRow({ rule }: { rule: Rule }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const run = async (action: () => Promise<unknown>) => {
    setError(null);
    try {
      await action();
      await qc.invalidateQueries({ queryKey: ["alert-rules"] });
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  const labels = Object.entries(rule.labels ?? {})
    .map(([k, v]) => `${k}=${v}`)
    .join(" ");
  return (
    <li>
      <strong>{rule.name}</strong>
      <span className={h.mono}>{rule.expr}</span>
      <span className={h.muted}>
        {rule.enabled ? t("severity." + rule.severity) : t("thresholds.off")}
        {rule.for_s > 0 && ` · ${t("rules.for_short", { duration: formatDuration(rule.for_s) })}`}
        {labels && ` · ${labels}`}
      </span>
      {!editing && !removing && (
        <span className={f.buttons}>
          <button type="button" className={f.secondary} onClick={() => void run(() => patch(`/alert-rules/${rule.id}`, { enabled: !rule.enabled }, { ifMatch: rule.version }))}>
            {rule.enabled ? t("rules.turn_off") : t("rules.turn_on")}
          </button>
          <button type="button" className={f.secondary} onClick={() => setEditing(true)}>
            {t("hostthresholds.change")}
          </button>
          <button type="button" className={f.secondary} onClick={() => setRemoving(true)}>
            {t("rules.delete")}
          </button>
        </span>
      )}
      <Confirm
        open={removing}
        title={t("rules.delete_title", { name: rule.name })}
        consequences={[t("rules.delete_incidents")]}
        action={t("rules.delete")}
        danger
        onConfirm={() => {
          setRemoving(false);
          void run(() => del(`/alert-rules/${rule.id}`, { ifMatch: rule.version }));
        }}
        onCancel={() => setRemoving(false)}
      />
      {editing && <RuleForm initial={toDraft(rule)} id={rule.id} onDone={() => setEditing(false)} />}
      {error && (
        <p className={f.error} role="alert">
          {error}
        </p>
      )}
    </li>
  );
}

function RuleForm({ initial, id, onDone }: { initial: Draft; id?: number; onDone: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const exprId = useId();
  const form = useForm(initial, async () => toDraft(await get<Rule>(`/alert-rules/${id}`)), t("common.network_error"));
  const d = form.draft;
  const leave = useUnsaved(form.dirty);
  const [check, setCheck] = useState<Check | null>(null);
  const [checkError, setCheckError] = useState<string | null>(null);
  const runCheck = async () => {
    setCheck(null);
    setCheckError(null);
    try {
      setCheck(await post<Check>("/alert-rules/check", { expr: d.expr }));
    } catch (e) {
      setCheckError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const body = { name: d.name, expr: d.expr, for_s: d.for_s, severity: d.severity, labels: Object.fromEntries(Object.entries(d.labels).filter(([k]) => k.trim() !== "")), enabled: d.enabled };
    const ok = await form.submit(async (draft) => {
      const out = id === undefined ? await post<Rule>("/alert-rules", body) : await patch<Rule>(`/alert-rules/${id}`, body, { ifMatch: draft.version });
      await qc.invalidateQueries({ queryKey: ["alert-rules"] });
      return toDraft(out);
    });
    if (ok) onDone();
  };
  return (
    <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={id === undefined ? t("rules.add") : d.name}>
      <TextField label={t("rules.name")} value={d.name} onChange={(v) => form.set("name", v)} error={form.errors.name} maxLength={100} />
      <div className={f.field}>
        <label htmlFor={exprId}>{t("rules.expr")}</label>
        <textarea id={exprId} rows={3} spellCheck={false} value={d.expr} onChange={(e) => form.set("expr", e.target.value)} aria-invalid={form.errors.expr ? true : undefined} />
        <p className={f.hint}>
          {t("rules.expr_hint")} <span className={h.mono}>{t("rules.expr_example")}</span>
        </p>
        {form.errors.expr && <p role="alert">{form.errors.expr}</p>}
      </div>
      <div className={f.buttons}>
        <button type="button" className={f.secondary} disabled={d.expr.trim() === ""} onClick={() => void runCheck()}>
          {t("rules.check")}
        </button>
      </div>
      {check && (
        <div role="status">
          <p>{t("rules.series", { count: check.series })}</p>
          <ul className={h.list}>
            {check.sample.map((s, i) => (
              <li key={i}>
                <span className={h.mono}>
                  {Object.entries(s)
                    .map(([k, v]) => `${k}="${v}"`)
                    .join(", ") || t("rules.no_labels")}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
      {checkError && <p role="alert">{checkError}</p>}
      <DurationField label={t("rules.for")} hint={t("rules.for_hint")} value={d.for_s} onChange={(v) => form.set("for_s", v)} error={form.errors.for_s} />
      <Select
        label={t("checkform.severity")}
        value={d.severity}
        onChange={(v) => form.set("severity", v)}
        error={form.errors.severity}
        options={["critical", "high", "medium", "info"].map((s) => ({ value: s, label: t("severity." + s) }))}
      />
      <LabelsField label={t("rules.labels")} hint={t("rules.labels_hint")} value={d.labels} onChange={(v) => form.set("labels", v)} error={form.errors.labels} />
      <ChoiceRow label={t("thresholds.enabled")} hint={t("rules.enabled_hint")} checked={d.enabled} onChange={(v) => form.set("enabled", v)} />
      {form.formError && (
        <p className={f.error} role="alert">
          {form.formError}
        </p>
      )}
      {form.conflict && (
        <Conflict
          mine={d}
          theirs={form.conflict}
          label={(k) => t(({ name: "rules.name", expr: "rules.expr", for_s: "rules.for", severity: "checkform.severity", labels: "rules.labels", enabled: "thresholds.enabled" } as Record<string, string>)[k] ?? "rules.name")}
          onReload={form.takeTheirs}
          onOverwrite={form.keepMine}
        />
      )}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={form.saving} disabled={form.saving || (!form.dirty && id !== undefined)}>
          {id === undefined ? t("rules.create") : t("form.save")}
        </button>
        <button type="button" className={f.secondary} onClick={onDone}>
          {id === undefined ? t("common.cancel") : t("form.discard")}
        </button>
      </div>
      {leave}
    </form>
  );
}

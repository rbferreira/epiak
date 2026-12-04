// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import { get, post, put } from "../../api/client";
import { SettingsFrame } from "../../components/SettingsFrame";
import { ChoiceRow } from "../../forms/ChoiceRow";
import { Conflict } from "../../forms/Conflict";
import { NumberField, Select, TextField } from "../../forms/fields";
import { SaveBar } from "../../forms/SaveBar";
import { changedLabels, placeError } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import f from "../Form.module.css";
import type { Channel } from "./Channels";
import { linesToList, listToLines, problem, same, weekdays, type HealthReportSettings, type Page, type Period } from "./healthreportModel";

// HealthReportSettings is Settings › Health report (spec 044): the report of a period on a schedule
// and the Monday check-up, each off until switched on, each to a channel or kept as a page only.
export default function HealthReport() {
  const { t } = useTranslation();
  const q = useQuery({ queryKey: ["health-report-settings"], queryFn: () => get<HealthReportSettings>("/settings/health-report") });
  const channels = useQuery({ queryKey: ["channels"], queryFn: () => get<Channel[]>("/channels") });
  return (
    <SettingsFrame
      area="health_report"
      actions={
        <Link to="/reports" className={f.secondary}>
          {t("health.open_pages")}
        </Link>
      }
    >
      {q.isPending ? (
        <p role="status" data-motion="wait">{t("common.loading")}</p>
      ) : q.isError || !q.data ? (
        <p className={f.error} role="alert">
          {t("common.network_error")}
        </p>
      ) : (
        <Form saved={q.data} channels={channels.data ?? []} />
      )}
    </SettingsFrame>
  );
}

function Form({ saved, channels }: { saved: HealthReportSettings; channels: Channel[] }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [base, setBase] = useState<HealthReportSettings>(saved);
  const [d, setD] = useState<HealthReportSettings>(saved);
  const [hosts, setHosts] = useState(listToLines(saved.report.exclude_hosts));
  const [labels, setLabels] = useState(listToLines(saved.report.exclude_labels));
  const [saving, setSaving] = useState(false);
  const [done, setDone] = useState(false);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState<string | null>(null);
  const [conflict, setConflict] = useState<HealthReportSettings | null>(null);
  const draft: HealthReportSettings = { ...d, report: { ...d.report, exclude_hosts: linesToList(hosts), exclude_labels: linesToList(labels) } };
  const dirty = !same(draft, base);
  const bad = problem(draft);
  const leave = useUnsaved(dirty);

  useEffect(() => {
    if (!dirty && !conflict) {
      setBase(saved);
      setD(saved);
      setHosts(listToLines(saved.report.exclude_hosts));
      setLabels(listToLines(saved.report.exclude_labels));
    }
  }, [saved, dirty, conflict]);

  const changes = dirty
    ? [
        ...new Set([
          ...changedLabels(base.report, draft.report, {
            enabled: t("health.report_on"),
            period: t("health.period"),
            weekday: t("health.weekday"),
            month_day: t("health.month_day"),
            time: t("health.time"),
            channel: t("health.channel"),
            include_checkup: t("health.include_checkup"),
            exclude_hosts: t("health.exclude_hosts"),
            exclude_labels: t("health.exclude_labels"),
          }),
          ...changedLabels(base.checkup, draft.checkup, {
            enabled: t("health.checkup_on"),
            time: t("health.checkup_time"),
            channel: t("health.channel"),
          }),
        ]),
      ]
    : [];
  const report = (next: Partial<HealthReportSettings["report"]>) => {
    setD({ ...d, report: { ...d.report, ...next } });
    setDone(false);
  };
  const checkup = (next: Partial<HealthReportSettings["checkup"]>) => {
    setD({ ...d, checkup: { ...d.checkup, ...next } });
    setDone(false);
  };
  const cancel = () => {
    setD(base);
    setHosts(listToLines(base.report.exclude_hosts));
    setLabels(listToLines(base.report.exclude_labels));
    setErrors({});
    setFormError(null);
    setConflict(null);
  };
  const takeTheirs = () => {
    if (!conflict) return;
    setBase(conflict);
    setD(conflict);
    setHosts(listToLines(conflict.report.exclude_hosts));
    setLabels(listToLines(conflict.report.exclude_labels));
    setErrors({});
    setFormError(null);
    setConflict(null);
    qc.setQueryData<HealthReportSettings>(["health-report-settings"], conflict);
  };
  const keepMine = () => {
    if (!conflict) return;
    setBase(conflict);
    setD((prev) => ({ ...prev, version: conflict.version }));
    setConflict(null);
    qc.setQueryData<HealthReportSettings>(["health-report-settings"], conflict);
  };
  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    if (bad || saving) return;
    setSaving(true);
    setErrors({});
    setFormError(null);
    try {
      const out = await put<HealthReportSettings>("/settings/health-report", draft, { ifMatch: draft.version });
      const next = out && typeof out.version === "number" ? out : { ...draft, version: draft.version + 1 };
      setBase(next);
      setD(next);
      setHosts(listToLines(next.report.exclude_hosts));
      setLabels(listToLines(next.report.exclude_labels));
      setConflict(null);
      qc.setQueryData<HealthReportSettings>(["health-report-settings"], next);
      await qc.invalidateQueries({ queryKey: ["health-report-settings"] });
      setDone(true);
    } catch (e) {
      const p = placeError(e, t("common.network_error"));
      setErrors(p.fields);
      setFormError(p.form ?? null);
      if (p.conflict) {
        try {
          setConflict(await get<HealthReportSettings>("/settings/health-report"));
        } catch (again) {
          setFormError(placeError(again, t("common.network_error")).form);
        }
      }
    } finally {
      setSaving(false);
    }
  };
  const channelOptions = [{ value: "", label: t("health.no_channel") }, ...channels.map((c) => ({ value: c.name, label: c.name }))];
  const err = (field: string) => errors[field] ?? (bad === field ? t("health.invalid_" + field.replace(".", "_")) : undefined);
  const id = useId();

  return (
    <form onSubmit={save} aria-label={t("settings.area.health_report.title")}>
      {conflict && (
        <Conflict
          mine={draft}
          theirs={conflict}
          label={(k) => {
            const labels: Record<string, string> = { report: t("health.report"), checkup: t("health.checkup") };
            return labels[k] ?? k;
          }}
          onReload={takeTheirs}
          onOverwrite={keepMine}
        />
      )}
      <div className={f.sections}>
        <section className={f.section} aria-labelledby={id + "-report"}>
          <div className={f.about}>
            <h2 id={id + "-report"}>{t("health.report")}</h2>
            <p>{t("health.report_explain")}</p>
          </div>
          <div className={`${f.form} ${f.box}`}>
            <ChoiceRow label={t("health.report_on")} hint={t("health.report_on_hint")} checked={d.report.enabled} onChange={(v) => report({ enabled: v })} />
            <Select
              label={t("health.period")}
              value={d.report.period}
              onChange={(v) => report({ period: v as Period })}
              options={(["daily", "weekly", "monthly"] as const).map((p) => ({ value: p, label: t("health.period_" + p) }))}
            />
            {d.report.period === "weekly" && (
              <Select label={t("health.weekday")} value={String(d.report.weekday)} onChange={(v) => report({ weekday: Number(v) })} options={weekdays.map((n) => ({ value: String(n), label: t("health.weekday_" + n) }))} />
            )}
            {d.report.period === "monthly" && (
              <NumberField label={t("health.month_day")} hint={t("health.month_day_hint")} min={1} max={28} step={1} value={d.report.month_day} onChange={(v) => report({ month_day: v ?? 1 })} error={err("report.month_day")} />
            )}
            <TextField label={t("health.time")} hint={t("health.time_hint")} example="08:00" value={d.report.time} onChange={(v) => report({ time: v })} error={err("report.time")} spellCheck={false} />
            <Select label={t("health.channel")} hint={t("health.channel_hint")} value={d.report.channel} onChange={(v) => report({ channel: v })} options={channelOptions} />
            <ChoiceRow label={t("health.include_checkup")} hint={t("health.include_checkup_hint")} checked={d.report.include_checkup} onChange={(v) => report({ include_checkup: v })} />
            <div className={f.field}>
              <label htmlFor={id + "-hosts"}>{t("health.exclude_hosts")}</label>
              <textarea id={id + "-hosts"} rows={3} value={hosts} onChange={(e) => { setHosts(e.target.value); setDone(false); }} spellCheck={false} />
              <p className={f.hint}>{t("health.exclude_hosts_hint")}</p>
            </div>
            <div className={f.field}>
              <label htmlFor={id + "-labels"}>{t("health.exclude_labels")}</label>
              <textarea id={id + "-labels"} rows={3} value={labels} onChange={(e) => { setLabels(e.target.value); setDone(false); }} spellCheck={false} />
              <p className={errors["report.exclude_labels"] || bad === "report.exclude_labels" ? f.error : f.hint}>{err("report.exclude_labels") ?? t("health.exclude_labels_hint")}</p>
            </div>
          </div>
        </section>
        <section className={f.section} aria-labelledby={id + "-checkup"}>
          <div className={f.about}>
            <h2 id={id + "-checkup"}>{t("health.checkup")}</h2>
            <p>{t("health.checkup_explain")}</p>
          </div>
          <div className={`${f.form} ${f.box}`}>
            <ChoiceRow label={t("health.checkup_on")} hint={t("health.checkup_on_hint")} checked={d.checkup.enabled} onChange={(v) => checkup({ enabled: v })} />
            <TextField label={t("health.checkup_time")} hint={t("health.checkup_time_hint")} example="08:00" value={d.checkup.time} onChange={(v) => checkup({ time: v })} error={err("checkup.time")} spellCheck={false} />
            <Select label={t("health.channel")} value={d.checkup.channel} onChange={(v) => checkup({ channel: v })} options={channelOptions} />
          </div>
        </section>
      </div>
      {!dirty && <BuildNow />}
      {formError && (
        <p className={f.error} role="alert">
          {formError}
        </p>
      )}
      <SaveBar dirty={dirty} canSave={!bad} saving={saving} saved={done} changes={changes} onDiscard={cancel} />
      {leave}
    </form>
  );
}

// BuildNow makes one report or check-up now, for the last full period, to see what it looks like.
// It is kept with the others and goes to its channel only when asked.
function BuildNow() {
  const { t } = useTranslation();
  const go = useNavigate();
  const id = useId();
  const [busy, setBusy] = useState(false);
  const [send, setSend] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const build = async (kind: "report" | "checkup") => {
    setBusy(true);
    setError(null);
    try {
      const p = await post<Page>("/health-reports", { kind, send });
      go(`/reports/${p.id}`);
    } catch (e) {
      setError(placeError(e, t("common.network_error")).form ?? t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };
  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("health.build_now")}</h2>
        <p>{t("health.build_now_explain")}</p>
      </div>
      <div className={`${f.form} ${f.box}`}>
        <ChoiceRow label={t("health.build_send")} hint={t("health.build_send_hint")} checked={send} onChange={setSend} />
        {error && (
          <p className={f.error} role="alert">
            {error}
          </p>
        )}
        <div className={f.buttons}>
          <button type="button" className={f.secondary} aria-busy={busy} disabled={busy} onClick={() => build("report")}>
            {t("health.build_report")}
          </button>
          <button type="button" className={f.secondary} aria-busy={busy} disabled={busy} onClick={() => build("checkup")}>
            {t("health.build_checkup")}
          </button>
        </div>
      </div>
    </section>
  );
}

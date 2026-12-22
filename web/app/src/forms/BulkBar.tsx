// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, get, patch, post } from "../api/client";
import { useLabels } from "../api/labels";
import { can, useMe } from "../api/session";
import f from "../routes/Form.module.css";
import { standing, type MaintWindow } from "../routes/maintenance-data";
import { maintenanceBody, runBulk, type Outcome } from "./bulk";
import { BulkConfirm } from "./BulkConfirm";
import { LabelPairInput, LabelProblem, LabelRule } from "./LabelsInput";
import { keyProblem } from "./labels";
import { useUnsaved } from "./useUnsaved";
import type { BulkPlan } from "./bulk-plan";
import s from "./Forms.module.css";

type Action = "add" | "remove" | "maintenance" | "end_maintenance" | "disable" | "enable" | "delete";

// The actions the server plans and carries out in one step (spec 017); the others go one call per
// object.
const planned: Partial<Record<Action, "disable" | "enable" | "remove">> = { disable: "disable", enable: "enable", delete: "remove" };

// Durations offered for maintenance from a list; 0 is "until I end it".
const durations = [3600, 7200, 14400, 28800, 0];

interface Props {
  selected: { key: string; name: string }[]; // host:… or check:…
  onDone: () => void;
}

// BulkBar changes many objects at once (spec 006 FR-008): add or remove a label on hosts, or put
// hosts and checks in maintenance. One API call per object, four at a time; then what failed, and
// why. Disable, enable and remove (spec 017) are one request: the server lists what it would do,
// the person confirms, the server does exactly that.
export function BulkBar({ selected, onDone }: Props) {
  const { t } = useTranslation();
  const me = useMe().data;
  const qc = useQueryClient();
  const id = useId();
  const [action, setAction] = useState<Action | null>(null);
  const [labelKey, setLabelKey] = useState("");
  const [labelValue, setLabelValue] = useState("");
  const pairs = useLabels().data?.labels ?? [];
  const [duration, setDuration] = useState(7200);
  const [note, setNote] = useState("");
  const [progress, setProgress] = useState<number | null>(null);
  const [results, setResults] = useState<Outcome<{ key: string; name: string }>[] | null>(null);
  const [plan, setPlan] = useState<BulkPlan | null>(null);
  const [applied, setApplied] = useState<BulkPlan | null>(null);
  const [planError, setPlanError] = useState<string | null>(null);
  const hosts = selected.filter((x) => x.key.startsWith("host:"));
  // A run goes on after the screen is left and its failures would be lost: ask before leaving.
  const leave = useUnsaved(progress !== null, { title: t("bulk.leave_title"), body: t("bulk.leave_body") });
  const targets = action === "maintenance" || action === "end_maintenance" ? selected : hosts;

  const serverAction = action ? planned[action] : undefined;
  const send = (dry: boolean) => post<BulkPlan>("/bulk", { action: serverAction, objects: selected.map((o) => o.key), dry_run: dry });
  const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

  const review = async () => {
    setProgress(0);
    setPlanError(null);
    try {
      setPlan(await send(true));
    } catch (e) {
      setPlanError(message(e));
    }
    setProgress(null);
  };

  const confirm = async () => {
    setProgress(0);
    setPlanError(null);
    try {
      setApplied(await send(false));
      setPlan(null);
      await qc.invalidateQueries();
    } catch (e) {
      setPlanError(message(e));
    }
    setProgress(null);
  };

  const apply = async (ev: FormEvent) => {
    ev.preventDefault();
    if (!action) return;
    if (serverAction) return review();
    const key = labelKey.trim();
    const value = labelValue.trim();
    setProgress(0);
    // Ending maintenance ends the one-off windows and switches running on each object (spec 032).
    let windows: MaintWindow[] = [];
    if (action === "end_maintenance") {
      try {
        windows = await get<MaintWindow[]>("/maintenance");
      } catch (e) {
        setPlanError(e instanceof ApiError ? e.message : t("common.network_error"));
        setProgress(null);
        return;
      }
    }
    const out = await runBulk(
      targets,
      async (o) => {
        if (action === "end_maintenance") {
          const st = standing(windows, o.key, "", false);
          if (st.endable.length === 0) throw new Error(t(st.why === "recurring" ? "bulk.end_recurring" : "bulk.end_none"));
          for (const w of st.endable) await patch(`/maintenance/${w.id}`, { active: false }, { ifMatch: w.version });
          return;
        }
        if (action === "maintenance") return post("/maintenance", maintenanceBody(o.key, duration, note));
        const enc = encodeURIComponent(o.name);
        const h = await get<{ labels: Record<string, string>; version: number }>(`/hosts/${enc}`);
        const kept = Object.entries(h.labels ?? {}).filter(([k]) => k !== key);
        const labels = Object.fromEntries(action === "add" ? [...kept, [key, value]] : kept);
        return patch(`/hosts/${enc}`, { labels }, { ifMatch: h.version });
      },
      4,
      setProgress,
    );
    setResults(out);
    setProgress(null);
    await qc.invalidateQueries({ queryKey: ["overview"] });
    await qc.invalidateQueries({ queryKey: ["maintenance"] });
    if (action === "end_maintenance") await qc.invalidateQueries();
  };

  const failed = results?.filter((r) => !r.ok) ?? [];
  // A label change needs a key that follows the rule, and a value when it adds.
  const labeling = action === "add" || action === "remove";
  const labelReady = labelKey.trim() !== "" && keyProblem(labelKey.trim()) === null && (action === "remove" || labelValue.trim() !== "");
  return (
    <div className={s.bulk} role="region" aria-label={t("bulk.title", { count: selected.length })}>
      <strong>{t("bulk.title", { count: selected.length })}</strong>
      {leave}
      {plan && <BulkConfirm plan={plan} busy={progress !== null} error={planError} onConfirm={confirm} onCancel={() => setPlan(null)} />}
      {applied ? (
        <>
          <p className={f.ok} role="status">
            {t("bulk.changed", { ok: applied.apply, skipped: applied.skip, count: applied.apply })}
          </p>
          <span className={f.buttons}>
            <button type="button" className={f.secondary} onClick={onDone}>
              {t("bulk.done")}
            </button>
          </span>
        </>
      ) : results ? (
        <>
          <p className={failed.length ? f.bad : f.ok} role="status">
            {t("bulk.result", { ok: results.length - failed.length, count: results.length })}
          </p>
          {failed.length > 0 && (
            <ul className={s.consequences}>
              {failed.map((r) => (
                <li key={r.item.key}>
                  <span className={s.example}>{r.item.name}</span>: {r.error}
                </li>
              ))}
            </ul>
          )}
          <span className={f.buttons}>
            <button type="button" className={f.secondary} onClick={onDone}>
              {t("bulk.done")}
            </button>
          </span>
        </>
      ) : (
        <form className={s.inline} onSubmit={apply}>
          <select aria-label={t("bulk.action")} value={action ?? ""} onChange={(e) => {
              setAction((e.target.value || null) as Action | null);
              setPlanError(null); // what failed for the last action is not about this one
            }}
          >
            <option value="">{t("bulk.choose")}</option>
            {can(me, "admin") && hosts.length > 0 && <option value="add">{t("bulk.add_label")}</option>}
            {can(me, "admin") && hosts.length > 0 && <option value="remove">{t("bulk.remove_label")}</option>}
            <option value="maintenance">{t("bulk.maintenance")}</option>
            <option value="end_maintenance">{t("bulk.end_maintenance")}</option>
            {can(me, "admin") && <option value="disable">{t("bulk.disable")}</option>}
            {can(me, "admin") && <option value="enable">{t("bulk.enable")}</option>}
            {can(me, "admin") && <option value="delete">{t("bulk.delete")}</option>}
          </select>
          {(action === "add" || action === "remove") && (
            <LabelPairInput
              k={labelKey}
              v={labelValue}
              onKey={setLabelKey}
              onValue={setLabelValue}
              pairs={pairs}
              describedBy={`${id}-rule ${id}-problem`}
              valueDisabled={action === "remove"}
            />
          )}
          {action === "maintenance" && (
            <>
              <select aria-label={t("bulk.for")} value={duration} onChange={(e) => setDuration(Number(e.target.value))}>
                {durations.map((d) => (
                  <option key={d} value={d}>
                    {d === 0 ? t("bulk.until_ended") : t("bulk.hours", { count: d / 3600 })}
                  </option>
                ))}
              </select>
              <input aria-label={t("maintenance.note")} value={note} onChange={(e) => setNote(e.target.value)} />
            </>
          )}
          {action && (
            <button className={f.primary} aria-busy={progress !== null} disabled={progress !== null || (labeling && !labelReady)}>
              {serverAction
                ? t("bulk.review", { count: selected.length })
                : progress !== null
                  ? t("bulk.progress", { done: progress, count: targets.length })
                  : t("bulk.apply", { count: targets.length })}
            </button>
          )}
          {labeling && (
            <>
              <LabelRule id={`${id}-rule`} />
              <LabelProblem id={`${id}-problem`} name={labelKey.trim()} />
            </>
          )}
          {planError && !plan && (
            <span className={f.error} role="alert">
              {planError}
            </span>
          )}
          <button type="button" className={f.secondary} onClick={onDone}>
            {t("common.cancel")}
          </button>
        </form>
      )}
    </div>
  );
}

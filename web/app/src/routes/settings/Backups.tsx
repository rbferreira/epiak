// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState, type FormEvent, type MouseEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, ensureReauth, get, patch, post, PREFIX, put } from "../../api/client";
import { Empty } from "../../components/Empty";
import { SettingsFrame } from "../../components/SettingsFrame";
import { LoadFailed } from "../../components/LoadFailed";
import { formatTime, useTimeZone } from "../../components/Time";
import { ChoiceRow } from "../../forms/ChoiceRow";
import { Confirm } from "../../forms/Confirm";
import { Conflict } from "../../forms/Conflict";
import { FileField, NumberField, Select, TextField } from "../../forms/fields";
import { SaveBar } from "../../forms/SaveBar";
import { placeError, useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import s from "../../forms/Forms.module.css";
import f from "../Form.module.css";
import h from "../Host.module.css";
import { OffsiteSection, useOffsite } from "./Offsite";

interface Job {
  id: number;
  kind: string;
  parts: string[];
  state: "queued" | "running" | "done" | "failed";
  file_name?: string;
  size_bytes: number;
  estimated_bytes: number;
  error?: string;
  started_at: string;
  finished_at: string | null;
}

interface Schedule {
  backup_enabled: boolean;
  backup_frequency: string;
  backup_keep: number;
  backup_dir: string;
  version: number;
}

interface ScheduleDraft extends Omit<Schedule, "backup_keep"> {
  backup_keep: number | null;
  password: string;
}

const emptySchedule: Schedule = { backup_enabled: false, backup_frequency: "daily", backup_keep: 7, backup_dir: "", version: 0 };
const toScheduleDraft = (v: Schedule): ScheduleDraft => ({
  backup_enabled: v.backup_enabled,
  backup_frequency: v.backup_frequency,
  backup_keep: v.backup_keep,
  backup_dir: v.backup_dir,
  password: "",
  version: v.version,
});

export const parts = ["config", "history", "metrics"];

// size writes bytes for a person: 1.2 MB.
export function size(n: number, lang: string): string {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  let v = n;
  while (v >= 1000 && i < units.length - 1) {
    v /= 1000;
    i++;
  }
  return `${v.toLocaleString(lang, { maximumFractionDigits: i ? 1 : 0 })} ${units[i]}`;
}

// Backups is taking, keeping and restoring backups (spec 006 story 5, ADR-0007): Back up now and
// Restore are immediate actions; Automatic backups and Off-site copy share one sticky SaveBar.
export default function Backups() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const running = (jobs?: Job[]) => (jobs ?? []).some((j) => j.state === "queued" || j.state === "running");
  const list = useQuery({
    queryKey: ["backups"],
    queryFn: () => get<Job[]>("/backups"),
    refetchInterval: (q) => (running(q.state.data) ? 2000 : false),
  });
  const [restoring, setRestoring] = useState<Job | "upload" | null>(null);
  return (
    <SettingsFrame area="backups">
      <div className={f.sections}>
        <BackUpNow />
        <BackupSettings />
        <section className={f.section} aria-labelledby="backups-list">
          <div className={f.about}>
            <h2 id="backups-list">{t("backups.list")}</h2>
            <p>{t("backups.list_explain")}</p>
          </div>
          <div className={f.box}>
            <LoadFailed query={list} />
            {list.isSuccess && (list.data?.length ?? 0) === 0 ? (
              <Empty inPanel className={f.full}>
                {t("backups.none")}
              </Empty>
            ) : (
              <ul className={h.list}>
                {(list.data ?? []).map((j) => (
                  <li key={j.id}>
                    <span className={h.mono}>{formatTime(j.started_at, i18n.language, tz)}</span>
                    <span>
                      {t("backups.kind_" + j.kind, { defaultValue: j.kind })} · {j.parts.map((p) => t("backups.part_" + p)).join(", ")}
                    </span>
                    <span className={j.state === "failed" ? f.error : h.muted}>
                      {j.state === "done"
                        ? size(j.size_bytes, i18n.language)
                        : j.state === "failed"
                          ? t("backups.failed", { error: j.error ?? "" })
                          : t("backups.running", { size: size(j.estimated_bytes, i18n.language) })}
                    </span>
                    {j.state === "done" && (
                      <span className={f.buttons}>
                        <a className={f.secondary} href={`${PREFIX}/backups/${j.id}/download`} download={j.file_name} onClick={downloadAfterReauth}>
                          {t("backups.download")}
                        </a>
                        <button type="button" className={f.secondary} onClick={() => setRestoring(j)}>
                          {t("backups.restore")}
                        </button>
                      </span>
                    )}
                  </li>
                ))}
              </ul>
            )}
            <div className={f.buttons}>
              <button type="button" className={f.secondary} onClick={() => setRestoring("upload")}>
                {t("backups.restore_file")}
              </button>
            </div>
          </div>
        </section>
      </div>
      {restoring && <RestoreDialog key={restoring === "upload" ? "upload" : restoring.id} from={restoring} onClose={() => setRestoring(null)} />}
    </SettingsFrame>
  );
}

// BackupSettings owns the screen's single SaveBar for Automatic backups and Off-site copy (spec 105):
// Save sends each part that changed to its endpoint one after the other; any part that succeeds
// becomes clean, and any part that fails shows its error in its own section while staying listed.
function BackupSettings() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const autoId = useId();
  const q = useQuery({ queryKey: ["settings"], queryFn: () => get<Schedule>("/settings") });
  const reloadAuto = async () => {
    const fresh = await get<Schedule>("/settings");
    qc.setQueryData<Schedule>(["settings"], (old) => (old ? { ...old, ...fresh } : fresh));
    return toScheduleDraft(fresh);
  };
  const auto = useForm(toScheduleDraft(q.data ?? emptySchedule), reloadAuto, t("common.network_error"));
  const offsite = useOffsite();
  const [saved, setSaved] = useState(false);

  const loadedAuto = q.data;
  const { dirty: autoDirtyRaw, conflict: autoConflict, reset: resetAuto } = auto;
  useEffect(() => {
    if (loadedAuto && !autoDirtyRaw && !autoConflict) resetAuto(toScheduleDraft(loadedAuto));
  }, [loadedAuto, autoDirtyRaw, autoConflict, resetAuto]);

  const autoDirty = !!loadedAuto && auto.dirty;
  const d = auto.draft;
  const canSaveAuto = !autoDirty || d.backup_keep !== null;
  const dirty = autoDirty || offsite.dirty;
  const saving = auto.saving || offsite.saving;
  const leave = useUnsaved(dirty);

  const autoChanges = autoDirty
    ? auto.changes({
        backup_enabled: t("backups.auto"),
        backup_frequency: t("backups.frequency"),
        backup_keep: t("backups.keep"),
        backup_dir: t("backups.dir"),
        password: t("backups.auto_password"),
      })
    : [];
  const changes = [...autoChanges, ...offsite.changes];

  const editAuto = <K extends keyof ScheduleDraft>(k: K, v: ScheduleDraft[K]) => {
    setSaved(false);
    auto.set(k, v);
  };

  const saveAuto = async (): Promise<boolean> => {
    if (!loadedAuto || !autoDirty) return true;
    const ok = await auto.submit(async (draft) => {
      const body: Partial<Schedule> = {};
      if (draft.backup_enabled !== loadedAuto.backup_enabled) body.backup_enabled = draft.backup_enabled;
      if (draft.backup_frequency !== loadedAuto.backup_frequency) body.backup_frequency = draft.backup_frequency;
      if (draft.backup_keep !== null && draft.backup_keep !== loadedAuto.backup_keep) body.backup_keep = draft.backup_keep;
      if (draft.backup_dir !== loadedAuto.backup_dir) body.backup_dir = draft.backup_dir;
      let nextSchedule = loadedAuto;
      try {
        if (Object.keys(body).length > 0) {
          const patched = await patch<Schedule>("/settings", body, { ifMatch: draft.version });
          nextSchedule = patched && typeof patched.version === "number" ? patched : await get<Schedule>("/settings");
          qc.setQueryData<Schedule>(["settings"], (old) => (old ? { ...old, ...nextSchedule } : nextSchedule));
        }
        if (draft.password) {
          await put("/settings/backup-password", { password: draft.password });
        }
        void qc.invalidateQueries({ queryKey: ["settings"] });
        return toScheduleDraft(nextSchedule);
      } catch (e) {
        // If the schedule patch already succeeded before password failed, keep the new version so a
        // retry sends only the password.
        if (nextSchedule !== loadedAuto) {
          resetAuto(toScheduleDraft(nextSchedule));
          auto.set("password", draft.password);
        }
        throw e;
      }
    });
    return ok;
  };

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    if (!canSaveAuto || !offsite.canSave) return;
    setSaved(false);
    const autoOk = autoDirty ? await saveAuto() : true;
    const offsiteOk = offsite.dirty ? await offsite.save() : true;
    if (autoOk && offsiteOk) setSaved(true);
  };

  const discard = () => {
    setSaved(false);
    auto.revert();
    offsite.revert();
  };

  const autoFieldKeys = new Set(["backup_frequency", "backup_keep", "backup_dir", "password"]);
  const autoExtraError = auto.formError ?? Object.entries(auto.errors).find(([k]) => !autoFieldKeys.has(k))?.[1] ?? null;
  return (
    <form onSubmit={(ev) => void save(ev)} aria-label={t("settings.area.backups.title")}>
      <fieldset className={f.sections} disabled={saving}>
        {loadedAuto && (
          <section className={f.section} aria-labelledby={autoId}>
            <div className={f.about}>
              <h2 id={autoId}>{t("backups.auto")}</h2>
              <p>{t("backups.auto_explain")}</p>
            </div>
            <div className={`${f.form} ${f.box}`}>
              {auto.conflict && (
                <Conflict
                  mine={d}
                  theirs={auto.conflict}
                  label={(k) => {
                    const labels: Record<string, string> = {
                      backup_enabled: t("backups.auto"),
                      backup_frequency: t("backups.frequency"),
                      backup_keep: t("backups.keep"),
                      backup_dir: t("backups.dir"),
                      password: t("backups.auto_password"),
                    };
                    return labels[k] ?? k;
                  }}
                  onReload={auto.takeTheirs}
                  onOverwrite={auto.keepMine}
                />
              )}
              <ChoiceRow label={t("backups.auto")} checked={d.backup_enabled} onChange={(v) => editAuto("backup_enabled", v)} />
              <Select
                label={t("backups.frequency")}
                value={d.backup_frequency}
                onChange={(v) => editAuto("backup_frequency", v)}
                error={auto.errors.backup_frequency}
                options={["hourly", "daily", "weekly"].map((x) => ({ value: x, label: t("backups.frequency_" + x) }))}
              />
              <NumberField
                label={t("backups.keep")}
                hint={t("server.range", { min: 1, max: 365 })}
                min={1}
                max={365}
                value={d.backup_keep}
                onChange={(v) => editAuto("backup_keep", v)}
                error={auto.errors.backup_keep}
              />
              <TextField label={t("backups.dir")} hint={t("backups.dir_hint")} value={d.backup_dir} onChange={(v) => editAuto("backup_dir", v)} error={auto.errors.backup_dir} spellCheck={false} />
              <TextField
                label={t("backups.auto_password")}
                hint={t("backups.auto_password_hint")}
                type="password"
                value={d.password}
                onChange={(v) => editAuto("password", v)}
                error={auto.errors.password}
                autoComplete="new-password"
              />
              {autoExtraError && (
                <p className={f.error} role="alert">
                  {autoExtraError}
                </p>
              )}
            </div>
          </section>
        )}
        <OffsiteSection state={offsite} formatSize={size} onEdit={() => setSaved(false)} />
      </fieldset>
      <SaveBar dirty={dirty} saving={saving} saved={saved} canSave={canSaveAuto && offsite.canSave} changes={changes} onDiscard={discard} />
      {leave}
    </form>
  );
}

function BackUpNow() {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const id = useId();
  const [chosen, setChosen] = useState<string[]>(["config", "history"]);
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const busyRef = useRef(false);
  const [error, setError] = useState<string | null>(null);
  const estimate = useQuery({
    queryKey: ["backups", "estimate", chosen.join(",")],
    queryFn: () => post<{ estimated_bytes: number }>("/backups/estimate", { parts: chosen }),
    enabled: chosen.length > 0,
  });
  const start = async (ev: FormEvent) => {
    ev.preventDefault();
    if (busyRef.current) return;
    busyRef.current = true;
    setBusy(true);
    setError(null);
    try {
      await post("/backups", { parts: chosen, password });
      setPassword("");
      await qc.invalidateQueries({ queryKey: ["backups"] });
    } catch (e) {
      const p = placeError(e, t("common.network_error"));
      setError(Object.values(p.fields)[0] ?? p.form);
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  };
  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("backups.now")}</h2>
        <p>{t("backups.now_explain")}</p>
      </div>
      <form className={`${f.form} ${f.box}`} onSubmit={start} aria-label={t("backups.now")}>
        <fieldset className={f.choices}>
          <legend className={f.legend}>{t("backups.parts")}</legend>
          <div className={s.inline}>
            {parts.map((p) => (
              <label key={p} className={s.inline}>
                <input type="checkbox" checked={chosen.includes(p)} disabled={p === "config"} onChange={(e) => setChosen(e.target.checked ? [...chosen, p] : chosen.filter((x) => x !== p))} />
                {t("backups.part_" + p)}
              </label>
            ))}
          </div>
          {estimate.data && <p className={f.hint}>{t("backups.estimate", { size: size(estimate.data.estimated_bytes, i18n.language) })}</p>}
        </fieldset>
        <TextField label={t("backups.password")} hint={t("backups.password_hint")} type="password" value={password} onChange={setPassword} required autoComplete="new-password" />
        {error && (
          <p className={f.error} role="alert">
            {error}
          </p>
        )}
        <div className={f.buttons}>
          <button className={f.secondary} aria-busy={busy} disabled={busy}>
            {t("backups.start")}
          </button>
        </div>
      </form>
    </section>
  );
}

// RestoreDialog replaces everything with a backup (story 5, AS2): it says so, says a backup of now
// is taken first and that sessions end, and needs the backup's password.
function RestoreDialog({ from, onClose }: { from: Job | "upload"; onClose: () => void }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const id = useId();
  const region = useRef<HTMLDivElement>(null);
  // It opens below the list, out of sight on a long page: bring it into view and put focus in it.
  useEffect(() => {
    region.current?.scrollIntoView?.({ block: "nearest" });
    region.current?.focus();
  }, []);
  const [file, setFile] = useState<File | null>(null);
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const busyRef = useRef(false);
  const [done, setDone] = useState(false);
  // Which backup replaces everything, said at both steps so a wrong row is caught at the last one.
  const which =
    from === "upload"
      ? file
        ? t("backups.restore_which_file", { name: file.name })
        : undefined
      : t("backups.restore_which", { when: formatTime(from.started_at, i18n.language, tz), size: size(from.size_bytes, i18n.language) });
  const restore = async () => {
    if (busyRef.current) return;
    busyRef.current = true;
    setBusy(true);
    setError(null);
    const body = new FormData();
    body.append("password", password);
    body.append("confirm", "true");
    if (from === "upload" && file) body.append("file", file);
    else if (from !== "upload") body.append("backup_id", String(from.id));
    try {
      await post("/restore", body);
      setAsking(false);
      setDone(true);
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
      setAsking(false);
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  };
  return (
    <div className={f.box} role="region" aria-labelledby={id} ref={region} tabIndex={-1}>
      <h2 id={id}>{t("backups.restore_title")}</h2>
      {which && <p>{which}</p>}
      {done ? (
        <p className={f.ok} role="status">
          {t("restore.done")}
        </p>
      ) : (
        <form
          className={f.form}
          onSubmit={(ev) => {
            ev.preventDefault();
            if (!busyRef.current) setAsking(true);
          }}
        >
          {from === "upload" && (
            <FileField id={id + "-file"} label={t("restore.file")} required fileName={file?.name ?? null} onChange={setFile} />
          )}
          <TextField label={t("restore.password")} type="password" value={password} onChange={setPassword} required autoComplete="off" />
          {error && (
            <p className={f.error} role="alert">
              {error}
            </p>
          )}
          <div className={f.buttons}>
            <button className={`${f.secondary} ${s.danger}`} aria-busy={busy} disabled={busy}>
              {t("backups.restore")}
            </button>
            <button type="button" className={f.secondary} disabled={busy} onClick={onClose}>
              {t("common.cancel")}
            </button>
          </div>
        </form>
      )}
      <Confirm
        open={asking}
        title={t("backups.restore_title")}
        body={which}
        consequences={[t("backups.restore_replaces"), t("backups.restore_first"), t("tls.sessions_end")]}
        action={t("backups.restore")}
        danger
        busy={busy}
        onConfirm={() => void restore()}
        onCancel={() => {
          if (!busyRef.current) setAsking(false);
        }}
      />
    </div>
  );
}

// downloadAfterReauth: the browser fetches a download by itself, so the API cannot ask for the
// password and repeat it; the window is opened first, then the file is asked for (spec 089).
function downloadAfterReauth(ev: MouseEvent<HTMLAnchorElement>) {
  ev.preventDefault();
  const { href, download } = ev.currentTarget;
  void ensureReauth()
    .catch(() => false)
    .then((ok) => {
      if (!ok) return;
      const a = document.createElement("a");
      a.href = href;
      a.download = download;
      a.click();
    });
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent, type MouseEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, ensureReauth, get, patch, post, PREFIX, put } from "../../api/client";
import { formatTime, useTimeZone } from "../../components/Time";
import { Confirm } from "../../forms/Confirm";
import { NumberField, Select, TextField, Toggle } from "../../forms/fields";
import { placeError } from "../../forms/useForm";
import { SettingsFrame } from "../../components/SettingsFrame";
import { OffsiteCopy } from "./Offsite";
import f from "../Form.module.css";
import h from "../Host.module.css";
import s from "../../forms/Forms.module.css";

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

// Backups is taking, keeping and restoring backups (spec 006 story 5, ADR-0007).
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
        <AutoSchedule />
        <OffsiteCopy formatSize={size} />
        <section className={f.section} aria-labelledby="backups-list">
          <div className={f.about}>
            <h2 id="backups-list">{t("backups.list")}</h2>
            <p>{t("backups.list_explain")}</p>
          </div>
          <div className={f.box}>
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
            <span>
              <button type="button" className={f.secondary} onClick={() => setRestoring("upload")}>
                {t("backups.restore_file")}
              </button>
            </span>
          </div>
        </section>
      </div>
      {restoring && <RestoreDialog from={restoring} onClose={() => setRestoring(null)} />}
    </SettingsFrame>
  );
}

function BackUpNow() {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const id = useId();
  const [chosen, setChosen] = useState<string[]>(["config", "history"]);
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const estimate = useQuery({
    queryKey: ["backups", "estimate", chosen.join(",")],
    queryFn: () => post<{ estimated_bytes: number }>("/backups/estimate", { parts: chosen }),
    enabled: chosen.length > 0,
  });
  const start = async (ev: FormEvent) => {
    ev.preventDefault();
    setError(null);
    try {
      await post("/backups", { parts: chosen, password });
      setPassword("");
      await qc.invalidateQueries({ queryKey: ["backups"] });
    } catch (e) {
      const p = placeError(e, t("common.network_error"));
      setError(Object.values(p.fields)[0] ?? p.form);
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
          <button className={f.primary}>{t("backups.start")}</button>
        </div>
      </form>
    </section>
  );
}

function AutoSchedule() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const id = useId();
  const q = useQuery({ queryKey: ["settings"], queryFn: () => get<Schedule>("/settings") });
  const [draft, setDraft] = useState<Partial<Schedule>>({});
  const [password, setPassword] = useState("");
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  if (!q.data) return null;
  const cur = { ...q.data, ...draft };
  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    setMsg(null);
    try {
      if (Object.keys(draft).length > 0) await patch("/settings", draft, { ifMatch: q.data?.version });
      if (password) await put("/settings/backup-password", { password });
      setDraft({});
      setPassword("");
      await qc.invalidateQueries({ queryKey: ["settings"] });
      setMsg({ ok: true, text: t("server.saved") });
    } catch (e) {
      setMsg({ ok: false, text: e instanceof ApiError ? e.message : t("common.network_error") });
    }
  };
  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("backups.auto")}</h2>
        <p>{t("backups.auto_explain")}</p>
      </div>
      <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={t("backups.auto")}>
        <div className={f.rows}>
          <Toggle label={t("backups.auto_on")} checked={cur.backup_enabled} onChange={(v) => setDraft({ ...draft, backup_enabled: v })} />
        </div>
        <Select
          label={t("backups.frequency")}
          value={cur.backup_frequency}
          onChange={(v) => setDraft({ ...draft, backup_frequency: v })}
          options={["hourly", "daily", "weekly"].map((x) => ({ value: x, label: t("backups.frequency_" + x) }))}
        />
        <NumberField label={t("backups.keep")} hint={t("server.range", { min: 1, max: 365 })} min={1} max={365} value={cur.backup_keep} onChange={(v) => setDraft({ ...draft, backup_keep: v ?? 1 })} />
        <TextField label={t("backups.dir")} hint={t("backups.dir_hint")} value={cur.backup_dir} onChange={(v) => setDraft({ ...draft, backup_dir: v })} spellCheck={false} />
        <TextField label={t("backups.auto_password")} hint={t("backups.auto_password_hint")} type="password" value={password} onChange={setPassword} autoComplete="new-password" />
        {msg && (
          <p className={msg.ok ? f.ok : f.error} role={msg.ok ? "status" : "alert"}>
            {msg.text}
          </p>
        )}
        <div className={f.buttons}>
          <button className={f.primary} disabled={Object.keys(draft).length === 0 && !password}>
            {t("form.save")}
          </button>
        </div>
      </form>
    </section>
  );
}

// RestoreDialog replaces everything with a backup (story 5, AS2): it says so, says a backup of now
// is taken first and that sessions end, and needs the backup's password.
function RestoreDialog({ from, onClose }: { from: Job | "upload"; onClose: () => void }) {
  const { t } = useTranslation();
  const id = useId();
  const [file, setFile] = useState<File | null>(null);
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [asking, setAsking] = useState(false);
  const [done, setDone] = useState(false);
  const restore = async () => {
    setAsking(false);
    setError(null);
    const body = new FormData();
    body.append("password", password);
    body.append("confirm", "true");
    if (from === "upload" && file) body.append("file", file);
    else if (from !== "upload") body.append("backup_id", String(from.id));
    try {
      await post("/restore", body);
      setDone(true);
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  return (
    <div className={f.box} role="region" aria-labelledby={id}>
      <h2 id={id}>{t("backups.restore_title")}</h2>
      {done ? (
        <p className={f.ok} role="status">
          {t("restore.done")}
        </p>
      ) : (
        <form
          className={f.form}
          onSubmit={(ev) => {
            ev.preventDefault();
            setAsking(true);
          }}
        >
          {from === "upload" && (
            <div className={f.field}>
              <label htmlFor={id + "-file"}>{t("restore.file")}</label>
              <input id={id + "-file"} type="file" required onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
            </div>
          )}
          <TextField label={t("restore.password")} type="password" value={password} onChange={setPassword} required autoComplete="off" />
          {error && (
            <p className={f.error} role="alert">
              {error}
            </p>
          )}
          <div className={f.buttons}>
            <button className={`${f.secondary} ${s.danger}`}>{t("backups.restore")}</button>
            <button type="button" className={f.secondary} onClick={onClose}>
              {t("common.cancel")}
            </button>
          </div>
        </form>
      )}
      <Confirm
        open={asking}
        title={t("backups.restore_title")}
        consequences={[t("backups.restore_replaces"), t("backups.restore_first"), t("tls.sessions_end")]}
        action={t("backups.restore")}
        danger
        onConfirm={() => void restore()}
        onCancel={() => setAsking(false)}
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

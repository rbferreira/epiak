// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, get, post, put } from "../../api/client";
import { formatTime, useTimeZone } from "../../components/Time";
import { NumberField, Select, TextField, Toggle } from "../../forms/fields";
import { placeError } from "../../forms/useForm";
import f from "../Form.module.css";
import { body, hasSavedSecret, ready, toDraft, type Draft, type Kind, type Offsite } from "./offsiteModel";

interface TestResult {
  ok: boolean;
  host_key?: string;
  host_key_type?: string;
}

// OffsiteCopy is Settings › Backups › Off-site copy (spec 040): after each backup is written here, a
// copy goes to one S3-compatible bucket or SFTP directory. The secret is write-only; an SFTP host
// key is read by Test and confirmed by the administrator, never trusted on first use.
export function OffsiteCopy({ formatSize }: { formatSize: (n: number, lang: string) => string }) {
  const q = useQuery({ queryKey: ["backup-offsite"], queryFn: () => get<Offsite>("/settings/backup-offsite") });
  if (!q.data) return null;
  return <OffsiteForm key={q.data.version} saved={q.data} formatSize={formatSize} />;
}

function OffsiteForm({ saved, formatSize }: { saved: Offsite; formatSize: (n: number, lang: string) => string }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const qc = useQueryClient();
  const id = useId();
  const [d, setD] = useState<Draft>(toDraft(saved));
  const [dirty, setDirty] = useState(false);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [hostKey, setHostKey] = useState<{ fingerprint: string; type: string } | null>(null);
  const edit = (next: Partial<Draft>) => {
    setD({ ...d, ...next });
    setDirty(true);
    setMsg(null);
  };
  const s3 = (k: keyof Draft["s3"], v: string | boolean) => edit({ s3: { ...d.s3, [k]: v } });
  const sftp = (k: keyof Draft["sftp"], v: string | number) => edit({ sftp: { ...d.sftp, [k]: v } });
  const savedSecret = hasSavedSecret(saved, d);
  const failure = (e: unknown) => {
    const p = placeError(e, t("common.network_error"));
    return Object.values(p.fields)[0] ?? p.form ?? t("common.network_error");
  };

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    setBusy(true);
    setMsg(null);
    try {
      await put("/settings/backup-offsite", body(d), saved.version > 0 ? { ifMatch: saved.version } : undefined);
      await qc.invalidateQueries({ queryKey: ["backup-offsite"] });
    } catch (e) {
      setMsg({ ok: false, text: failure(e) });
    } finally {
      setBusy(false);
    }
  };
  const test = async () => {
    setBusy(true);
    setMsg(null);
    setHostKey(null);
    try {
      const r = await post<TestResult>("/settings/backup-offsite/test", body(d));
      if (r.host_key && !r.ok) setHostKey({ fingerprint: r.host_key, type: r.host_key_type ?? "" });
      else setMsg({ ok: r.ok, text: t(r.ok ? "offsite.test_ok" : "offsite.test_failed_plain") });
    } catch (e) {
      if (e instanceof ApiError && e.code === "offsite_host_key_changed") {
        const p = e.fields as { fingerprint?: string; type?: string };
        if (p.fingerprint) setHostKey({ fingerprint: p.fingerprint, type: p.type ?? "" });
      }
      setMsg({ ok: false, text: failure(e) });
    } finally {
      setBusy(false);
    }
  };

  const last = saved.last;
  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("offsite.title")}</h2>
        <p>{t("offsite.explain")}</p>
      </div>
      <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={t("offsite.title")}>
        <Select
          label={t("offsite.kind")}
          value={d.kind}
          onChange={(v) => edit({ kind: v as Kind, secret: undefined })}
          options={(["none", "s3", "sftp"] as const).map((k) => ({ value: k, label: t("offsite.kind_" + k) }))}
        />
        {d.kind === "s3" && (
          <>
            <TextField label={t("offsite.endpoint")} hint={t("offsite.endpoint_hint")} example="https://minio.example.com:9000" value={d.s3.endpoint} onChange={(v) => s3("endpoint", v)} type="url" required spellCheck={false} />
            <TextField label={t("offsite.region")} hint={t("offsite.region_hint")} example="us-east-1" value={d.s3.region} onChange={(v) => s3("region", v)} spellCheck={false} />
            <TextField label={t("offsite.bucket")} example="epiak-backups" value={d.s3.bucket} onChange={(v) => s3("bucket", v)} required spellCheck={false} />
            <TextField label={t("offsite.prefix")} hint={t("offsite.prefix_hint")} example="homelab/" value={d.s3.prefix} onChange={(v) => s3("prefix", v)} spellCheck={false} />
            <TextField label={t("offsite.access_key_id")} value={d.s3.access_key_id} onChange={(v) => s3("access_key_id", v)} required autoComplete="off" spellCheck={false} />
            <TextField
              label={t("offsite.secret_access_key")}
              hint={t(savedSecret ? "offsite.secret_kept" : "offsite.secret_hint")}
              value={d.secret ?? ""}
              onChange={(v) => edit({ secret: v === "" ? undefined : v })}
              type="password"
              autoComplete="new-password"
            />
            <div className={f.rows}>
              <Toggle label={t("offsite.path_style")} hint={t("offsite.path_style_hint")} checked={d.s3.path_style} onChange={(v) => s3("path_style", v)} />
            </div>
          </>
        )}
        {d.kind === "sftp" && (
          <>
            <TextField label={t("offsite.host")} example="backup.example.com" value={d.sftp.host} onChange={(v) => sftp("host", v)} required spellCheck={false} />
            <NumberField label={t("offsite.port")} min={1} max={65535} value={d.sftp.port} onChange={(v) => sftp("port", v ?? 22)} />
            <TextField label={t("offsite.username")} value={d.sftp.username} onChange={(v) => sftp("username", v)} required autoComplete="off" spellCheck={false} />
            <Select
              label={t("offsite.auth")}
              value={d.sftp.auth}
              onChange={(v) => edit({ sftp: { ...d.sftp, auth: v as Draft["sftp"]["auth"] }, secret: undefined })}
              options={(["password", "key"] as const).map((k) => ({ value: k, label: t("offsite.auth_" + k) }))}
            />
            {d.sftp.auth === "password" ? (
              <TextField
                label={t("offsite.password")}
                hint={t(savedSecret ? "offsite.secret_kept" : "offsite.secret_hint")}
                value={d.secret ?? ""}
                onChange={(v) => edit({ secret: v === "" ? undefined : v })}
                type="password"
                autoComplete="new-password"
              />
            ) : (
              <div className={f.field}>
                <label htmlFor={id + "-key"}>{t("offsite.private_key")}</label>
                <textarea id={id + "-key"} rows={5} value={d.secret ?? ""} onChange={(e) => edit({ secret: e.target.value === "" ? undefined : e.target.value })} spellCheck={false} autoComplete="off" />
                <p className={f.hint}>{t(savedSecret ? "offsite.secret_kept" : "offsite.private_key_hint")}</p>
              </div>
            )}
            <TextField label={t("offsite.directory")} example="/srv/backups/epiak" value={d.sftp.directory} onChange={(v) => sftp("directory", v)} required spellCheck={false} />
            <TextField
              label={t("offsite.fingerprint")}
              hint={t("offsite.fingerprint_hint")}
              example="SHA256:…"
              value={d.sftp.host_key_fingerprint}
              onChange={(v) => sftp("host_key_fingerprint", v)}
              spellCheck={false}
            />
            {hostKey && (
              <div className={f.done}>
                <p>{t("offsite.host_key_read", { type: hostKey.type })}</p>
                <code>{hostKey.fingerprint}</code>
                <p className={f.hint}>{t("offsite.host_key_confirm")}</p>
                <span>
                  <button
                    type="button"
                    className={f.secondary}
                    onClick={() => {
                      sftp("host_key_fingerprint", hostKey.fingerprint);
                      setHostKey(null);
                    }}
                  >
                    {t("offsite.host_key_use")}
                  </button>
                </span>
              </div>
            )}
          </>
        )}
        {saved.kind !== "none" && (
          <p className={last && !last.ok ? f.error : f.hint} role="status">
            {!last
              ? t("offsite.last_none")
              : last.ok
                ? t("offsite.last_ok", { when: formatTime(last.at, i18n.language, tz), file: last.file ?? "", size: formatSize(last.size_bytes, i18n.language) })
                : t("offsite.last_failed", { when: formatTime(last.at, i18n.language, tz), error: last.error ?? "" })}
          </p>
        )}
        {msg && (
          <p className={msg.ok ? f.ok : f.error} role={msg.ok ? "status" : "alert"}>
            {msg.text}
          </p>
        )}
        <div className={f.buttons}>
          <button className={f.primary} aria-busy={busy} disabled={busy || !dirty || !ready(saved, d)}>
            {t("form.save")}
          </button>
          {d.kind !== "none" && (
            <button type="button" className={f.secondary} onClick={test} aria-busy={busy} disabled={busy || !ready(saved, d, true)}>
              {t("offsite.test")}
            </button>
          )}
        </div>
      </form>
    </section>
  );
}

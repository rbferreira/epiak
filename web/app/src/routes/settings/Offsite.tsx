// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, get, post, put } from "../../api/client";
import { formatTime, useTimeZone } from "../../components/Time";
import { ChoiceRow } from "../../forms/ChoiceRow";
import { Conflict } from "../../forms/Conflict";
import { NumberField, Select, TextField } from "../../forms/fields";
import { changedLabels, placeError, useForm } from "../../forms/useForm";
import f from "../Form.module.css";
import { body, hasSavedSecret, ready, toDraft, type Draft, type Kind, type Offsite } from "./offsiteModel";

interface TestResult {
  ok: boolean;
  host_key?: string;
  host_key_type?: string;
}

export interface OffsiteState {
  saved: Offsite | undefined;
  draft: Draft | undefined;
  dirty: boolean;
  canSave: boolean;
  saving: boolean;
  changes: string[];
  msg: { ok: boolean; text: string } | null;
  conflict: Draft | null;
  hostKey: { fingerprint: string; type: string } | null;
  busy: boolean;
  edit: (next: Partial<Draft>) => void;
  s3: (k: keyof Draft["s3"], v: string | boolean) => void;
  sftp: (k: keyof Draft["sftp"], v: string | number | null) => void;
  clearHostKey: () => void;
  test: () => Promise<void>;
  save: () => Promise<boolean>;
  revert: () => void;
  takeTheirs: () => void;
  keepMine: () => void;
}

const emptyOffsite: Offsite = { kind: "none", secret_set: false, version: 0 };

// useOffsite manages Settings › Backups › Off-site copy (spec 040) so it saves through the screen's
// single SaveBar (spec 105) instead of a second Save button.
export function useOffsite(): OffsiteState {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["backup-offsite"], queryFn: () => get<Offsite>("/settings/backup-offsite") });
  const reload = async () => {
    const fresh = await get<Offsite>("/settings/backup-offsite");
    qc.setQueryData<Offsite>(["backup-offsite"], fresh);
    return toDraft(fresh);
  };
  const form = useForm(toDraft(q.data ?? emptyOffsite), reload, t("common.network_error"));
  const [testing, setTesting] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [hostKey, setHostKey] = useState<{ fingerprint: string; type: string } | null>(null);

  const saved = q.data;
  const { dirty, conflict, reset } = form;
  useEffect(() => {
    if (saved && !dirty && !conflict) reset(toDraft(saved));
  }, [saved, dirty, conflict, reset]);

  const d = form.draft;
  const failure = (e: unknown) => {
    const p = placeError(e, t("common.network_error"));
    return Object.values(p.fields)[0] ?? p.form ?? t("common.network_error");
  };

  const edit = (next: Partial<Draft>) => {
    setMsg(null);
    if (next.kind !== undefined) form.set("kind", next.kind);
    if (next.s3 !== undefined) form.set("s3", next.s3);
    if (next.sftp !== undefined) form.set("sftp", next.sftp);
    if ("secret" in next) form.set("secret", next.secret);
  };
  const s3 = (k: keyof Draft["s3"], v: string | boolean) => edit({ s3: { ...d.s3, [k]: v } });
  const sftp = (k: keyof Draft["sftp"], v: string | number | null) => edit({ sftp: { ...d.sftp, [k]: v } });

  const changes: string[] = (() => {
    if (!saved || !form.dirty) return [];
    const base = toDraft(saved);
    const out: string[] = [];
    if (d.kind !== base.kind) out.push(t("offsite.kind"));
    if (d.kind === "s3") {
      out.push(
        ...changedLabels(base.s3, d.s3, {
          endpoint: t("offsite.endpoint"),
          region: t("offsite.region"),
          bucket: t("offsite.bucket"),
          prefix: t("offsite.prefix"),
          access_key_id: t("offsite.access_key_id"),
          path_style: t("offsite.path_style"),
        }),
      );
      if (d.secret) out.push(t("offsite.secret_access_key"));
    } else if (d.kind === "sftp") {
      out.push(
        ...changedLabels(base.sftp, d.sftp, {
          host: t("offsite.host"),
          port: t("offsite.port"),
          username: t("offsite.username"),
          auth: t("offsite.auth"),
          directory: t("offsite.directory"),
          host_key_fingerprint: t("offsite.fingerprint"),
        }),
      );
      if (d.secret) out.push(d.sftp.auth === "password" ? t("offsite.password") : t("offsite.private_key"));
    }
    return out.length > 0 ? out : [t("offsite.title")];
  })();

  const save = async () => {
    if (!saved || !form.dirty) return true;
    setMsg(null);
    let saveError: string | null = null;
    const ok = await form.submit(async (draft) => {
      try {
        const out = await put<Offsite>("/settings/backup-offsite", body(draft), draft.version > 0 ? { ifMatch: draft.version } : undefined);
        const fresh = out && typeof out.version === "number" ? out : await get<Offsite>("/settings/backup-offsite");
        qc.setQueryData<Offsite>(["backup-offsite"], fresh);
        void qc.invalidateQueries({ queryKey: ["backup-offsite"] });
        return toDraft(fresh);
      } catch (e) {
        const p = placeError(e, t("common.network_error"));
        if (!p.conflict) saveError = Object.values(p.fields)[0] ?? p.form ?? t("common.network_error");
        throw e;
      }
    });
    if (!ok && saveError) setMsg({ ok: false, text: saveError });
    return ok;
  };

  const test = async () => {
    setTesting(true);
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
      setTesting(false);
    }
  };

  const revert = () => {
    setMsg(null);
    setHostKey(null);
    form.revert();
  };

  return {
    saved,
    draft: saved ? d : undefined,
    dirty: !!saved && form.dirty,
    canSave: !saved || !form.dirty || ready(saved, d),
    saving: form.saving,
    changes,
    msg,
    conflict: form.conflict,
    hostKey,
    busy: form.saving || testing,
    edit,
    s3,
    sftp,
    clearHostKey: () => setHostKey(null),
    test,
    save,
    revert,
    takeTheirs: form.takeTheirs,
    keepMine: form.keepMine,
  };
}

// OffsiteSection is Settings › Backups › Off-site copy (spec 040): fields inside the screen's single
// form, plus its own Test action whose result shows in place.
export function OffsiteSection({
  state,
  formatSize,
  onEdit,
}: {
  state: OffsiteState;
  formatSize: (n: number, lang: string) => string;
  onEdit: () => void;
}) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const id = useId();
  if (!state.saved || !state.draft) return null;
  const saved = state.saved;
  const d = state.draft;
  const savedSecret = hasSavedSecret(saved, d);
  const last = saved.last;
  const edit = (next: Partial<Draft>) => {
    onEdit();
    state.edit(next);
  };
  const s3 = (k: keyof Draft["s3"], v: string | boolean) => {
    onEdit();
    state.s3(k, v);
  };
  const sftp = (k: keyof Draft["sftp"], v: string | number | null) => {
    onEdit();
    state.sftp(k, v);
  };

  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("offsite.title")}</h2>
        <p>{t("offsite.explain")}</p>
      </div>
      <div className={`${f.form} ${f.box}`}>
        {state.conflict && (
          <Conflict
            mine={d}
            theirs={state.conflict}
            label={(k) => {
              const labels: Record<string, string> = {
                kind: t("offsite.kind"),
                s3: t("offsite.kind_s3"),
                sftp: t("offsite.kind_sftp"),
                secret: d.kind === "s3" ? t("offsite.secret_access_key") : d.sftp.auth === "password" ? t("offsite.password") : t("offsite.private_key"),
              };
              return labels[k] ?? k;
            }}
            onReload={state.takeTheirs}
            onOverwrite={state.keepMine}
          />
        )}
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
            <ChoiceRow label={t("offsite.path_style")} hint={t("offsite.path_style_hint")} checked={d.s3.path_style} onChange={(v) => s3("path_style", v)} />
          </>
        )}
        {d.kind === "sftp" && (
          <>
            <TextField label={t("offsite.host")} example="backup.example.com" value={d.sftp.host} onChange={(v) => sftp("host", v)} required spellCheck={false} />
            <NumberField label={t("offsite.port")} min={1} max={65535} value={d.sftp.port} onChange={(v) => sftp("port", v)} error={d.sftp.port === null ? t("form.required") : undefined} />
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
            {state.hostKey && (
              <div className={f.done}>
                <p>{t("offsite.host_key_read", { type: state.hostKey.type })}</p>
                <code>{state.hostKey.fingerprint}</code>
                <p className={f.hint}>{t("offsite.host_key_confirm")}</p>
                <div className={f.buttons}>
                  <button
                    type="button"
                    className={f.secondary}
                    onClick={() => {
                      if (state.hostKey) sftp("host_key_fingerprint", state.hostKey.fingerprint);
                      state.clearHostKey();
                    }}
                  >
                    {t("offsite.host_key_use")}
                  </button>
                </div>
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
        {state.msg && (
          <p className={state.msg.ok ? f.ok : f.error} role={state.msg.ok ? "status" : "alert"}>
            {state.msg.text}
          </p>
        )}
        {d.kind !== "none" && (
          <div className={f.buttons}>
            <button type="button" className={f.secondary} onClick={() => void state.test()} aria-busy={state.busy} disabled={state.busy || !ready(saved, d, true)}>
              {t("offsite.test")}
            </button>
          </div>
        )}
      </div>
    </section>
  );
}

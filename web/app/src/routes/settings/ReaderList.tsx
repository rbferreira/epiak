// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, del, get, patch, post } from "../../api/client";
import { SettingsFrame } from "../../components/SettingsFrame";
import { LoadFailed } from "../../components/LoadFailed";
import { formatTime, useTimeZone } from "../../components/Time";
import { ChoiceRow } from "../../forms/ChoiceRow";
import { Confirm } from "../../forms/Confirm";
import { Conflict } from "../../forms/Conflict";
import { DurationField, TextField } from "../../forms/fields";
import { SecretField } from "../../forms/SecretField";
import { useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import s from "../../forms/Forms.module.css";
import f from "../Form.module.css";
import h from "../Host.module.css";

export interface ReaderStatus {
  health: string;
  last_read_at: string | null;
  last_error: string;
}

export interface ReaderItem<S extends ReaderStatus = ReaderStatus> {
  name: string;
  url: string;
  url_has_credentials?: boolean;
  token_id?: string;
  has_secret: boolean;
  tls_fingerprint: string;
  interval_s: number;
  enabled: boolean;
  version: number;
  status?: S;
  secret?: string;
}

interface ReaderDraft {
  name: string;
  url: string;
  token_id?: string;
  has_secret: boolean;
  tls_fingerprint: string;
  interval_s: number;
  enabled: boolean;
  version: number;
  secret?: string;
}

function toDraft<S extends ReaderStatus>(c: ReaderItem<S>, withTokenId: boolean): ReaderDraft {
  return {
    name: c.name,
    url: c.url,
    ...(withTokenId ? { token_id: c.token_id ?? "" } : {}),
    has_secret: c.has_secret,
    tls_fingerprint: c.tls_fingerprint,
    interval_s: c.interval_s,
    enabled: c.enabled,
    version: c.version,
  };
}

export interface ReaderListProps<S extends ReaderStatus, TTest> {
  area: string;
  queryKey: string;
  apiPath: string;
  addTo: string;
  addLabel: string;
  emptyText: string;
  urlExample: string;
  tokenId?: { example: string };
  secretLabel: string;
  fingerprintHint: string;
  removeLabel: string;
  readStatus: (status: S, when: string) => string;
  renderFound: (found: TTest) => ReactNode;
}

// ReaderList is the shared settings list and inline edit/test/remove form for Proxmox VE clusters
// and Coolify instances: both manage a named external reader with a URL, secret, pinned TLS
// fingerprint, polling interval and enabled switch.
export function ReaderList<S extends ReaderStatus, TTest>(props: ReaderListProps<S, TTest>) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const list = useQuery({ queryKey: [props.queryKey], queryFn: () => get<ReaderItem<S>[]>(props.apiPath) });
  const [open, setOpen] = useState<string | null>(null);
  return (
    <SettingsFrame
      area={props.area}
      wide
      actions={
        <Link to={props.addTo} className={f.primary}>
          {props.addLabel}
        </Link>
      }
    >
      <LoadFailed query={list} />
      <ul className={`${h.list} ${h.stack}`}>
        {(list.data ?? []).map((c) => (
          <li key={c.name}>
            <strong className={h.mono}>{c.name}</strong>
            <span className={h.mono}>{c.url}</span>
            <span className={c.status?.health === "down" ? f.error : h.muted}>
              {c.status?.health === "down"
                ? t("clusters.failing", { error: c.status.last_error })
                : c.status?.last_read_at
                  ? props.readStatus(c.status, formatTime(c.status.last_read_at, i18n.language, tz))
                  : t("clusters.not_read")}
              {!c.enabled && ` · ${t("channels.disabled")}`}
            </span>
            {open !== c.name && (
              <button type="button" className={f.secondary} onClick={() => setOpen(c.name)}>
                {t("checkform.edit")}
              </button>
            )}
            {open === c.name && <ReaderForm item={c} config={props} onDone={() => setOpen(null)} />}
          </li>
        ))}
      </ul>
      {list.isSuccess && list.data.length === 0 && <p className={h.muted}>{props.emptyText}</p>}
    </SettingsFrame>
  );
}

function ReaderForm<S extends ReaderStatus, TTest>({
  item,
  config,
  onDone,
}: {
  item: ReaderItem<S>;
  config: ReaderListProps<S, TTest>;
  onDone: () => void;
}) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const withTokenId = config.tokenId !== undefined;
  const enc = encodeURIComponent(item.name);
  const form = useForm(
    toDraft(item, withTokenId),
    async () => toDraft(await get<ReaderItem<S>>(`${config.apiPath}/${enc}`), withTokenId),
    t("common.network_error"),
  );
  const leave = useUnsaved(form.dirty);
  const [found, setFound] = useState<TTest | null>(null);
  const [testing, setTesting] = useState(false);
  const testingRef = useRef(false);
  const [testError, setTestError] = useState<string | null>(null);
  const [removing, setRemoving] = useState(false);
  const [removeBusy, setRemoveBusy] = useState(false);
  const removeBusyRef = useRef(false);
  const [removeError, setRemoveError] = useState<string | null>(null);
  const d = form.draft;

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const ok = await form.submit(async (draft) => {
      const body: Record<string, unknown> = {
        url: draft.url.trim(),
        tls_fingerprint: draft.tls_fingerprint.trim(),
        interval_s: draft.interval_s,
        enabled: draft.enabled,
      };
      if (withTokenId) body.token_id = (draft.token_id ?? "").trim();
      if (draft.secret !== undefined) body.secret = draft.secret;
      return toDraft(await patch<ReaderItem<S>>(`${config.apiPath}/${enc}`, body, { ifMatch: draft.version }), withTokenId);
    });
    if (ok) {
      await qc.invalidateQueries({ queryKey: [config.queryKey] });
      onDone();
    }
  };
  const test = async () => {
    if (testingRef.current) return;
    testingRef.current = true;
    setTesting(true);
    setFound(null);
    setTestError(null);
    try {
      setFound(await post<TTest>(`${config.apiPath}/${enc}/test`));
    } catch (e) {
      setTestError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      testingRef.current = false;
      setTesting(false);
    }
  };
  const remove = async () => {
    if (removeBusyRef.current) return;
    removeBusyRef.current = true;
    setRemoveBusy(true);
    setRemoveError(null);
    try {
      await del(`${config.apiPath}/${enc}`, { ifMatch: d.version });
      await qc.invalidateQueries({ queryKey: [config.queryKey] });
      onDone();
    } catch (e) {
      setRemoveError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      removeBusyRef.current = false;
      setRemoveBusy(false);
    }
  };

  return (
    <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={t("clusters.edit", { name: item.name })}>
      {form.conflict && <Conflict mine={d} theirs={form.conflict} label={(k) => t("clusters.field_" + k)} onReload={form.takeTheirs} onOverwrite={form.keepMine} />}
      {item.url_has_credentials && (
        <p className={f.bad} role="alert">
          {t("clusters.url_credentials")}
        </p>
      )}
      <TextField label={t("clusters.field_url")} example={config.urlExample} value={d.url} onChange={(v) => form.set("url", v)} error={form.errors.url} spellCheck={false} />
      {config.tokenId && (
        <TextField label={t("clusters.field_token_id")} example={config.tokenId.example} value={d.token_id ?? ""} onChange={(v) => form.set("token_id", v)} error={form.errors.token_id} spellCheck={false} />
      )}
      <SecretField label={config.secretLabel} hasSecret={d.has_secret} value={d.secret} onChange={(v) => form.set("secret", v)} error={form.errors.secret} removable={false} />
      <TextField
        label={t("clusters.field_tls_fingerprint")}
        hint={config.fingerprintHint}
        value={d.tls_fingerprint}
        onChange={(v) => form.set("tls_fingerprint", v)}
        error={form.errors.tls_fingerprint}
        spellCheck={false}
      />
      <DurationField label={t("clusters.field_interval_s")} value={d.interval_s} onChange={(v) => form.set("interval_s", v)} error={form.errors.interval_s} />
      <ChoiceRow label={t("clusters.field_enabled")} hint={t("clusters.enabled_hint")} checked={d.enabled} onChange={(v) => form.set("enabled", v)} />
      {form.formError && (
        <p className={f.error} role="alert">
          {form.formError}
        </p>
      )}
      {testError && (
        <p className={f.bad} role="alert">
          {testError}
        </p>
      )}
      {found && config.renderFound(found)}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={form.saving} disabled={form.saving || !form.dirty}>
          {t("form.save")}
        </button>
        <button type="button" className={f.secondary} onClick={onDone}>
          {t("form.discard")}
        </button>
        <button type="button" className={f.secondary} onClick={() => void test()} aria-busy={testing} disabled={form.dirty || testing}>
          {t("clusters.test")}
        </button>
        <button type="button" className={`${f.secondary} ${s.danger}`} onClick={() => setRemoving(true)}>
          {config.removeLabel}
        </button>
      </div>
      <Confirm
        open={removing}
        title={t("clusters.remove_title", { name: item.name })}
        consequences={[t("clusters.remove_created"), t("clusters.remove_adopted"), t("clusters.remove_history")]}
        action={config.removeLabel}
        danger
        busy={removeBusy}
        error={removeError}
        onConfirm={() => void remove()}
        onCancel={() => {
          if (!removeBusyRef.current) setRemoving(false);
        }}
      />
      {leave}
    </form>
  );
}

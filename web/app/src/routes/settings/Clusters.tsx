// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, del, get, patch, post } from "../../api/client";
import { formatTime, useTimeZone } from "../../components/Time";
import { Confirm } from "../../forms/Confirm";
import { Conflict } from "../../forms/Conflict";
import { DurationField, TextField, Toggle } from "../../forms/fields";
import { SecretField } from "../../forms/SecretField";
import { useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import { SettingsFrame } from "../../components/SettingsFrame";
import f from "../Form.module.css";
import h from "../Host.module.css";
import s from "../../forms/Forms.module.css";
import { Found, type ClusterTest } from "../NewCluster";

interface Cluster {
  name: string;
  url: string;
  url_has_credentials?: boolean;
  token_id: string;
  has_secret: boolean;
  tls_fingerprint: string;
  interval_s: number;
  enabled: boolean;
  version: number;
  status?: { health: string; last_read_at: string | null; last_error: string; nodes: number; guests: number };
  secret?: string;
}

const toDraft = (c: Cluster): Cluster => ({
  name: c.name,
  url: c.url,
  token_id: c.token_id,
  has_secret: c.has_secret,
  tls_fingerprint: c.tls_fingerprint,
  interval_s: c.interval_s,
  enabled: c.enabled,
  version: c.version,
});

// Clusters are the Proxmox VE clusters Epiak reads (spec 005, spec 006 story 6): how each read
// goes, and its address, token and certificate changed, tested or removed.
export default function Clusters() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const list = useQuery({ queryKey: ["clusters"], queryFn: () => get<Cluster[]>("/proxmox/clusters") });
  const [open, setOpen] = useState<string | null>(null);
  return (
    <SettingsFrame
      area="clusters"
      actions={
        <Link to="/proxmox/new" className={f.primary}>
          {t("overview.add_cluster")}
        </Link>
      }
    >
      <ul className={h.list}>
        {(list.data ?? []).map((c) => (
          <li key={c.name}>
            <strong className={h.mono}>{c.name}</strong>
            <span className={h.mono}>{c.url}</span>
            <span className={c.status?.health === "down" ? f.error : h.muted}>
              {c.status?.health === "down"
                ? t("clusters.failing", { error: c.status.last_error })
                : c.status?.last_read_at
                  ? t("clusters.read", { when: formatTime(c.status.last_read_at, i18n.language, tz), nodes: c.status.nodes, guests: c.status.guests })
                  : t("clusters.not_read")}
              {!c.enabled && ` · ${t("channels.disabled")}`}
            </span>
            {open !== c.name && (
              <button type="button" className={f.secondary} onClick={() => setOpen(c.name)}>
                {t("checkform.edit")}
              </button>
            )}
            {open === c.name && <ClusterForm cluster={c} onDone={() => setOpen(null)} />}
          </li>
        ))}
      </ul>
      {list.isSuccess && list.data.length === 0 && <p className={h.muted}>{t("clusters.none")}</p>}
    </SettingsFrame>
  );
}

function ClusterForm({ cluster, onDone }: { cluster: Cluster; onDone: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const enc = encodeURIComponent(cluster.name);
  const form = useForm(toDraft(cluster), async () => toDraft(await get<Cluster>(`/proxmox/clusters/${enc}`)), t("common.network_error"));
  const leave = useUnsaved(form.dirty);
  const [found, setFound] = useState<ClusterTest | null>(null);
  const [testError, setTestError] = useState<string | null>(null);
  const [removing, setRemoving] = useState(false);
  const [removeError, setRemoveError] = useState<string | null>(null);
  const d = form.draft;

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const ok = await form.submit(async (draft) => {
      const body: Record<string, unknown> = { url: draft.url.trim(), token_id: draft.token_id.trim(), tls_fingerprint: draft.tls_fingerprint.trim(), interval_s: draft.interval_s, enabled: draft.enabled };
      if (draft.secret !== undefined) body.secret = draft.secret;
      return toDraft(await patch<Cluster>(`/proxmox/clusters/${enc}`, body, { ifMatch: draft.version }));
    });
    if (ok) {
      await qc.invalidateQueries({ queryKey: ["clusters"] });
      onDone();
    }
  };
  const test = async () => {
    setFound(null);
    setTestError(null);
    try {
      setFound(await post<ClusterTest>(`/proxmox/clusters/${enc}/test`));
    } catch (e) {
      setTestError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  const remove = async () => {
    try {
      await del(`/proxmox/clusters/${enc}`, { ifMatch: d.version });
      await qc.invalidateQueries({ queryKey: ["clusters"] });
      onDone();
    } catch (e) {
      setRemoveError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };

  return (
    <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={t("clusters.edit", { name: cluster.name })}>
      {form.conflict && <Conflict mine={d} theirs={form.conflict} label={(k) => t("clusters.field_" + k)} onReload={form.takeTheirs} onOverwrite={form.keepMine} />}
      {cluster.url_has_credentials && (
        <p className={f.bad} role="alert">
          {t("clusters.url_credentials")}
        </p>
      )}
      <TextField label={t("clusters.field_url")} example="https://192.0.2.10:8006" value={d.url} onChange={(v) => form.set("url", v)} error={form.errors.url} spellCheck={false} />
      <TextField label={t("clusters.field_token_id")} example="epiak@pve!monitor" value={d.token_id} onChange={(v) => form.set("token_id", v)} error={form.errors.token_id} spellCheck={false} />
      <SecretField label={t("clusters.field_secret")} hasSecret={d.has_secret} value={d.secret} onChange={(v) => form.set("secret", v)} error={form.errors.secret} />
      <TextField
        label={t("clusters.field_tls_fingerprint")}
        hint={t("clusters.fingerprint_hint")}
        value={d.tls_fingerprint}
        onChange={(v) => form.set("tls_fingerprint", v)}
        error={form.errors.tls_fingerprint}
        spellCheck={false}
      />
      <DurationField label={t("clusters.field_interval_s")} value={d.interval_s} onChange={(v) => form.set("interval_s", v)} error={form.errors.interval_s} />
      <div className={f.rows}>
        <Toggle label={t("clusters.field_enabled")} hint={t("clusters.enabled_hint")} checked={d.enabled} onChange={(v) => form.set("enabled", v)} />
      </div>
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
      {found && <Found found={found} />}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={form.saving} disabled={form.saving || !form.dirty}>
          {t("form.save")}
        </button>
        <button type="button" className={f.secondary} onClick={() => void test()} disabled={form.dirty}>
          {t("clusters.test")}
        </button>
        <button type="button" className={`${f.secondary} ${s.danger}`} onClick={() => setRemoving(true)}>
          {t("clusters.remove")}
        </button>
        <button type="button" className={f.secondary} onClick={onDone}>
          {t("common.cancel")}
        </button>
      </div>
      <Confirm
        open={removing}
        title={t("clusters.remove_title", { name: cluster.name })}
        consequences={[t("clusters.remove_created"), t("clusters.remove_adopted"), t("clusters.remove_history")]}
        action={t("clusters.remove")}
        danger
        error={removeError}
        onConfirm={() => void remove()}
        onCancel={() => setRemoving(false)}
      />
      {leave}
    </form>
  );
}

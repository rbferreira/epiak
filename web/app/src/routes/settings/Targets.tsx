// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, del, get, patch, post } from "../../api/client";
import { ChoiceRow, ChoiceRows } from "../../forms/ChoiceRow";
import { Confirm } from "../../forms/Confirm";
import { Conflict } from "../../forms/Conflict";
import { DurationField, NumberField, Select, TextField } from "../../forms/fields";
import { LabelsInput } from "../../forms/LabelsInput";
import { reservedForTargets } from "../../forms/labels";
import { SecretField } from "../../forms/SecretField";
import { useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import { SettingsFrame } from "../../components/SettingsFrame";
import { LoadFailed } from "../../components/LoadFailed";
import f from "../Form.module.css";
import h from "../Host.module.css";
import s from "../../forms/Forms.module.css";

export interface Target {
  name: string;
  url: string;
  interval_s: number;
  timeout_s: number;
  labels: Record<string, string>;
  series_limit: number | null;
  filter: { mode: "none" | "keep" | "drop"; patterns: string[] };
  auth: { kind: "none" | "basic" | "bearer"; username?: string; has_secret: boolean };
  tls: { skip_verify: boolean };
  enabled: boolean;
  host?: string;
  confirm_s: number;
  version: number;
  builtin?: boolean; // Epiak's own metrics: listed, not editable
  secret?: string;
}

type Raw = Omit<Target, "filter" | "auth" | "labels"> & {
  labels: Record<string, string> | null;
  filter: { mode: string; patterns: string[] | null };
  auth: { kind: string; username?: string; has_secret: boolean };
};

// toTarget reads a target as the API answers it: an unset filter or authentication comes empty
// ("" and null), as the built-in target's does.
export function toTarget(r: Raw): Target {
  return {
    ...r,
    labels: r.labels ?? {},
    filter: { mode: (r.filter?.mode || "none") as Target["filter"]["mode"], patterns: r.filter?.patterns ?? [] },
    auth: { ...r.auth, kind: (r.auth?.kind || "none") as Target["auth"]["kind"] },
  };
}

export const blankTarget = (): Target => ({
  name: "",
  url: "http://",
  interval_s: 30,
  timeout_s: 10,
  labels: {},
  series_limit: null,
  filter: { mode: "none", patterns: [] },
  auth: { kind: "none", has_secret: false },
  tls: { skip_verify: false },
  enabled: true,
  confirm_s: 60,
  version: 0,
});

// targetBody is what is sent: the secret only when typed (Principle VI; the server keeps the stored
// one when none is sent, and a secret that authentication needs cannot be removed), the filter's patterns
// without blank lines.
export function targetBody(d: Target, creating: boolean): Record<string, unknown> {
  const out: Record<string, unknown> = {
    url: d.url.trim(),
    interval_s: d.interval_s,
    timeout_s: d.timeout_s,
    labels: Object.fromEntries(Object.entries(d.labels).filter(([k]) => k.trim() !== "")),
    series_limit: d.series_limit,
    filter: { mode: d.filter.mode, patterns: d.filter.patterns.map((p) => p.trim()).filter(Boolean) },
    auth: { kind: d.auth.kind, username: d.auth.username ?? "", ...(d.secret ? { secret: d.secret } : {}) },
    tls: { skip_verify: d.tls.skip_verify },
    enabled: d.enabled,
    host: d.host ?? "",
    confirm_s: d.confirm_s,
  };
  if (creating) out.name = d.name.trim();
  return out;
}

// Targets are the exporters Epiak scrapes (spec 001, spec 006 story 6): added, changed, removed.
export default function Targets() {
  const { t } = useTranslation();
  const list = useQuery({ queryKey: ["targets"], queryFn: async () => (await get<Raw[]>("/targets")).map(toTarget) });
  const [editing, setEditing] = useState<{ target: Target; creating: boolean } | null>(null);
  return (
    <SettingsFrame
      area="targets"
      wide
      actions={
        <button type="button" className={editing !== null ? f.secondary : f.primary} disabled={editing !== null} onClick={() => setEditing({ target: blankTarget(), creating: true })}>
          {t("targets.add")}
        </button>
      }
    >
      {editing?.creating && <TargetForm initial={editing.target} creating onDone={() => setEditing(null)} />}
      <LoadFailed query={list} />
      <ul className={`${h.list} ${h.stack}`}>
        {(list.data ?? []).map((x) => (
          <li key={x.name}>
            <strong className={h.mono}>{x.name}</strong>
            <span className={h.mono}>{x.url}</span>
            <span className={h.muted}>
              {x.builtin ? t("targets.builtin") : x.host ? t("targets.of_host", { host: x.host }) : t("targets.standalone")}
              {!x.enabled && ` · ${t("channels.disabled")}`}
            </span>
            {!x.builtin && !(editing && !editing.creating && editing.target.name === x.name) && (
              <button type="button" className={f.secondary} disabled={editing !== null} onClick={() => setEditing({ target: x, creating: false })}>
                {t("checkform.edit")}
              </button>
            )}
            {editing && !editing.creating && editing.target.name === x.name && <TargetForm key={x.name} initial={x} creating={false} onDone={() => setEditing(null)} />}
          </li>
        ))}
      </ul>
      {list.isSuccess && list.data.length === 0 && <p className={h.muted}>{t("targets.none")}</p>}
    </SettingsFrame>
  );
}

function TargetForm({ initial, creating, onDone }: { initial: Target; creating: boolean; onDone: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const id = useId();
  const enc = encodeURIComponent(initial.name);
  const form = useForm(initial, async () => toTarget(await get<Raw>(`/targets/${enc}`)), t("common.network_error"));
  const leave = useUnsaved(form.dirty);
  const hosts = useQuery({ queryKey: ["hosts", "names"], queryFn: () => get<{ name: string }[]>("/hosts") });
  const [removing, setRemoving] = useState(false);
  const [removeError, setRemoveError] = useState<string | null>(null);
  const d = form.draft;
  const e = form.errors;

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const ok = await form.submit((draft) =>
      (creating ? post<Raw>("/targets", targetBody(draft, true)) : patch<Raw>(`/targets/${enc}`, targetBody(draft, false), { ifMatch: draft.version })).then(toTarget),
    );
    if (ok) {
      await qc.invalidateQueries({ queryKey: ["targets"] });
      onDone();
    }
  };
  const remove = async () => {
    try {
      await del(`/targets/${enc}`, { ifMatch: d.version });
      await qc.invalidateQueries({ queryKey: ["targets"] });
      onDone();
    } catch (err) {
      setRemoveError(err instanceof ApiError ? err.message : t("common.network_error"));
    }
  };

  return (
    <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={creating ? t("targets.add") : t("targets.edit", { name: initial.name })}>
      <h2>{creating ? t("targets.add") : t("targets.edit", { name: initial.name })}</h2>
      {form.conflict && <Conflict mine={d} theirs={form.conflict} label={(k) => t("targets.field_" + k)} onReload={form.takeTheirs} onOverwrite={form.keepMine} />}
      {creating && <TextField label={t("targets.field_name")} hint={t("checkform.name_hint")} value={d.name} onChange={(v) => form.set("name", v)} error={e.name} required spellCheck={false} />}
      <TextField label={t("targets.field_url")} example="http://192.0.2.10:9100/metrics" value={d.url} onChange={(v) => form.set("url", v)} error={e.url} spellCheck={false} />
      <div className={f.field}>
        <label htmlFor={id + "-host"}>{t("targets.field_host")}</label>
        <input id={id + "-host"} list={id + "-hosts"} value={d.host ?? ""} onChange={(ev) => form.set("host", ev.target.value)} />
        <datalist id={id + "-hosts"}>
          {(hosts.data ?? []).map((x) => (
            <option key={x.name} value={x.name} />
          ))}
        </datalist>
        <p className={f.hint}>{t("targets.host_hint")}</p>
        {e.host && <p className={s.fieldError} role="alert">{e.host}</p>}
      </div>
      <LabelsInput label={t("targets.field_labels")} hint={t("targets.labels_hint")} value={d.labels} onChange={(v) => form.set("labels", v)} error={e.labels} reserved={reservedForTargets} />
      <Select
        label={t("targets.field_filter")}
        hint={t("targets.filter_hint")}
        value={d.filter.mode}
        onChange={(v) => form.set("filter", { ...d.filter, mode: v as Target["filter"]["mode"] })}
        error={e.filter}
        options={["none", "keep", "drop"].map((m) => ({ value: m, label: t("targets.filter_" + m) }))}
      />
      {d.filter.mode !== "none" && (
        <div className={f.field}>
          <label htmlFor={id + "-patterns"}>{t("targets.patterns")}</label>
          <textarea id={id + "-patterns"} value={d.filter.patterns.join("\n")} onChange={(ev) => form.set("filter", { ...d.filter, patterns: ev.target.value.split("\n") })} spellCheck={false} />
          <p className={f.hint}>{t("targets.patterns_hint")}</p>
        </div>
      )}
      <Select
        label={t("checkform.auth")}
        value={d.auth.kind}
        onChange={(v) => form.set("auth", { ...d.auth, kind: v as Target["auth"]["kind"] })}
        error={e.auth}
        options={["none", "basic", "bearer"].map((a) => ({ value: a, label: t("checkform.auth_" + a) }))}
      />
      {d.auth.kind === "basic" && <TextField label={t("checkform.auth_username")} value={d.auth.username ?? ""} onChange={(v) => form.set("auth", { ...d.auth, username: v })} autoComplete="off" />}
      {d.auth.kind !== "none" && (
        <SecretField label={d.auth.kind === "basic" ? t("checkform.auth_password") : t("checkform.auth_token")} hasSecret={d.auth.has_secret} value={d.secret} onChange={(v) => form.set("secret", v)} error={e["auth.secret"]} removable={false} />
      )}
      <DurationField label={t("checkform.interval")} value={d.interval_s} onChange={(v) => form.set("interval_s", v)} error={e.interval_s} />
      <DurationField label={t("checkform.timeout")} value={d.timeout_s} onChange={(v) => form.set("timeout_s", v)} error={e.timeout_s} />
      <DurationField label={t("checkform.confirm")} hint={t("targets.confirm_hint")} value={d.confirm_s} onChange={(v) => form.set("confirm_s", v)} error={e.confirm_s} />
      <NumberField label={t("targets.field_series_limit")} hint={t("targets.series_limit_hint")} value={d.series_limit} min={1} onChange={(v) => form.set("series_limit", v)} error={e.series_limit} />
      <ChoiceRows>
        <ChoiceRow label={t("targets.skip_verify")} hint={t("targets.skip_verify_hint")} checked={d.tls.skip_verify} onChange={(v) => form.set("tls", { ...d.tls, skip_verify: v })} />
        <ChoiceRow label={t("checkform.enabled")} hint={t("targets.enabled_hint")} checked={d.enabled} onChange={(v) => form.set("enabled", v)} />
      </ChoiceRows>
      {form.formError && (
        <p className={f.error} role="alert">
          {form.formError}
        </p>
      )}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={form.saving} disabled={form.saving || (!creating && !form.dirty)}>
          {creating ? t("targets.create") : t("form.save")}
        </button>
        <button type="button" className={f.secondary} onClick={onDone}>
          {creating ? t("common.cancel") : t("form.discard")}
        </button>
        {!creating && (
          <button type="button" className={`${f.secondary} ${s.danger}`} onClick={() => setRemoving(true)}>
            {t("targets.remove")}
          </button>
        )}
      </div>
      <Confirm
        open={removing}
        title={t("targets.remove_title", { name: initial.name })}
        consequences={[t("targets.remove_stops"), t("targets.remove_history")]}
        action={t("targets.remove")}
        danger
        error={removeError}
        onConfirm={() => void remove()}
        onCancel={() => setRemoving(false)}
      />
      {leave}
    </form>
  );
}

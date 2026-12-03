// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ChangeEvent, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, del, get, patch, post, upload } from "../../api/client";
import { Empty } from "../../components/Empty";
import { formatTime, useTimeZone } from "../../components/Time";
import { ChoiceRow, ChoiceRows } from "../../forms/ChoiceRow";
import { Confirm } from "../../forms/Confirm";
import { Conflict } from "../../forms/Conflict";
import { NumberField, TextField } from "../../forms/fields";
import { SecretField } from "../../forms/SecretField";
import { useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import { SettingsFrame } from "../../components/SettingsFrame";
import f from "../Form.module.css";
import h from "../Host.module.css";
import s from "../../forms/Forms.module.css";

interface SettingView {
  key: string;
  type: "string" | "secret" | "url" | "fingerprint" | "int" | "bool";
  label: string;
  required: boolean;
  value?: string | number | boolean;
  has_value: boolean;
}

interface Limits {
  memory_mib: number;
  timeout_s: number;
  interval_s: number;
  http_cap_mib: number;
}

interface Plugin {
  name: string;
  version: string; // the module's own version
  title: string;
  official: boolean;
  disclaimer_required: boolean;
  acknowledged_unofficial: boolean;
  source: "upload" | "folder";
  module_sha256: string;
  settings: SettingView[];
  hosts: { host: string; approved: boolean }[];
  credentials: string[];
  approved_hosts: string[];
  limits: Limits;
  active: boolean;
  version_etag: number;
  status?: { health: string; last_read_at: string | null; last_error: string; objects: number };
}

interface Refused {
  file: string;
  code: string;
  reason: string;
}

interface PluginTest {
  ok: boolean;
  error?: { code: string; message: string };
  used_discover: boolean;
  duration_ms: number;
  objects: { id: string; kind: string; name: string; state: string; parent?: string }[];
  objects_total: number;
}

// Draft is what the form edits. Values are text until they are sent; a secret is only what was typed.
interface Draft {
  version: number; // the stored version, for the conflict check
  values: Record<string, string | boolean>;
  secrets: Record<string, string | undefined>;
  approved: string[];
  limits: Limits;
  active: boolean;
  acknowledged: boolean;
}

const toDraft = (p: Plugin): Draft => ({
  version: p.version_etag,
  values: Object.fromEntries(
    p.settings.filter((x) => x.type !== "secret").map((x) => [x.key, x.type === "bool" ? x.value === true : x.value === undefined ? "" : String(x.value)]),
  ),
  secrets: {},
  approved: p.approved_hosts,
  limits: p.limits,
  active: p.active,
  acknowledged: p.acknowledged_unofficial,
});

// Plugins lists the discovery plugins (spec 067, ADR-0017): upload a module or place it in the
// plugins folder, see what it asks for, give it its settings, approve the hosts it will reach, test
// it, switch it on. Only an administrator does any of it.
export default function Plugins() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const qc = useQueryClient();
  const list = useQuery({ queryKey: ["plugins"], queryFn: () => get<{ plugins: Plugin[]; refused: Refused[] }>("/plugins") });
  const [open, setOpen] = useState<string | null>(null);
  const [installing, setInstalling] = useState(false);
  const [rescanError, setRescanError] = useState<string | null>(null);

  const rescan = async () => {
    setRescanError(null);
    try {
      await post("/plugins/rescan");
      await qc.invalidateQueries({ queryKey: ["plugins"] });
    } catch (e) {
      setRescanError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };

  return (
    <SettingsFrame
      area="plugins"
      actions={
        <>
          <button type="button" className={f.secondary} onClick={() => void rescan()}>
            {t("plugins.rescan")}
          </button>
          <button type="button" className={f.primary} onClick={() => setInstalling(true)}>
            {t("plugins.upload")}
          </button>
        </>
      }
    >
      {rescanError && (
        <p className={f.error} role="alert">
          {rescanError}
        </p>
      )}
      {installing && (
        <InstallForm
          onDone={async (name) => {
            setInstalling(false);
            await qc.invalidateQueries({ queryKey: ["plugins"] });
            if (name) setOpen(name);
          }}
        />
      )}
      {list.isSuccess && list.data.plugins.length === 0 ? (
        <Empty>{t("plugins.none")}</Empty>
      ) : (
        <ul className={h.list}>
          {(list.data?.plugins ?? []).map((p) => (
            <li key={p.name}>
              <strong className={h.mono}>{p.name}</strong>
              <span className={h.mono}>{p.version}</span>
              <span className={p.status?.health === "down" ? f.error : h.muted}>
                {p.official ? t("plugins.official") : t("plugins.unofficial")}
                {" · "}
                {!p.active
                  ? t("plugins.inactive")
                  : p.status?.health === "down"
                    ? t("plugins.failing", { error: p.status.last_error })
                    : p.status?.last_read_at
                      ? t("plugins.read", { when: formatTime(p.status.last_read_at, i18n.language, tz), count: p.status.objects })
                      : t("plugins.not_read")}
              </span>
              {open !== p.name && (
                <button type="button" className={f.secondary} onClick={() => setOpen(p.name)}>
                  {t("checkform.edit")}
                </button>
              )}
              {open === p.name && <PluginForm plugin={p} onDone={() => setOpen(null)} />}
            </li>
          ))}
        </ul>
      )}
      {(list.data?.refused ?? []).length > 0 && (
        <section className={f.box} aria-label={t("plugins.refused_title")}>
          <h2>{t("plugins.refused_title")}</h2>
          <ul className={h.list}>
            {(list.data?.refused ?? []).map((r) => (
              <li key={r.file}>
                <strong className={h.mono}>{r.file}</strong>
                <span className={f.error}>{r.reason}</span>
              </li>
            ))}
          </ul>
        </section>
      )}
    </SettingsFrame>
  );
}

// InstallForm uploads a module, and its signature when there is one.
function InstallForm({ onDone }: { onDone: (name?: string) => void | Promise<void> }) {
  const { t } = useTranslation();
  const [module, setModule] = useState<File | null>(null);
  const [signature, setSignature] = useState<File | null>(null);
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const pick = (set: (f: File | null) => void) => (e: ChangeEvent<HTMLInputElement>) => set(e.target.files?.[0] ?? null);

  const submit = async (ev: FormEvent) => {
    ev.preventDefault();
    if (!module) return;
    setBusy(true);
    setError(null);
    try {
      const q = new URLSearchParams();
      if (name.trim()) q.set("name", name.trim());
      if (signature) q.set("signature", (await signature.text()).trim());
      const created = await upload<Plugin>(`/plugins${q.size > 0 ? "?" + q.toString() : ""}`, module, "application/wasm");
      await onDone(created.name);
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <form className={`${f.form} ${f.box}`} onSubmit={(e) => void submit(e)} aria-label={t("plugins.upload")}>
      <p className={h.muted}>{t("plugins.upload_hint")}</p>
      <div className={f.field}>
        <label htmlFor="plugin-module">{t("plugins.field_module")}</label>
        <input id="plugin-module" type="file" accept=".wasm,application/wasm" onChange={pick(setModule)} />
      </div>
      <div className={f.field}>
        <label htmlFor="plugin-signature">{t("plugins.field_signature")}</label>
        <input id="plugin-signature" type="file" accept=".sig,text/plain" onChange={pick(setSignature)} />
        <span className={h.muted}>{t("plugins.signature_hint")}</span>
      </div>
      <TextField label={t("plugins.field_name")} hint={t("plugins.name_hint")} value={name} onChange={setName} spellCheck={false} />
      {error && (
        <p className={f.error} role="alert">
          {error}
        </p>
      )}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={busy} disabled={busy || !module}>
          {t("plugins.install")}
        </button>
        <button type="button" className={f.secondary} onClick={() => void onDone()}>
          {t("common.cancel")}
        </button>
      </div>
    </form>
  );
}

function PluginForm({ plugin, onDone }: { plugin: Plugin; onDone: () => void }) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const tz = useTimeZone();
  const enc = encodeURIComponent(plugin.name);
  const form = useForm(toDraft(plugin), async () => toDraft(await get<Plugin>(`/plugins/${enc}`)), t("common.network_error"));
  const leave = useUnsaved(form.dirty);
  const [found, setFound] = useState<PluginTest | null>(null);
  const [testError, setTestError] = useState<string | null>(null);
  const [testing, setTesting] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [removeError, setRemoveError] = useState<string | null>(null);
  const d = form.draft;

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const ok = await form.submit(async (draft) => {
      const settings: Record<string, unknown> = {};
      for (const def of plugin.settings) {
        if (def.type === "secret") {
          const typed = draft.secrets[def.key];
          if (typed) settings[def.key] = typed;
        } else {
          const v = draft.values[def.key];
          settings[def.key] = def.type === "int" && typeof v === "string" && v.trim() !== "" ? Number(v) : v;
        }
      }
      const body: Record<string, unknown> = {
        settings,
        approved_hosts: draft.approved,
        memory_mib: draft.limits.memory_mib,
        timeout_s: draft.limits.timeout_s,
        interval_s: draft.limits.interval_s,
        http_cap_mib: draft.limits.http_cap_mib,
        active: draft.active,
      };
      if (draft.acknowledged) body.acknowledge_unofficial = true;
      return toDraft(await patch<Plugin>(`/plugins/${enc}`, body, { ifMatch: draft.version }));
    });
    if (ok) {
      await qc.invalidateQueries({ queryKey: ["plugins"] });
      onDone();
    }
  };
  const test = async () => {
    setFound(null);
    setTestError(null);
    setTesting(true);
    try {
      setFound(await post<PluginTest>(`/plugins/${enc}/test`));
    } catch (e) {
      setTestError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setTesting(false);
    }
  };
  const remove = async () => {
    try {
      await del(`/plugins/${enc}`, { ifMatch: d.version });
      await qc.invalidateQueries({ queryKey: ["plugins"] });
      onDone();
    } catch (e) {
      setRemoveError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  const setLimit = (k: keyof Limits, v: number | null) => form.set("limits", { ...d.limits, [k]: v ?? 0 });
  const toggleHost = (host: string, on: boolean) => form.set("approved", on ? [...new Set([...d.approved, host])] : d.approved.filter((x) => x !== host));

  return (
    <form className={`${f.form} ${f.box}`} onSubmit={(e) => void save(e)} aria-label={t("plugins.edit", { name: plugin.name })}>
      {form.conflict && <Conflict mine={d} theirs={form.conflict} label={(k) => t("plugins.field_" + k)} onReload={form.takeTheirs} onOverwrite={form.keepMine} />}
      <p>{plugin.title}</p>
      {plugin.disclaimer_required && (
        <div role="note" className={f.box}>
          <strong>{t("plugins.disclaimer_title")}</strong>
          <p>{t("plugins.disclaimer")}</p>
          <p className={h.muted}>{t("plugins.disclaimer_source", { sha: plugin.module_sha256.slice(0, 12) })}</p>
          <ChoiceRow label={t("plugins.acknowledge")} checked={d.acknowledged} onChange={(v) => form.set("acknowledged", v || plugin.acknowledged_unofficial)} />
        </div>
      )}
      <section aria-label={t("plugins.asks_title")}>
        <h3>{t("plugins.asks_title")}</h3>
        {plugin.hosts.length === 0 ? <p className={h.muted}>{t("plugins.asks_no_hosts")}</p> : <p className={h.muted}>{t("plugins.asks_hosts")}</p>}
        <ChoiceRows>
          {plugin.hosts.map((x) => (
            <ChoiceRow key={x.host} label={t("plugins.approve_host", { host: x.host })} checked={d.approved.includes(x.host)} onChange={(v) => toggleHost(x.host, v)} />
          ))}
        </ChoiceRows>
        {plugin.credentials.length > 0 && <p className={h.muted}>{t("plugins.asks_credentials", { list: plugin.credentials.join(", ") })}</p>}
        {form.errors.approved_hosts && <p className={f.error}>{form.errors.approved_hosts}</p>}
      </section>
      {plugin.settings.map((def) => {
        const error = form.errors[(def.type === "secret" ? "secrets." : "settings.") + def.key];
        const label = def.required ? def.label : `${def.label} ${t("plugins.optional")}`;
        if (def.type === "secret") {
          return (
            <SecretField
              key={def.key}
              label={label}
              hasSecret={def.has_value}
              value={d.secrets[def.key]}
              onChange={(v) => form.set("secrets", { ...d.secrets, [def.key]: v })}
              removable={false}
              error={error}
            />
          );
        }
        if (def.type === "bool") {
          return <ChoiceRow key={def.key} label={label} checked={d.values[def.key] === true} onChange={(v) => form.set("values", { ...d.values, [def.key]: v })} />;
        }
        return (
          <TextField
            key={def.key}
            label={label}
            value={String(d.values[def.key] ?? "")}
            onChange={(v) => form.set("values", { ...d.values, [def.key]: v })}
            error={error}
            spellCheck={false}
            inputMode={def.type === "int" ? "numeric" : undefined}
          />
        );
      })}
      <details>
        <summary>{t("plugins.limits_title")}</summary>
        <NumberField label={t("plugins.field_memory_mib")} unit="MiB" min={16} max={256} value={d.limits.memory_mib} onChange={(v) => setLimit("memory_mib", v)} error={form.errors.memory_mib} />
        <NumberField label={t("plugins.field_timeout_s")} unit="s" min={1} max={300} value={d.limits.timeout_s} onChange={(v) => setLimit("timeout_s", v)} error={form.errors.timeout_s} />
        <NumberField label={t("plugins.field_interval_s")} unit="s" min={30} max={3600} value={d.limits.interval_s} onChange={(v) => setLimit("interval_s", v)} error={form.errors.interval_s} />
        <NumberField label={t("plugins.field_http_cap_mib")} unit="MiB" min={1} max={16} value={d.limits.http_cap_mib} onChange={(v) => setLimit("http_cap_mib", v)} error={form.errors.http_cap_mib} />
      </details>
      <ChoiceRow label={t("plugins.field_active")} hint={t("plugins.active_hint")} checked={d.active} onChange={(v) => form.set("active", v)} />
      {plugin.status?.health === "down" && plugin.status.last_error && (
        <p className={f.error} role="alert">
          {t("plugins.failing", { error: plugin.status.last_error })}
          {plugin.status.last_read_at && ` · ${formatTime(plugin.status.last_read_at, i18n.language, tz)}`}
        </p>
      )}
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
        <button type="button" className={f.secondary} onClick={onDone}>
          {t("form.discard")}
        </button>
        <button type="button" className={f.secondary} onClick={() => void test()} disabled={form.dirty || testing}>
          {t("plugins.test")}
        </button>
        <button type="button" className={`${f.secondary} ${s.danger}`} onClick={() => setRemoving(true)}>
          {t("plugins.remove")}
        </button>
      </div>
      <Confirm
        open={removing}
        title={t("plugins.remove_title", { name: plugin.name })}
        consequences={[t("plugins.remove_created"), t("plugins.remove_adopted"), t("plugins.remove_module")]}
        action={t("plugins.remove")}
        danger
        error={removeError}
        onConfirm={() => void remove()}
        onCancel={() => setRemoving(false)}
      />
      {leave}
    </form>
  );
}

// Found shows what a test returned: the objects the plugin found, or why it did not work.
function Found({ found }: { found: PluginTest }) {
  const { t } = useTranslation();
  if (!found.ok && found.error) {
    return (
      <p className={f.bad} role="alert">
        {t(`plugins.error.${found.error.code}`, { defaultValue: found.error.message, code: found.error.code })}
      </p>
    );
  }
  return (
    <div role="status">
      <p>{t("plugins.found", { count: found.objects_total })}</p>
      {found.used_discover && <p className={h.muted}>{t("plugins.used_discover")}</p>}
      {found.objects.length > 0 && (
        <table>
          <thead>
            <tr>
              <th>{t("plugins.col_name")}</th>
              <th>{t("plugins.col_kind")}</th>
              <th>{t("plugins.col_state")}</th>
              <th>{t("plugins.col_parent")}</th>
            </tr>
          </thead>
          <tbody>
            {found.objects.slice(0, 20).map((o) => (
              <tr key={o.id}>
                <td className={h.mono}>{o.name}</td>
                <td>{o.kind}</td>
                <td>{o.state}</td>
                <td className={h.mono}>{o.parent ?? ""}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}

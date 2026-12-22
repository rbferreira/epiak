// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Fragment, useEffect, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router";
import { ApiError, del, get, patch, post, upload } from "../../api/client";
import { Empty } from "../../components/Empty";
import { Mark } from "../../components/Mark";
import { formatTime, useTimeZone } from "../../components/Time";
import { When } from "../../components/When";
import { ChoiceRow, ChoiceRows } from "../../forms/ChoiceRow";
import { Confirm } from "../../forms/Confirm";
import { Conflict } from "../../forms/Conflict";
import { FileField, NumberField, TextField } from "../../forms/fields";
import { SecretField } from "../../forms/SecretField";
import { useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import { SettingsFrame } from "../../components/SettingsFrame";
import { LoadFailed } from "../../components/LoadFailed";
import f from "../Form.module.css";
import h from "../Host.module.css";
import s from "../../forms/Forms.module.css";
import { RowMenu, type MenuItem } from "./ListParts";
import c from "./Lists.module.css";
import { anchorOf, menuOf, rowAction, stateOf } from "./pluginsModel";

interface SettingView {
  key: string;
  type: "string" | "secret" | "url" | "fingerprint" | "int" | "bool";
  label: string;
  required: boolean;
  value?: string | number | boolean;
  has_value: boolean;
}

interface Limits {
  memory_mib: number | null; // null while the field is empty
  timeout_s: number | null;
  interval_s: number | null;
  http_cap_mib: number | null;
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
  provides?: "agent"; // the agent plugin: it answers questions and reads no hosts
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
// it, switch it on. Only an administrator does any of it. Each installed plugin is a row of the house
// list, with Turn off and Remove at hand (spec 107).
export default function Plugins() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const list = useQuery({ queryKey: ["plugins"], queryFn: () => get<{ plugins: Plugin[]; refused: Refused[] }>("/plugins") });
  const [open, setOpen] = useState<string | null>(null);
  const [installing, setInstalling] = useState(false);
  const [rescanError, setRescanError] = useState<string | null>(null);
  const [menu, setMenu] = useState<string | null>(null);
  const [removing, setRemoving] = useState<Plugin | null>(null);
  const [removeError, setRemoveError] = useState<string | null>(null);
  const [rowError, setRowError] = useState<string | null>(null);
  // A card of the Settings index goes to a plugin's row: scroll to it once the list is there.
  const hash = useLocation().hash;
  useEffect(() => {
    if (list.isSuccess && hash) document.getElementById(hash.slice(1))?.scrollIntoView({ block: "center" });
  }, [list.isSuccess, hash]);

  // Turn on or off from the row: only the switch changes, what it was given stays.
  const setActive = async (p: Plugin, on: boolean) => {
    setRowError(null);
    try {
      await patch(`/plugins/${encodeURIComponent(p.name)}`, { active: on }, { ifMatch: p.version_etag });
      await qc.invalidateQueries({ queryKey: ["plugins"] });
    } catch (e) {
      setRowError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  const remove = async () => {
    if (!removing) return;
    try {
      await del(`/plugins/${encodeURIComponent(removing.name)}`, { ifMatch: removing.version_etag });
      await qc.invalidateQueries({ queryKey: ["plugins"] });
      setRemoving(null);
      setRemoveError(null);
    } catch (e) {
      setRemoveError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };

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
      wide
      actions={
        <>
          <button type="button" className={f.secondary} onClick={() => void rescan()}>
            {t("plugins.rescan")}
          </button>
          <button type="button" className={installing ? f.secondary : f.primary} onClick={() => setInstalling(true)}>
            {t("plugins.install_open")}
          </button>
        </>
      }
    >
      <LoadFailed query={list} />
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
      {rowError && (
        <p className={f.error} role="alert">
          {rowError}
        </p>
      )}
      {list.isSuccess && list.data.plugins.length === 0 ? (
        <Empty
          action={
            <button type="button" className={installing ? f.secondary : f.primary} onClick={() => setInstalling(true)}>
              {t("plugins.install_open")}
            </button>
          }
        >
          {t("plugins.none")}
        </Empty>
      ) : (
        <div className={c.wrap}>
          <table className={c.table} aria-label={t("plugins.list")}>
            <colgroup>
              <col />
              <col style={{ width: 200 }} />
            </colgroup>
            <tbody>
              {(list.data?.plugins ?? []).map((p) => {
                const state = stateOf(p);
                const items: MenuItem[] = menuOf(p).map((a) =>
                  a === "turn_off"
                    ? { label: t("plugins.turn_off"), onClick: () => void setActive(p, false) }
                    : { label: t("plugins.menu_remove"), danger: true, onClick: () => setRemoving(p) },
                );
                return (
                  <Fragment key={p.name}>
                    <tr className={c.row} data-plugin={p.name} id={anchorOf(p.name)}>
                      <td className={c.cellMain}>
                        <span className={c.line1}>
                          <span className={c.name}>{p.name}</span>
                          <Mark tone={state === "on" ? "up" : state === "failing" ? "high" : "plain"} dot={state !== "off"}>
                            {t("plugins.state_" + state)}
                          </Mark>
                        </span>
                        <span className={c.meta}>
                          <span>{p.version}</span>
                          <span>{p.official ? t("plugins.maker_official") : t("plugins.maker_other")}</span>
                          {p.provides === "agent" ? (
                            <span>{t("plugins.agent_row")}</span>
                          ) : (
                            <>
                              {p.active && <span>{t("plugins.objects", { count: p.status?.objects ?? 0 })}</span>}
                              <span>
                                {p.status?.last_read_at ? (
                                  <>
                                    {t("plugins.last_read")} <When at={p.status.last_read_at} inline align="left" />
                                  </>
                                ) : (
                                  t("plugins.not_read")
                                )}
                              </span>
                            </>
                          )}
                        </span>
                        {state === "failing" && p.status?.last_error && (
                          <span className={`${c.sub} ${f.error}`} title={p.status.last_error}>
                            {t("plugins.failing", { error: p.status.last_error })}
                          </span>
                        )}
                      </td>
                      <td className={c.cellActions}>
                        <span className={c.actions}>
                          {open !== p.name && (
                            <button type="button" className={f.secondary} onClick={() => (rowAction(p) === "turn_on" ? void setActive(p, true) : setOpen(p.name))}>
                              {rowAction(p) === "turn_on" ? t("plugins.turn_on") : t("plugins.open")}
                            </button>
                          )}
                          <RowMenu name={p.name} items={items} open={menu === p.name} onOpen={(o) => setMenu(o ? p.name : null)} />
                        </span>
                      </td>
                    </tr>
                    {open === p.name && (
                      <tr>
                        <td colSpan={2}>
                          <PluginForm plugin={p} onDone={() => setOpen(null)} />
                        </td>
                      </tr>
                    )}
                  </Fragment>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      <Confirm
        open={removing !== null}
        title={t("plugins.remove_title", { name: removing?.name })}
        consequences={[t("plugins.remove_created"), t("plugins.remove_adopted"), t("plugins.remove_settings"), t("plugins.remove_module")]}
        action={t("plugins.remove")}
        danger
        error={removeError}
        onConfirm={() => void remove()}
        onCancel={() => {
          setRemoving(null);
          setRemoveError(null);
        }}
      />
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
      <FileField id="plugin-module" label={t("plugins.field_module")} accept=".wasm,application/wasm" fileName={module?.name ?? null} onChange={setModule} />
      <FileField
        id="plugin-signature"
        label={t("plugins.field_signature")}
        hint={t("plugins.signature_hint")}
        accept=".sig,text/plain"
        fileName={signature?.name ?? null}
        onChange={setSignature}
      />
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
  const setLimit = (k: keyof Limits, v: number | null) => form.set("limits", { ...d.limits, [k]: v });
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
        <NumberField label={t("plugins.field_memory_mib")} unit="MiB" min={16} max={256} value={d.limits.memory_mib} onChange={(v) => setLimit("memory_mib", v)} error={form.errors.memory_mib ?? (d.limits.memory_mib === null ? t("form.required") : undefined)} />
        <NumberField label={t("plugins.field_timeout_s")} unit="s" min={1} max={300} value={d.limits.timeout_s} onChange={(v) => setLimit("timeout_s", v)} error={form.errors.timeout_s ?? (d.limits.timeout_s === null ? t("form.required") : undefined)} />
        <NumberField label={t("plugins.field_interval_s")} unit="s" min={30} max={3600} value={d.limits.interval_s} onChange={(v) => setLimit("interval_s", v)} error={form.errors.interval_s ?? (d.limits.interval_s === null ? t("form.required") : undefined)} />
        <NumberField label={t("plugins.field_http_cap_mib")} unit="MiB" min={1} max={16} value={d.limits.http_cap_mib} onChange={(v) => setLimit("http_cap_mib", v)} error={form.errors.http_cap_mib ?? (d.limits.http_cap_mib === null ? t("form.required") : undefined)} />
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
      {found && <Found found={found} agent={plugin.provides === "agent"} />}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={form.saving} disabled={form.saving || !form.dirty || Object.values(d.limits).includes(null)}>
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

// Found shows what a test returned: the objects the plugin found, or why it did not work. The agent
// plugin finds no objects: that it loaded and answered is the whole result (#413).
export function Found({ found, agent = false }: { found: PluginTest; agent?: boolean }) {
  const { t } = useTranslation();
  if (!found.ok && found.error) {
    return (
      <p className={f.bad} role="alert">
        {t(`plugins.error.${found.error.code}`, { defaultValue: found.error.message, code: found.error.code })}
      </p>
    );
  }
  if (agent) return <p role="status">{t("plugins.agent_test_ok")}</p>;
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

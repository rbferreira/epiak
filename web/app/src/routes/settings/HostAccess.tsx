// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { useAgent } from "../../api/agent";
import { ApiError, del, get, post, put } from "../../api/client";
import { Empty } from "../../components/Empty";
import { Mark } from "../../components/Mark";
import { SettingsFrame } from "../../components/SettingsFrame";
import { When } from "../../components/When";
import { Conflict } from "../../forms/Conflict";
import { Confirm } from "../../forms/Confirm";
import { Select, TextField, Toggle } from "../../forms/fields";
import { SaveBar } from "../../forms/SaveBar";
import { placeError, useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import x from "../../forms/Forms.module.css";
import f from "../Form.module.css";
import NotFound from "../NotFound";
import m from "./HostAccess.module.css";
import { accessBody, draftOf, emptyDraft, hostState, modes, pasteLine, toggle, validPort, type Access, type Draft, type TestResult } from "./hostAccessModel";

interface Settings {
  enabled: boolean;
  version: number;
}

// HostAccess is Settings › AI › Access to hosts (spec 104, User Story 1): the switch of the AI on
// the hosts, and the accesses an administrator gives it, a user and a key for hosts chosen one by
// one, each host's key approved and tested before the AI may use it.
export default function HostAccess() {
  const { t } = useTranslation();
  const agent = useAgent();
  if (agent.isPending) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  // The AI's access to hosts exists only while an agent plugin is on (spec 109): without one the
  // routes answer 404, and so does the place.
  if (!agent.data?.on) return <NotFound />;
  return <HostAccessScreen />;
}

function HostAccessScreen() {
  const { t } = useTranslation();
  const settings = useQuery({ queryKey: ["ai", "host-access"], queryFn: () => get<Settings>("/ai/host-access") });
  const list = useQuery({ queryKey: ["ai", "host-accesses"], queryFn: () => get<Access[]>("/ai/host-accesses") });
  if (settings.isPending || list.isPending) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  return (
    <SettingsFrame title={t("hostai.title")} description={t("hostai.intro")} parent={{ to: "/settings/ai", label: t("settings.area.ai.title") }}>
      <Loaded settings={settings.data} accesses={list.data ?? []} />
    </SettingsFrame>
  );
}

// Loaded holds the one SaveBar of the screen (the switch is what already exists and changes with
// Save); the accesses below it are items, each with its own Create or Save.
function Loaded({ settings, accesses }: { settings: Settings | undefined; accesses: Access[] }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const formId = useId();
  const [editing, setEditing] = useState<Access | "new" | null>(null);
  const [saved, setSaved] = useState(false);
  const reload = async () => await get<Settings>("/ai/host-access");
  const form = useForm<Settings>(settings ?? { enabled: false, version: 0 }, reload, t("common.network_error"));
  const leave = useUnsaved(form.dirty);
  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const ok = await form.submit(async (d) => {
      await put<Settings>("/ai/host-access", { enabled: d.enabled }, { ifMatch: d.version });
      return await reload();
    });
    if (ok) {
      setSaved(true);
      await qc.invalidateQueries({ queryKey: ["ai"] });
    }
  };
  const discard = () => {
    form.revert();
    setSaved(false);
  };
  return (
    <div className={f.sections}>
      {settings && (
        <form id={formId} onSubmit={(e) => void save(e)} aria-label={t("hostai.switch")}>
          <section className={f.section} aria-labelledby={formId + "-switch"}>
            <div className={f.about}>
              <h2 id={formId + "-switch"}>{t("hostai.switch")}</h2>
              <p>{t("hostai.sends")}</p>
            </div>
            <div className={f.form}>
              {form.conflict && <Conflict mine={form.draft} theirs={form.conflict} label={() => t("hostai.switch_label")} onReload={form.takeTheirs} onOverwrite={form.keepMine} />}
              <div className={f.rows}>
                <Toggle label={t("hostai.switch_label")} hint={t("hostai.switch_hint")} checked={form.draft.enabled} onChange={(on) => form.set("enabled", on)} />
              </div>
              {form.formError && (
                <p className={f.error} role="alert">
                  {form.formError}
                </p>
              )}
            </div>
          </section>
        </form>
      )}
      <section className={f.section} aria-labelledby="host-accesses">
        <div className={f.about}>
          <h2 id="host-accesses">{t("hostai.accesses")}</h2>
          <p>{t("hostai.accesses_explain")}</p>
        </div>
        <div className={f.form}>
          {accesses.length === 0 && editing === null && <Empty>{t("hostai.none")}</Empty>}
          {accesses.map((a) =>
            editing !== "new" && editing?.id === a.id ? (
              <AccessForm key={a.id} access={a} onDone={() => setEditing(null)} />
            ) : (
              <AccessView key={a.id} access={a} onEdit={() => setEditing(a)} />
            ),
          )}
          {editing === "new" ? (
            <AccessForm access={null} onDone={() => setEditing(null)} />
          ) : (
            <div className={f.buttons}>
              <button type="button" className={f.secondary} onClick={() => setEditing("new")}>
                {t("hostai.add")}
              </button>
            </div>
          )}
        </div>
      </section>
      <SaveBar dirty={form.dirty} saving={form.saving} saved={saved} form={formId} changes={form.dirty ? [t("hostai.switch_label")] : []} onDiscard={discard} />
      {leave}
    </div>
  );
}

function AccessView({ access, onEdit }: { access: Access; onEdit: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [removing, setRemoving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [results, setResults] = useState<Record<string, TestResult>>({});
  const [busy, setBusy] = useState<string | null>(null);
  const base = `/ai/host-accesses/${access.id}`;
  const act = async (host: string, fn: () => Promise<void>) => {
    setBusy(host);
    setError(null);
    try {
      await fn();
      await qc.invalidateQueries({ queryKey: ["ai", "host-accesses"] });
    } catch (e) {
      setError(placeError(e, t("common.network_error")).form);
    } finally {
      setBusy(null);
    }
  };
  const test = (host: string) =>
    act(host, async () => {
      const r = await post<TestResult>(`${base}/hosts/${encodeURIComponent(host)}/test`);
      setResults((m) => ({ ...m, [host]: r }));
    });
  const approve = (host: string, r: TestResult) =>
    act(host, async () => {
      await post<Access>(`${base}/hosts/${encodeURIComponent(host)}/approve`, { fingerprint: r.fingerprint, key_type: r.key_type });
      setResults((m) => ({ ...m, [host]: { ...r, needs_approval: false } }));
    });
  const remove = () =>
    act("", async () => {
      setRemoving(false);
      await del(base, { ifMatch: access.version });
    });
  return (
    <article className={f.box} aria-label={access.name}>
      <div>
        <h3>{access.name}</h3>
        <p className={f.hint}>{t("hostai.facts", { user: access.user, port: access.port, mode: t("hostai.mode." + access.mode) })}</p>
      </div>
      <div className={f.field}>
        <strong>{t("hostai.public_key")}</strong>
        <code className={f.fingerprint}>{pasteLine(access)}</code>
        <span className={f.hint}>{t("hostai.public_key_hint", { user: access.user })}</span>
      </div>
      <div className={m.hosts}>
        {access.hosts.map((h) => {
          const r = results[h.name];
          const state = hostState(h);
          return (
            <div key={h.name} className={m.host}>
              <div>
                <span className={m.name}>{h.name}</span>
                <p className={m.facts}>
                  <Mark tone={state === "ready" ? "plain" : "medium"}>{t("hostai.host_state." + state)}</Mark>
                  <Mark>{t("hostai.mode." + h.effective_mode)}</Mark>
                  {h.tested_at && (
                    <span>
                      {t("hostai.found", { user: h.test_user, sudo: t(h.test_sudo ? "hostai.sudo_yes" : "hostai.sudo_no"), system: h.test_system })} · {t("hostai.tested")} <When at={h.tested_at} inline />
                    </span>
                  )}
                </p>
                {r?.needs_approval && <code className={f.fingerprint}>{t("hostai.fingerprint", { type: r.key_type, fingerprint: r.fingerprint })}</code>}
                {r?.mode_reduced && <p className={m.detail}>{t("hostai.no_sudo", { host: h.name })}</p>}
              </div>
              <div className={f.buttons}>
                {r?.needs_approval ? (
                  <button type="button" className={f.secondary} disabled={busy !== null} aria-busy={busy === h.name} onClick={() => void approve(h.name, r)}>
                    {t("hostai.approve")}
                  </button>
                ) : (
                  <button type="button" className={f.secondary} disabled={busy !== null} aria-busy={busy === h.name} onClick={() => void test(h.name)}>
                    {t("hostai.test")}
                  </button>
                )}
              </div>
            </div>
          );
        })}
      </div>
      {error && (
        <p className={f.error} role="alert">
          {error}
        </p>
      )}
      <div className={f.buttons}>
        <button type="button" className={f.secondary} onClick={onEdit}>
          {t("hostai.edit")}
        </button>
        <button type="button" className={`${f.secondary} ${x.danger}`} onClick={() => setRemoving(true)}>
          {t("hostai.remove")}
        </button>
      </div>
      <Confirm
        open={removing}
        title={t("hostai.remove_title", { name: access.name })}
        consequences={[t("hostai.remove_key"), t("hostai.remove_keeps")]}
        action={t("hostai.remove")}
        danger
        onConfirm={() => void remove()}
        onCancel={() => setRemoving(false)}
      />
    </article>
  );
}

// The form's draft carries the access's version so a save that meets a newer one is a conflict.
type Edit = Draft & { version: number };

// AccessForm creates an access (access null: "Create access" and Cancel) or edits one below its
// row ("Save" and Discard), as the other lists of settings do.
function AccessForm({ access, onDone }: { access: Access | null; onDone: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const keyId = useId();
  const hosts = useQuery({ queryKey: ["hosts"], queryFn: () => get<{ name: string }[]>("/hosts") });
  const toEdit = (a: Access | null): Edit => ({ ...(a ? draftOf(a) : emptyDraft()), version: a?.version ?? 0 });
  const reload = async () => toEdit((await get<Access[]>("/ai/host-accesses")).find((x) => x.id === access?.id) ?? null);
  const form = useForm<Edit>(toEdit(access), reload, t("common.network_error"));
  const leave = useUnsaved(form.dirty);
  const d = form.draft;
  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const ok = await form.submit(async (draft) => {
      // A port that is not one is said, not replaced by 22.
      if (!validPort(draft.port)) throw new ApiError(400, "invalid_port", t("hostai.port_bad"), { field: "port" });
      const saved = access ? await put<Access>(`/ai/host-accesses/${access.id}`, accessBody(draft), { ifMatch: draft.version }) : await post<Access>("/ai/host-accesses", accessBody(draft));
      return toEdit(saved);
    });
    if (ok) {
      await qc.invalidateQueries({ queryKey: ["ai", "host-accesses"] });
      onDone();
    }
  };
  const discard = () => {
    form.revert();
    onDone();
  };
  const names = (Array.isArray(hosts.data) ? hosts.data : []).map((h) => h.name).sort();
  const label = (k: string) => t(({ name: "hostai.name", user: "hostai.user", port: "hostai.port", mode: "hostai.what", hosts: "hostai.hosts", privateKey: "hostai.key_replace" } as Record<string, string>)[k] ?? "hostai.name");
  return (
    <form className={f.box} onSubmit={(e) => void save(e)} aria-label={access ? access.name : t("hostai.add")}>
      {form.conflict && <Conflict mine={d} theirs={form.conflict} label={label} onReload={form.takeTheirs} onOverwrite={form.keepMine} />}
      <TextField label={t("hostai.name")} value={d.name} onChange={(v) => form.set("name", v)} error={form.errors.name} example="web servers" />
      <TextField label={t("hostai.user")} hint={t("hostai.user_hint")} value={d.user} onChange={(v) => form.set("user", v)} error={form.errors.user} example="epiak-ai" spellCheck={false} autoCapitalize="off" />
      <TextField label={t("hostai.port")} value={d.port} onChange={(v) => form.set("port", v)} error={form.errors.port} inputMode="numeric" />
      <Select
        label={t("hostai.what")}
        value={d.mode}
        onChange={(v) => form.set("mode", v as Draft["mode"])}
        options={modes.map((m) => ({ value: m, label: t("hostai.mode." + m) }))}
        hint={t("hostai.mode_hint." + d.mode)}
        error={form.errors.mode}
      />
      <fieldset className={f.choices}>
        <legend>{t("hostai.hosts")}</legend>
        <span className={f.hint}>{t("hostai.hosts_hint")}</span>
        {names.map((n) => (
          <label key={n} className={f.choice}>
            <input type="checkbox" checked={d.hosts.includes(n)} onChange={() => form.set("hosts", toggle(d.hosts, n))} /> {n}
          </label>
        ))}
        {form.errors.hosts && <p className={f.error}>{form.errors.hosts}</p>}
      </fieldset>
      <div className={f.field}>
        <label htmlFor={keyId}>{t(access ? "hostai.key_replace" : "hostai.key_paste")}</label>
        <textarea id={keyId} rows={4} value={d.privateKey} onChange={(e) => form.set("privateKey", e.target.value)} spellCheck={false} autoComplete="off" />
        <span className={f.hint}>{t("hostai.key_hint")}</span>
        {form.errors.private_key && <p className={f.error}>{form.errors.private_key}</p>}
      </div>
      {form.formError && (
        <p className={f.error} role="alert">
          {form.formError}
        </p>
      )}
      <div className={f.buttons}>
        <button className={f.primary} disabled={form.saving || (access !== null && !form.dirty)} aria-busy={form.saving}>
          {access ? t("form.save") : t("hostai.create")}
        </button>
        <button type="button" className={f.secondary} onClick={discard}>
          {access ? t("form.discard") : t("common.cancel")}
        </button>
      </div>
      {leave}
    </form>
  );
}

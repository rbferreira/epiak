// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { get, patch, post } from "../../api/client";
import { formatTime, useTimeZone } from "../../components/Time";
import { ChoiceRow } from "../../forms/ChoiceRow";
import { Confirm } from "../../forms/Confirm";
import { Conflict } from "../../forms/Conflict";
import { DurationField, NumberField, Select, TextField } from "../../forms/fields";
import { SaveBar } from "../../forms/SaveBar";
import { SecretField } from "../../forms/SecretField";
import { useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import { SettingsFrame } from "../../components/SettingsFrame";
import f from "../Form.module.css";
import { RemoteWriteSources } from "./RemoteWrite";
import { TwoFactorPolicy, useTwoFactorPolicy } from "./TwoFactorPolicy";
import { retentionLoss, type Loss, type Retention, type Storage } from "./retention";
import type { Policy } from "./usersModel";

type Settings = Retention & Record<string, unknown> & { version: number };

type Field =
  | { name: string; kind: "text"; example?: string }
  | { name: string; kind: "number"; min: number; max: number; unit?: string }
  | { name: string; kind: "duration"; min: number; max: number }
  | { name: string; kind: "toggle" }
  | { name: string; kind: "hosts"; example?: string }
  | { name: string; kind: "severity" }
  | { name: string; kind: "profile" }
  | { name: string; kind: "secret" } // write-only: the server never sends it back (spec 082)
  | { name: string; kind: "proxies" } // read-only: set at start with EPIAK_TRUSTED_PROXIES (spec 082)
  | { name: string; kind: "check" }; // a read-only line with its own button (spec 046)

type HeartbeatStatus = { enabled: boolean; configured: boolean; last_at?: string | null; last_ok?: boolean | null; last_status?: number | null; last_error?: string };

// The server's settings, grouped as a person thinks of them. Ranges mirror the server's
// (internal/settings); the API's own message is shown when it refuses a value anyway.
const groups: { key: string; fields: Field[] }[] = [
  { key: "address", fields: [{ name: "public_url", kind: "text", example: "https://epiak.example.com" }, { name: "agent_url", kind: "text", example: "https://10.0.0.5:8443" }, { name: "timezone", kind: "text", example: "America/Sao_Paulo" }, { name: "trusted_proxies", kind: "proxies" }] },
  {
    key: "retention",
    fields: [
      { name: "raw_retention_days", kind: "number", min: 1, max: 90, unit: "days" },
      { name: "total_retention_days", kind: "number", min: 1, max: 1825, unit: "days" },
      { name: "history_retention_days", kind: "number", min: 30, max: 1825, unit: "days" },
    ],
  },
  {
    key: "alerts",
    fields: [
      { name: "check_retry_s", kind: "duration", min: 5, max: 60 },
      { name: "flap_changes", kind: "number", min: 2, max: 50 },
      { name: "flap_window_s", kind: "duration", min: 60, max: 86400 },
      { name: "flap_quiet_s", kind: "duration", min: 60, max: 86400 },
      { name: "reminder_critical_s", kind: "duration", min: 300, max: 86400 },
      { name: "reminder_high_s", kind: "duration", min: 300, max: 86400 },
      { name: "blip_count", kind: "number", min: 2, max: 1000 },
      { name: "blip_window_s", kind: "duration", min: 60, max: 86400 },
      { name: "blip_severity", kind: "severity" },
      { name: "escalation_count", kind: "number", min: 0, max: 50 },
      { name: "escalation_window_s", kind: "duration", min: 3600, max: 2592000 },
      { name: "vantage_hosts", kind: "hosts", example: "gateway, internet" },
      { name: "knowledge_draft_threshold_s", kind: "duration", min: 0, max: 86400 },
    ],
  },
  {
    key: "queries",
    fields: [
      { name: "default_series_limit", kind: "number", min: 100, max: 1_000_000 },
      { name: "query_timeout_s", kind: "duration", min: 1, max: 600 },
      { name: "query_max_samples", kind: "number", min: 100_000, max: 1_000_000_000 },
      { name: "query_concurrency", kind: "number", min: 1, max: 64 },
    ],
  },
  {
    key: "agents",
    fields: [
      { name: "agent_auto_update", kind: "toggle" },
      { name: "ports_probe", kind: "toggle" },
    ],
  },
  {
    key: "remote_write",
    fields: [
      { name: "remote_write_enabled", kind: "toggle" },
      { name: "remote_write_series_cap", kind: "number", min: 100, max: 1_000_000 },
    ],
  },
  { key: "telegram", fields: [{ name: "telegram_ack_linked_only", kind: "toggle" }] },
  { key: "self", fields: [{ name: "self_profile", kind: "profile" }] },
  {
    key: "heartbeat",
    fields: [
      { name: "heartbeat_enabled", kind: "toggle" },
      { name: "heartbeat_url", kind: "secret" },
      { name: "heartbeat_interval_s", kind: "duration", min: 30, max: 86400 },
      { name: "heartbeat_check", kind: "check" },
    ],
  },
];

const editable = groups.flatMap((g) => g.fields.filter((x) => x.kind !== "check" && x.kind !== "proxies").map((x) => x.name));

// parseHosts reads a list of host names written with commas or spaces.
const parseHosts = (text: string) => text.split(/[\s,]+/).filter(Boolean);

// HostsField edits a list of names as one line of text. It keeps what was typed while that still
// reads as the saved list, so a comma and a space can be typed.
function HostsField({ label, hint, example, value, onChange, error }: { label: string; hint: string; example?: string; value: string[]; onChange: (v: string[]) => void; error?: string }) {
  const [raw, setRaw] = useState(value.join(", "));
  const text = JSON.stringify(parseHosts(raw)) === JSON.stringify(value) ? raw : value.join(", ");
  return (
    <TextField
      label={label}
      hint={hint}
      example={example}
      value={text}
      onChange={(v) => {
        setRaw(v);
        onChange(parseHosts(v));
      }}
      error={error}
      spellCheck={false}
    />
  );
}

// Server is Epiak's own settings (spec 006 story 4): each with its range and unit, and a change
// that deletes data says what before it is saved.
// HeartbeatCheck shows the last ping since the start and sends one now to the saved address
// (spec 046). It is not a form field: it reads /status and posts to the test route.
function HeartbeatCheck({ configured, dirty }: { configured: boolean; dirty: boolean }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const qc = useQueryClient();
  const status = useQuery({ queryKey: ["status"], queryFn: () => get<{ heartbeat?: HeartbeatStatus }>("/status") });
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const hb = status.data?.heartbeat;
  const send = async () => {
    setBusy(true);
    setErr(null);
    try {
      await post<HeartbeatStatus>("/settings/heartbeat/test");
      await qc.invalidateQueries({ queryKey: ["status"] });
    } catch (e) {
      setErr(e instanceof Error ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };
  let line = t("heartbeat.none");
  if (hb?.last_at) {
    const time = formatTime(hb.last_at, i18n.language, tz);
    line = hb.last_ok ? t("heartbeat.last_ok", { time }) : t("heartbeat.last_failed", { time, reason: hb.last_error ?? "" });
  }
  return (
    <div className={`${f.form} ${f.full}`}>
      <p className={f.hint} role="status">
        {line}
      </p>
      <p className={f.hint}>{configured ? t(dirty ? "heartbeat.save_first" : "heartbeat.test_hint") : t("heartbeat.need_url")}</p>
      <div className={f.buttons}>
        <button type="button" className={f.secondary} onClick={send} aria-busy={busy} disabled={busy || !configured || dirty}>
          {t(busy ? "heartbeat.sending" : "heartbeat.send_now")}
        </button>
      </div>
      {err && (
        <p className={f.error} role="alert">
          {err}
        </p>
      )}
    </div>
  );
}

type MachineZone = { name: string; offset_s: number };

// offsetLabel writes an offset in seconds as "UTC−03:00".
function offsetLabel(s: number): string {
  const m = Math.abs(Math.round(s / 60));
  const hh = String(Math.floor(m / 60)).padStart(2, "0");
  const mm = String(m % 60).padStart(2, "0");
  return "UTC" + (s < 0 ? "−" : "+") + hh + ":" + mm;
}

// ZoneNote says which zone counts while the field is empty: the machine's, often UTC on a server.
// When the browser is in another zone it offers that one, since messages read in it (#247).
function ZoneNote({ machine, onUse }: { machine: MachineZone; onUse: (zone: string) => void }) {
  const { t } = useTranslation();
  const browser = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const browserOffset = -new Date().getTimezoneOffset() * 60;
  const differs = !!browser && browserOffset !== machine.offset_s;
  return (
    <div className={f.form}>
      <p className={f.hint}>
        <strong>{t("server.zone_machine", { name: machine.name, offset: offsetLabel(machine.offset_s) })}</strong>{" "}
        {differs ? t("server.zone_differs", { zone: browser, offset: offsetLabel(browserOffset) }) : t("server.zone_same")}
      </p>
      {differs && (
        <div className={f.buttons}>
          <button type="button" className={f.secondary} onClick={() => onUse(browser)}>
            {t("server.zone_use", { zone: browser })}
          </button>
        </div>
      )}
    </div>
  );
}

export default function Server() {
  const { t } = useTranslation();
  const q = useQuery({ queryKey: ["settings"], queryFn: () => get<Settings>("/settings") });
  if (q.isError && !q.data) return <p className={f.error} role="alert">{t("common.load_failed")}</p>;
  if (!q.data) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  return <ServerForm settings={q.data} />;
}

function ServerForm({ settings }: { settings: Settings }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const qc = useQueryClient();
  const status = useQuery({ queryKey: ["status"], queryFn: () => get<{ storage: Storage; machine_zone?: MachineZone; trusted_proxies?: string[] }>("/status") });
  const form = useForm(settings, () => get<Settings>("/settings"), t("common.network_error"));
  const policy = useTwoFactorPolicy();
  const dirty = form.dirty || policy.dirty;
  const saving = form.saving || policy.saving;
  const leave = useUnsaved(dirty);
  const [losses, setLosses] = useState<Loss[] | null>(null);
  const [saved, setSaved] = useState(false);
  const d = form.draft;
  const set = (name: string, v: unknown) => {
    setSaved(false);
    form.set(name, v as never);
  };
  const setPolicy = (p: Policy) => {
    setSaved(false);
    policy.set(p);
  };
  const revert = () => {
    setSaved(false);
    form.revert();
    policy.revert();
  };

  const send = async () => {
    setLosses(null);
    if (policy.dirty) {
      const okPolicy = await policy.save();
      if (!okPolicy) return;
    }
    if (form.dirty) {
      const ok = await form.submit(async (draft) => {
        const changed = Object.fromEntries(editable.filter((k) => JSON.stringify(draft[k]) !== JSON.stringify(settings[k])).map((k) => [k, draft[k]]));
        const out = await patch<Settings>("/settings", changed, { ifMatch: draft.version });
        return out;
      });
      if (!ok) return;
      await qc.invalidateQueries({ queryKey: ["settings"] });
    }
    setSaved(true);
  };
  const save = (ev: FormEvent) => {
    ev.preventDefault();
    const lost = form.dirty ? retentionLoss(settings, d, status.data?.storage, new Date()) : [];
    if (lost.length > 0) setLosses(lost);
    else void send();
  };

  const control = (x: Field) => {
    const label = t("server.field." + x.name);
    const error = form.errors[x.name];
    switch (x.kind) {
      case "text":
        if (x.name === "timezone")
          return (
            <div key={x.name} className={f.form}>
              <TextField label={label} hint={t("server.hint." + x.name)} example={x.example} value={String(d[x.name] ?? "")} onChange={(v) => set(x.name, v)} error={error} spellCheck={false} />
              {!d[x.name] && status.data?.machine_zone && <ZoneNote machine={status.data.machine_zone} onUse={(z) => set(x.name, z)} />}
            </div>
          );
        return <TextField key={x.name} label={label} hint={t("server.hint." + x.name)} example={x.example} value={String(d[x.name] ?? "")} onChange={(v) => set(x.name, v)} error={error} spellCheck={false} />;
      case "hosts":
        return <HostsField key={x.name} label={label} hint={t("server.hint." + x.name)} example={x.example} value={(d[x.name] as string[] | undefined) ?? []} onChange={(v) => set(x.name, v)} error={error} />;
      case "number":
        return (
          <NumberField
            key={x.name}
            label={label}
            hint={t("server.range", { min: x.min.toLocaleString(i18n.language), max: x.max.toLocaleString(i18n.language) }) + (x.name === "history_retention_days" || x.name === "escalation_count" ? " " + t("server.hint." + x.name) : "")}
            unit={x.unit ? t("server.unit." + x.unit) : undefined}
            min={x.min}
            max={x.max}
            value={d[x.name] as number | null}
            onChange={(v) => set(x.name, v)}
            error={error}
          />
        );
      case "duration":
        return <DurationField key={x.name} label={label} hint={t("server.range_duration", { min: x.min, max: x.max })} value={Number(d[x.name] ?? 0)} onChange={(v) => set(x.name, v)} error={error} />;
      case "toggle":
        return <ChoiceRow key={x.name} label={label} hint={t("server.hint." + x.name)} checked={!!d[x.name]} onChange={(v) => set(x.name, v)} />;
      case "severity":
        return (
          <Select
            key={x.name}
            label={label}
            value={String(d[x.name])}
            onChange={(v) => set(x.name, v)}
            error={error}
            options={["critical", "high", "medium", "info"].map((sv) => ({ value: sv, label: t("severity." + sv) }))}
          />
        );
      case "secret": {
        const host = String(settings.heartbeat_host ?? "");
        return (
          <SecretField
            key={x.name}
            label={label}
            hint={t("server.hint." + x.name) + (host ? " " + t("server.heartbeat_saved_host", { host }) : "")}
            hasSecret={!!settings.has_heartbeat_url}
            value={d[x.name] as string | undefined}
            onChange={(v) => set(x.name, v)}
            error={error}
          />
        );
      }
      case "proxies": {
        const list = status.data?.trusted_proxies ?? [];
        return (
          <div key={x.name} className={`${f.field} ${f.full}`}>
            <span className={f.legend}>{label}</span>
            <p className={f.hint}>{list.length > 0 ? list.join(", ") : t("server.trusted_proxies_none")}</p>
            <p className={f.hint}>{t("server.hint." + x.name)}</p>
          </div>
        );
      }
      case "check":
        return <HeartbeatCheck key={x.name} configured={!!settings.has_heartbeat_url} dirty={form.dirty} />;
      case "profile":
        return (
          <Select
            key={x.name}
            label={label}
            hint={t("server.hint." + x.name)}
            value={String(d[x.name] ?? "standard")}
            onChange={(v) => set(x.name, v)}
            error={error}
            options={["standard", "small"].map((pv) => ({ value: pv, label: t("server.profile." + pv) }))}
          />
        );
    }
  };

  return (
    <SettingsFrame area="server">
      <form onSubmit={save} aria-label={t("settings.area.server.title")}>
        {form.conflict && <Conflict mine={d} theirs={form.conflict} label={(k) => t("server.field." + k)} onReload={form.takeTheirs} onOverwrite={form.keepMine} />}
        <fieldset className={f.sections} disabled={saving}>
          {groups.map((g) => (
            <section key={g.key} className={f.section} aria-labelledby={"g-" + g.key}>
              <div className={f.about}>
                <h2 id={"g-" + g.key}>{t("server.group." + g.key)}</h2>
                <p>{t("server.group_explain." + g.key)}</p>
              </div>
              <div className={`${f.form} ${f.box}`}>{g.fields.map(control)}</div>
            </section>
          ))}
          <TwoFactorPolicy state={policy} onChange={setPolicy} />
        </fieldset>
        {form.formError && (
          <p className={f.error} role="alert">
            {form.formError}
          </p>
        )}
        <SaveBar
          dirty={dirty}
          saving={saving}
          saved={saved}
          changes={[...form.changes((k) => t("server.field." + k)), ...(policy.dirty ? [t("policy.title")] : [])]}
          onDiscard={revert}
        />
      </form>
      <RemoteWriteSources />
      <Confirm
        open={losses !== null}
        title={t("server.loss_title")}
        consequences={(losses ?? []).map((l) => t("server.loss_" + l.what, { date: formatTime(l.before.toISOString(), i18n.language, tz) }))}
        action={t("server.loss_confirm")}
        danger
        onConfirm={() => void send()}
        onCancel={() => setLosses(null)}
      />
      {leave}
    </SettingsFrame>
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { del, get, patch, post } from "../api/client";
import { ChoiceRow, ChoiceRows } from "../forms/ChoiceRow";
import { Confirm } from "../forms/Confirm";
import { Conflict } from "../forms/Conflict";
import { DependsPicker } from "../forms/DependsPicker";
import { DurationField, LabelsField, NumberField, Select, TextField } from "../forms/fields";
import { SecretField } from "../forms/SecretField";
import { useForm } from "../forms/useForm";
import { canTest, checkBody, foundLine, shownTest, testBody, testLine, testScope, type TestOutcome, type TestResult } from "./check-test";
import { jsonErrors, jsonOps } from "./jsonExpect";
import j from "./JsonExpect.module.css";
import { useUnsaved } from "../forms/useUnsaved";
import { CheckVantages } from "./CheckVantages";
import { SERVER, canChooseVantage, type Rule, type VantageWarning } from "./checkVantagesModel";
import f from "./Form.module.css";
import s from "../forms/Forms.module.css";

export type CheckType = "ping" | "tcp" | "dns" | "http" | "tls" | "speed";
export const checkTypes: CheckType[] = ["ping", "tcp", "dns", "http", "tls", "speed"];

export interface Params {
  address?: string;
  port?: number;
  name?: string;
  record_type?: string;
  server?: string;
  expected?: string;
  url?: string;
  method?: string;
  headers?: Record<string, string>;
  body?: string;
  expected_status?: string;
  expected_content?: string;
  content_match?: string;
  json_path?: string; // spec 080: a value inside a JSON answer
  json_op?: string;
  json_value?: string;
  follow_redirects?: boolean;
  auth_kind?: string;
  auth_username?: string;
  server_name?: string;
  notice_days?: number;
  alert_days?: number;
  tls_skip_verify?: boolean;
  plan_down_mbps?: number;
  plan_up_mbps?: number;
  min_percent?: number;
}

export interface CheckDraft {
  id?: number;
  host?: string;
  name: string;
  type: CheckType;
  params: Params;
  has_secret: boolean;
  secret?: string; // undefined: unchanged
  interval_s: number;
  timeout_s: number;
  confirm_s: number;
  recover_s: number;
  severity: string;
  flapping: boolean;
  micro_outages: boolean;
  reminders: boolean;
  enabled: boolean;
  depends_on?: string[];
  vantages?: string[]; // spec 092: "server" and/or "agent:<host>"
  vantage_rule?: Rule;
  version: number;
}

// defaultsFor is a new check of type, with the API's defaults filled in (spec 006 story 1, AS2).
export function defaultsFor(type: CheckType, host?: string): CheckDraft {
  const params: Record<CheckType, Params> = {
    ping: {},
    tcp: { port: 443 },
    dns: { name: "", record_type: "A" },
    http: { url: "https://", method: "GET", headers: {}, expected_status: "200-299", content_match: "contains", follow_redirects: true, auth_kind: "none" },
    tls: { port: 443, notice_days: 30, alert_days: 7 },
    speed: { url: "https://speed.cloudflare.com", min_percent: 70 },
  };
  // A speed test moves tens of megabytes: it runs every 6 hours, not every 30 seconds (spec 075).
  const speed = type === "speed";
  return {
    host,
    name: type,
    type,
    params: params[type],
    has_secret: false,
    interval_s: speed ? 21600 : 30,
    timeout_s: speed ? 40 : 10,
    confirm_s: 60,
    recover_s: 0,
    severity: "high",
    flapping: true,
    micro_outages: true,
    reminders: true,
    enabled: true,
    depends_on: [],
    vantages: [SERVER],
    vantage_rule: "all",
    version: 0,
  };
}

// toDraft keeps, of a check as the API answers it, what the form edits.
export function toDraft(c: CheckDraft): CheckDraft {
  return {
    id: c.id,
    host: c.host,
    name: c.name,
    type: c.type,
    params: c.params ?? {},
    has_secret: c.has_secret,
    interval_s: c.interval_s,
    timeout_s: c.timeout_s,
    confirm_s: c.confirm_s,
    recover_s: c.recover_s ?? 0,
    severity: c.severity,
    flapping: c.flapping,
    micro_outages: c.micro_outages,
    reminders: c.reminders,
    enabled: c.enabled,
    depends_on: c.depends_on ?? [],
    vantages: c.vantages?.length ? c.vantages : [SERVER],
    vantage_rule: c.vantage_rule === "any" ? "any" : "all",
    version: c.version,
  };
}

// switchType keeps what both types share (name, timing, severity) and takes the new type's params.
// Timing the person did not change follows the new type's defaults: a speed check's are not a ping's.
export function switchType(d: CheckDraft, type: CheckType): CheckDraft {
  const fresh = defaultsFor(type, d.host);
  const old = defaultsFor(d.type, d.host);
  return {
    ...d,
    type,
    params: fresh.params,
    interval_s: d.interval_s === old.interval_s ? fresh.interval_s : d.interval_s,
    timeout_s: d.timeout_s === old.timeout_s ? fresh.timeout_s : d.timeout_s,
    name: checkTypes.includes(d.name as CheckType) ? type : d.name,
    // A speed test never runs from an agent (ADR-0021): the server it is.
    ...(canChooseVantage(type) ? {} : { vantages: [SERVER], vantage_rule: "all" as Rule }),
  };
}

const severities = ["critical", "high", "medium", "info"];

// CheckForm adds or changes a check (spec 006 story 1): the type first, then only its fields,
// timing and behaviour under "More".
export function CheckForm({ initial, onDone, warnings = [] }: { initial: CheckDraft; onDone: (saved?: CheckDraft) => void; warnings?: VantageWarning[] }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const creating = initial.id === undefined;
  const reload = async () => toDraft(await get<CheckDraft>(`/checks/${initial.id}`));
  const form = useForm(initial, reload, t("common.network_error"));
  const leave = useUnsaved(form.dirty);
  const [more, setMore] = useState(false);
  const d = form.draft;
  const e = form.errors;
  const p = d.params;
  const setP = (k: keyof Params, v: Params[keyof Params]) => form.set("params", { ...p, [k]: v });
  const [testing, setTesting] = useState(false);
  const [tested, setTested] = useState<TestOutcome | null>(null);

  // runTest runs the check once with the form as it is and saves nothing (spec 088).
  const runTest = async () => {
    const draft = d;
    const stamp = JSON.stringify(draft);
    setTesting(true);
    setTested(null);
    try {
      setTested({ draft: stamp, result: await post<TestResult>("/checks/test", testBody(draft)) });
    } catch (err) {
      setTested({ draft: stamp, error: err instanceof Error ? err.message : t("common.network_error") });
    } finally {
      setTesting(false);
    }
  };

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    let saved: CheckDraft | undefined;
    const ok = await form.submit(async (draft) => {
      saved = creating
        ? toDraft(await post<CheckDraft>("/checks", checkBody(draft, true)))
        : toDraft(await patch<CheckDraft>(`/checks/${draft.id}`, checkBody(draft, false), { ifMatch: draft.version }));
      return saved;
    });
    if (ok) {
      if (d.host) {
        // Only the host's list of checks is waited for, never the page's charts.
        void qc.invalidateQueries({ queryKey: ["host", d.host] });
        await qc.refetchQueries({ queryKey: ["host", d.host, "checks"], exact: true, type: "active" }, { cancelRefetch: false });
      } else await qc.invalidateQueries({ queryKey: ["check"] });
      onDone(saved);
    }
  };

  const http = d.type === "http";
  const jsonErr = http ? jsonErrors(p) : {};
  const jsonBad = Object.keys(jsonErr).length > 0;
  const jsonOp = p.json_op || "exists";
  const outcome = shownTest(tested, d);
  const line = outcome?.result ? testLine(outcome.result) : null;
  const found = outcome?.result ? foundLine(outcome.result) : null;
  return (
    <form className={`${f.form} ${f.box}`} onSubmit={save} noValidate aria-label={creating ? t("checkform.add_title") : t("checkform.edit_title", { name: initial.name })}>
      <h2>{creating ? t("checkform.add_title") : t("checkform.edit_title", { name: initial.name })}</h2>
      {form.conflict && (
        <Conflict mine={d} theirs={form.conflict} label={(k) => t("checkform.field." + k)} onReload={form.takeTheirs} onOverwrite={form.keepMine} />
      )}
      {creating && (
        <fieldset className={f.choices}>
          <legend className={f.legend}>{t("checkform.type")}</legend>
          {checkTypes.map((ty) => (
            <label key={ty} className={f.choice}>
              <input type="radio" name="type" value={ty} checked={d.type === ty} onChange={() => form.reset(switchType(d, ty))} />
              <strong>{t("checkform.type_" + ty)}</strong>
              <span>{t("checkform.type_" + ty + "_explain")}</span>
            </label>
          ))}
        </fieldset>
      )}
      <TextField label={t("checkform.name")} hint={t("checkform.name_hint")} value={d.name} onChange={(v) => form.set("name", v)} error={e.name} required spellCheck={false} />

      {(d.type === "ping" || d.type === "tcp" || d.type === "tls") && (
        <TextField
          label={t("checkform.address")}
          hint={t("checkform.address_hint")}
          example="192.0.2.10"
          value={p.address ?? ""}
          onChange={(v) => setP("address", v)}
          error={e["params.address"]}
          spellCheck={false}
        />
      )}
      {(d.type === "tcp" || d.type === "tls") && (
        <NumberField label={t("checkform.port")} value={p.port ?? null} min={1} max={65535} onChange={(v) => setP("port", v ?? undefined)} error={e["params.port"]} />
      )}
      {d.type === "dns" && (
        <>
          <TextField label={t("checkform.dns_name")} example="www.example.com" value={p.name ?? ""} onChange={(v) => setP("name", v)} error={e["params.name"]} spellCheck={false} />
          <Select
            label={t("checkform.record_type")}
            value={p.record_type ?? "A"}
            onChange={(v) => setP("record_type", v)}
            error={e["params.record_type"]}
            options={["A", "AAAA", "CNAME", "MX", "NS", "TXT", "PTR", "SRV"].map((r) => ({ value: r, label: r }))}
          />
          <TextField label={t("checkform.dns_server")} hint={t("checkform.dns_server_hint")} example="192.0.2.53" value={p.server ?? ""} onChange={(v) => setP("server", v)} error={e["params.server"]} spellCheck={false} />
          <TextField label={t("checkform.dns_expected")} hint={t("checkform.dns_expected_hint")} example="192.0.2.80" value={p.expected ?? ""} onChange={(v) => setP("expected", v)} error={e["params.expected"]} spellCheck={false} />
        </>
      )}
      {http && (
        <>
          <TextField label={t("checkform.url")} example="https://app.example.com/health" value={p.url ?? ""} onChange={(v) => setP("url", v)} error={e["params.url"]} type="url" spellCheck={false} />
          <Select
            label={t("checkform.method")}
            value={p.method ?? "GET"}
            onChange={(v) => setP("method", v)}
            error={e["params.method"]}
            options={["GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"].map((m) => ({ value: m, label: m }))}
          />
          <LabelsField
            label={t("checkform.headers")}
            hint={t("checkform.headers_hint")}
            words={{ key: "checkform.header_name", value: "checkform.header_value", add: "checkform.add_header" }}
            value={p.headers ?? {}} onChange={(v) => setP("headers", v)} error={e["params.headers"]} />
          {p.method !== "GET" && p.method !== "HEAD" && (
            <div className={f.field}>
              <label htmlFor="check-body">{t("checkform.body")}</label>
              <textarea id="check-body" value={p.body ?? ""} onChange={(ev) => setP("body", ev.target.value)} spellCheck={false} />
            </div>
          )}
          <TextField
            label={t("checkform.expected_status")}
            hint={t("checkform.expected_status_hint")}
            example="200-299 · 200,301"
            value={p.expected_status ?? ""}
            onChange={(v) => setP("expected_status", v)}
            error={e["params.expected_status"]}
            spellCheck={false}
          />
          <TextField
            label={t("checkform.expected_content")}
            hint={t("checkform.expected_content_hint")}
            value={p.expected_content ?? ""}
            onChange={(v) => setP("expected_content", v)}
            error={e["params.expected_content"]}
            spellCheck={false}
          />
          <fieldset className={j.group}>
            <legend>{t("checkform.json_group")}</legend>
            <p className={j.hint}>{t("checkform.json_group_hint")}</p>
            <div className={j.grid}>
              <TextField
                label={t("checkform.json_path")}
                hint={t("checkform.json_path_hint")}
                example="data.items[0].state"
                value={p.json_path ?? ""}
                onChange={(v) => setP("json_path", v)}
                error={jsonErr.json_path ? t(jsonErr.json_path) : e["params.json_path"]}
                spellCheck={false}
              />
              {(p.json_path ?? "").trim() !== "" && (
                <>
                  <Select
                    label={t("checkform.json_op")}
                    value={jsonOp}
                    onChange={(v) => setP("json_op", v)}
                    error={e["params.json_op"]}
                    options={jsonOps.map((o) => ({ value: o, label: t("checkform.json_op_" + o) }))}
                  />
                  {jsonOp !== "exists" && (
                    <TextField
                      label={t("checkform.json_value")}
                      hint={t(jsonOp === "greater_than" || jsonOp === "less_than" ? "checkform.json_value_hint_number" : "checkform.json_value_hint")}
                      value={p.json_value ?? ""}
                      onChange={(v) => setP("json_value", v)}
                      error={jsonErr.json_value ? t(jsonErr.json_value) : e["params.json_value"]}
                      spellCheck={false}
                    />
                  )}
                </>
              )}
            </div>
          </fieldset>
          <Select
            label={t("checkform.auth")}
            value={p.auth_kind ?? "none"}
            onChange={(v) => setP("auth_kind", v)}
            error={e["params.auth_kind"]}
            options={["none", "basic", "bearer"].map((a) => ({ value: a, label: t("checkform.auth_" + a) }))}
          />
          {p.auth_kind === "basic" && (
            <TextField label={t("checkform.auth_username")} value={p.auth_username ?? ""} onChange={(v) => setP("auth_username", v)} error={e["params.auth_username"]} autoComplete="off" />
          )}
          {p.auth_kind && p.auth_kind !== "none" && (
            <SecretField
              label={p.auth_kind === "basic" ? t("checkform.auth_password") : t("checkform.auth_token")}
              hasSecret={d.has_secret}
              value={d.secret}
              onChange={(v) => form.set("secret", v)}
              error={e.secret}
            />
          )}
        </>
      )}
      {d.type === "tls" && (
        <>
          <TextField label={t("checkform.server_name")} hint={t("checkform.server_name_hint")} example="www.example.com" value={p.server_name ?? ""} onChange={(v) => setP("server_name", v)} error={e["params.server_name"]} spellCheck={false} />
          <NumberField label={t("checkform.notice_days")} unit={t("checkform.days")} value={p.notice_days ?? null} min={1} onChange={(v) => setP("notice_days", v ?? undefined)} error={e["params.notice_days"]} />
          <NumberField label={t("checkform.alert_days")} unit={t("checkform.days")} value={p.alert_days ?? null} min={1} onChange={(v) => setP("alert_days", v ?? undefined)} error={e["params.alert_days"]} />
        </>
      )}

      {d.type === "speed" && (
        <>
          <TextField label={t("checkform.speed_url")} hint={t("checkform.speed_url_hint")} example="https://speed.cloudflare.com" value={p.url ?? ""} onChange={(v) => setP("url", v)} error={e["params.url"]} type="url" spellCheck={false} />
          <NumberField label={t("checkform.plan_down")} hint={t("checkform.plan_down_hint")} unit={t("checkform.mbps")} value={p.plan_down_mbps ?? null} min={1} onChange={(v) => setP("plan_down_mbps", v ?? undefined)} error={e["params.plan_down_mbps"]} />
          <NumberField label={t("checkform.plan_up")} hint={t("checkform.plan_up_hint")} unit={t("checkform.mbps")} value={p.plan_up_mbps ?? null} min={0} onChange={(v) => setP("plan_up_mbps", v ?? undefined)} error={e["params.plan_up_mbps"]} />
          <NumberField label={t("checkform.min_percent")} hint={t("checkform.min_percent_hint")} unit="%" value={p.min_percent ?? null} min={1} max={100} onChange={(v) => setP("min_percent", v ?? undefined)} error={e["params.min_percent"]} />
        </>
      )}

      <CheckVantages
        draft={d}
        value={d.vantages ?? [SERVER]}
        rule={d.vantage_rule ?? "all"}
        onChange={(v, r) => {
          form.set("vantages", v);
          form.set("vantage_rule", r);
        }}
        warnings={warnings}
        error={e.vantages}
        ruleError={e.vantage_rule}
      />

      <div>
        <button type="button" className={f.secondary} aria-expanded={more} onClick={() => setMore(!more)}>
          {more ? t("checkform.less") : t("checkform.more")}
        </button>
      </div>
      {more && (
        <>
          <DurationField label={t("checkform.interval")} value={d.interval_s} onChange={(v) => form.set("interval_s", v)} error={e.interval_s} />
          <DurationField label={t("checkform.timeout")} value={d.timeout_s} onChange={(v) => form.set("timeout_s", v)} error={e.timeout_s} />
          <DurationField label={t("checkform.confirm")} hint={t("checkform.confirm_hint")} value={d.confirm_s} onChange={(v) => form.set("confirm_s", v)} error={e.confirm_s} />
          <DurationField label={t("checkform.recover")} hint={t("checkform.recover_hint")} value={d.recover_s} onChange={(v) => form.set("recover_s", v)} error={e.recover_s} />
          <Select
            label={t("checkform.severity")}
            value={d.severity}
            onChange={(v) => form.set("severity", v)}
            error={e.severity}
            options={severities.map((sv) => ({ value: sv, label: t("severity." + sv) }))}
          />
          <ChoiceRows>
            <ChoiceRow label={t("checkform.flapping")} hint={t("checkform.flapping_hint")} checked={d.flapping} onChange={(v) => form.set("flapping", v)} />
            <ChoiceRow label={t("checkform.micro_outages")} hint={t("checkform.micro_outages_hint")} checked={d.micro_outages} onChange={(v) => form.set("micro_outages", v)} />
            <ChoiceRow label={t("checkform.reminders")} hint={t("checkform.reminders_hint")} checked={d.reminders} onChange={(v) => form.set("reminders", v)} />
            <ChoiceRow label={t("checkform.enabled")} hint={t("checkform.enabled_hint")} checked={d.enabled} onChange={(v) => form.set("enabled", v)} />
          </ChoiceRows>
          <DependsPicker
            value={d.depends_on ?? []}
            onChange={(next) => form.set("depends_on", next)}
            exclude={d.id !== undefined ? `check:${d.id}` : undefined}
            error={e.depends_on}
            hint={t("checkform.depends_hint")}
          />
        </>
      )}
      {form.formError && (
        <p className={f.error} role="alert">
          {form.formError}
        </p>
      )}
      {d.type !== "speed" && testScope(d) && <p className={f.hint}>{t(testScope(d) ?? "")}</p>}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={form.saving} disabled={form.saving || jsonBad || (!creating && !form.dirty)}>
          {creating ? t("checkform.create") : t("form.save")}
        </button>
        <button type="button" className={f.secondary} onClick={() => onDone()}>
          {creating ? t("common.cancel") : t("form.discard")}
        </button>
        {d.type !== "speed" && (
          <button type="button" className={f.secondary} aria-busy={testing} disabled={testing || !canTest(d, e)} onClick={runTest}>
            {testing ? t("checkform.testing") : t("checkform.test")}
          </button>
        )}
      </div>
      <div className={f.live} role="status" aria-live="polite" aria-atomic="true" data-testid="check-test-result">
        {outcome?.result && line && (
          <p className={`${outcome.result.state === "up" ? f.ok : f.bad} ${f.quoted}`}>
            {t(line.key, line.params)}
            {found && ` · ${t(found.key, found.params)}`}
          </p>
        )}
        {outcome?.error && <p className={`${f.error} ${f.quoted}`}>{outcome.error}</p>}
      </div>
      {leave}
    </form>
  );
}

// RemoveCheck removes a check after saying what goes and what stays (FR-004).
export function RemoveCheck({ id, name, version, host }: { id: number; name: string; version: number; host?: string }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const remove = async () => {
    setBusy(true);
    setError(null);
    try {
      await del(`/checks/${id}`, { ifMatch: version });
      navigate(host ? `/hosts/${encodeURIComponent(host)}` : "/hosts");
    } catch (err) {
      setError(err instanceof Error ? err.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <button type="button" className={`${f.secondary} ${s.danger}`} onClick={() => setOpen(true)}>
        {t("checkform.remove")}
      </button>
      <Confirm
        open={open}
        title={t("checkform.remove_title", { name })}
        consequences={[t("checkform.remove_incidents"), t("checkform.remove_history")]}
        action={t("checkform.remove")}
        danger
        busy={busy}
        error={error}
        onConfirm={remove}
        onCancel={() => setOpen(false)}
      />
    </>
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, del, get, patch, post, put } from "../../api/client";
import { formatTime, useTimeZone } from "../../components/Time";
import { Confirm } from "../../forms/Confirm";
import { NumberField, Select, TextField, Toggle } from "../../forms/fields";
import { SecretField } from "../../forms/SecretField";
import { placeError } from "../../forms/useForm";
import { SaveBar } from "../../forms/SaveBar";
import { SettingsFrame } from "../../components/SettingsFrame";
import f from "../Form.module.css";
import c from "./Settings.module.css";
import { capBody, capFill, capWarnAt, ollamaDefault, pretty, providerBody, switchState, totals, type CapStatus, type Feature, type FeatureUsage, type Kind, type Provider } from "./aiModel";

interface Usage {
  month: string;
  features: FeatureUsage[];
  last_failure: { at: string; feature: string; reason: string; failing_since: string | null } | null;
}

interface TestResult {
  model: string;
  duration_ms: number;
  tokens_in: number;
  tokens_out: number;
}

// Ai is Settings › AI (spec 010, story 2): one provider, then each feature switched on by itself
// after seeing exactly what it would send, and what the month used.
export default function Ai() {
  const { t } = useTranslation();
  const provider = useQuery({
    queryKey: ["ai", "provider"],
    queryFn: () => get<Provider>("/ai/provider").catch((e: unknown) => (e instanceof ApiError && e.status === 404 ? null : Promise.reject(e))),
  });
  if (provider.isPending) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  return (
    <SettingsFrame area="ai" description={t("ai.intro")}>
      <div className={f.sections}>
        <ProviderForm key={provider.data?.version ?? 0} provider={provider.data ?? null} />
        <Features provider={provider.data ?? null} />
        <Cap />
        <UsageTable />
        <Mcp />
      </div>
    </SettingsFrame>
  );
}

function ProviderForm({ provider }: { provider: Provider | null }) {
  const { t } = useTranslation();
  const id = useId();
  const qc = useQueryClient();
  const [kind, setKind] = useState<Kind>(provider?.kind ?? "ollama");
  const [baseURL, setBaseURL] = useState(provider?.base_url ?? ollamaDefault);
  const [model, setModel] = useState(provider?.model ?? "");
  const [key, setKey] = useState<string | undefined>(undefined);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const [tested, setTested] = useState<TestResult | null>(null);
  const [busy, setBusy] = useState(false);
  const [removing, setRemoving] = useState(false);
  const body = providerBody({ kind, base_url: baseURL, model, key });

  const fail = (e: unknown) => {
    const placed = placeError(e, t("common.network_error"));
    setErrors(placed.fields);
    setError(placed.form);
  };
  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    setError(null);
    setErrors({});
    setSaved(false);
    setTested(null);
    try {
      await fn();
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  const save = (ev: FormEvent) => {
    ev.preventDefault();
    void run(async () => {
      await put<Provider>("/ai/provider", body, provider ? { ifMatch: provider.version } : {});
      setSaved(true);
      setKey(undefined);
      await qc.invalidateQueries({ queryKey: ["ai"] });
    });
  };
  const test = () => void run(async () => setTested(await post<TestResult>("/ai/provider/test", body)));
  const remove = () =>
    void run(async () => {
      setRemoving(false);
      if (provider) await del("/ai/provider", { ifMatch: provider.version });
      await qc.invalidateQueries({ queryKey: ["ai"] });
    });

  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("ai.provider")}</h2>
        <p>{t("ai.provider_explain")}</p>
      </div>
      <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={t("ai.provider")}>
        <Select
          label={t("ai.kind")}
          value={kind}
          onChange={(v) => {
            setKind(v as Kind);
            if (v === "ollama" && !baseURL) setBaseURL(ollamaDefault);
          }}
          options={[
            { value: "ollama", label: t("ai.kind_ollama") },
            { value: "openai", label: t("ai.kind_openai") },
          ]}
          hint={t("ai.kind_hint_" + kind)}
        />
        <TextField label={t("ai.base_url")} value={baseURL} onChange={setBaseURL} error={errors.base_url} example={kind === "ollama" ? ollamaDefault : "https://api.example.com/v1"} spellCheck={false} />
        <TextField label={t("ai.model")} value={model} onChange={setModel} error={errors.model} example={kind === "ollama" ? "llama3.2" : "gpt-4.1-mini"} spellCheck={false} />
        {kind === "openai" && (
          <SecretField label={t("ai.key")} hint={t("ai.key_hint")} hasSecret={!!provider?.key_set} value={key} onChange={setKey} error={errors.key} />
        )}
        {error && (
          <p className={f.error} role="alert">
            {error}
          </p>
        )}
        {saved && (
          <p className={f.ok} role="status">
            {t("ai.saved")}
          </p>
        )}
        {tested && (
          <p className={f.ok} role="status">
            {t("ai.tested", { model: tested.model, ms: tested.duration_ms, tokens: tested.tokens_in + tested.tokens_out })}
          </p>
        )}
        <div className={f.buttons}>
          <button className={f.primary} aria-busy={busy} disabled={busy}>
            {t("form.save")}
          </button>
          <button type="button" className={f.secondary} aria-busy={busy} disabled={busy} onClick={test}>
            {t("ai.test")}
          </button>
          {provider && (
            <button type="button" className={f.secondary} aria-busy={busy} disabled={busy} onClick={() => setRemoving(true)}>
              {t("ai.remove")}
            </button>
          )}
        </div>
      </form>
      <Confirm
        open={removing}
        title={t("ai.remove_title")}
        consequences={[t("ai.remove_features"), t("ai.remove_keeps")]}
        action={t("ai.remove")}
        danger
        onConfirm={remove}
        onCancel={() => setRemoving(false)}
      />
    </section>
  );
}

function Features({ provider }: { provider: Provider | null }) {
  const { t } = useTranslation();
  const id = useId();
  const features = useQuery({ queryKey: ["ai", "features"], queryFn: () => get<Feature[]>("/ai/features") });
  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("ai.features")}</h2>
        <p>{t("ai.features_explain")}</p>
      </div>
      <div className={`${f.form} ${f.box}`}>
        {(features.data ?? []).map((x) => (
          <FeatureRow key={x.feature + x.version} feature={x} provider={provider} />
        ))}
      </div>
    </section>
  );
}

function FeatureRow({ feature, provider }: { feature: Feature; provider: Provider | null }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [model, setModel] = useState(feature.model);
  const [raw, setRaw] = useState(feature.raw_metrics);
  const [shown, setShown] = useState<unknown>(null);
  const [example, setExample] = useState(false);
  const [previewed, setPreviewed] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const state = switchState(provider, feature, previewed);
  const name = t("ai.feature." + feature.feature);

  const change = async (patch: Partial<Feature>) => {
    setError(null);
    try {
      await put<Feature>(`/ai/features/${feature.feature}`, patch, { ifMatch: feature.version });
      await qc.invalidateQueries({ queryKey: ["ai", "features"] });
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  const preview = async () => {
    setError(null);
    try {
      const p = await get<{ example: boolean; request: unknown }>(`/ai/features/${feature.feature}/preview?raw_metrics=${raw}`);
      setShown(p.request);
      setExample(p.example);
      setPreviewed(true);
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  const dirty = model !== feature.model || raw !== feature.raw_metrics;

  return (
    <div className={f.field} data-feature={feature.feature}>
      <div className={f.rows}>
        <Toggle
          label={name}
          hint={t("ai.feature_explain." + feature.feature) + (state === "ready" ? "" : " " + t("ai.switch_" + state))}
          checked={feature.enabled}
          onChange={(on) => (state === "ready" || !on ? void change({ enabled: on }) : undefined)}
        />
      </div>
      <TextField label={t("ai.feature_model", { feature: name })} value={model} onChange={setModel} example={provider?.model || t("ai.default_model")} hint={t("ai.feature_model_hint")} spellCheck={false} />
      {feature.feature !== "promql_assist" && ( // spec 072: a question is not an incident, so no raw metrics
        <div className={f.rows}>
          <Toggle label={t("ai.raw_metrics")} hint={t("ai.raw_metrics_hint")} checked={raw} onChange={(v) => setRaw(v)} />
        </div>
      )}
      {error && (
        <p className={f.error} role="alert">
          {error}
        </p>
      )}
      <div className={f.buttons}>
        <button type="button" className={f.secondary} onClick={() => void preview()}>
          {t("ai.preview")}
        </button>
        {dirty && (
          <button type="button" className={f.primary} onClick={() => void change({ model, raw_metrics: raw })}>
            {t("form.save")}
          </button>
        )}
      </div>
      {shown !== null && (
        <>
          <p className={f.hint}>{example ? t("ai.preview_example") : t("ai.preview_real")}</p>
          <pre className={`${c.calendarWrap} ${c.request}`} tabIndex={0} role="region" aria-label={t("ai.preview_of", { feature: name })}>
            {pretty(shown)}
          </pre>
        </>
      )}
    </div>
  );
}

// Cap is the monthly token cap (spec 015): this month's use against it as a plain meter, and the field.
function Cap() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const id = useId();
  const qc = useQueryClient();
  const cap = useQuery({ queryKey: ["ai", "cap"], queryFn: () => get<CapStatus>("/ai/cap") });
  const [value, setValue] = useState<number | null | undefined>(undefined);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  if (!cap.data) return null;
  const st = cap.data;
  const n = (v: number) => v.toLocaleString(i18n.language);
  const date = formatTime(st.resets_at, i18n.language, tz);
  const shown = value === undefined ? (st.monthly_tokens || null) : value;
  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    setError(null);
    setSaved(false);
    try {
      await put<CapStatus>("/ai/cap", capBody(shown), { ifMatch: st.version });
      setValue(undefined);
      setSaved(true);
      await qc.invalidateQueries({ queryKey: ["ai"] });
    } catch (e) {
      const placed = placeError(e, t("common.network_error"));
      setError(placed.fields.monthly_tokens ?? placed.form);
    }
  };
  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("ai.cap")}</h2>
        <p>{t("ai.cap_explain")}</p>
      </div>
      <form className={`${f.form} ${f.box}`} onSubmit={(ev) => void save(ev)} aria-label={t("ai.cap")}>
        <div className={c.capBlock} data-state={st.state}>
          <p className={c.capValue}>
            {st.monthly_tokens > 0
              ? t("ai.cap_used", { used: n(st.used), cap: n(st.monthly_tokens), percent: st.percent })
              : t("ai.cap_used_none", { used: n(st.used) })}
          </p>
          {st.monthly_tokens > 0 && (
            <div
              className={c.meter}
              role="meter"
              aria-label={t("ai.cap_meter")}
              aria-valuemin={0}
              aria-valuemax={st.monthly_tokens}
              aria-valuenow={Math.min(st.used, st.monthly_tokens)}
              aria-valuetext={t("ai.cap_used", { used: n(st.used), cap: n(st.monthly_tokens), percent: st.percent })}
            >
              <span style={{ width: `${capFill(st)}%` }} />
              <i style={{ left: `${capWarnAt}%` }} />
            </div>
          )}
          {st.state === "warning" && (
            <p className={f.error} role="status">
              {t("ai.cap_warning", { percent: st.percent, date })}
            </p>
          )}
          {st.state === "reached" && (
            <p className={f.error} role="alert">
              {t("ai.cap_reached", { date })}
            </p>
          )}
          <p className={f.hint}>{t("ai.cap_resets", { date })}</p>
        </div>
        <NumberField label={t("ai.cap_field")} hint={t("ai.cap_hint")} value={shown} onChange={setValue} min={0} step={1} example="2000000" error={error ?? undefined} />
        {saved && (
          <p className={f.ok} role="status">
            {t("ai.cap_saved")}
          </p>
        )}
        <div className={f.buttons}>
          <button className={f.primary}>{t("form.save")}</button>
        </div>
      </form>
    </section>
  );
}

function UsageTable() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const id = useId();
  const usage = useQuery({ queryKey: ["ai", "usage"], queryFn: () => get<Usage>("/ai/usage") });
  const rows = usage.data?.features ?? [];
  const sum = totals(rows);
  const n = (v: number) => v.toLocaleString(i18n.language);
  const last = usage.data?.last_failure;
  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("ai.usage")}</h2>
        <p>{t("ai.usage_explain")}</p>
      </div>
      <div className={`${f.box} ${c.calendarWrap}`} tabIndex={0} role="region" aria-labelledby={id}>
        <table className={c.audit}>
          <thead>
            <tr>
              <th>{t("ai.usage_feature")}</th>
              <th>{t("ai.usage_calls")}</th>
              <th>{t("ai.usage_failed")}</th>
              <th>{t("ai.usage_skipped")}</th>
              <th>{t("ai.usage_tokens")}</th>
            </tr>
          </thead>
          <tbody>
            {[...rows, sum].map((r) => (
              <tr key={r.feature}>
                <td>{t("ai.feature." + r.feature)}</td>
                <td>{n(r.calls)}</td>
                <td>{n(r.failed)}</td>
                <td>{n(r.skipped)}</td>
                <td>{t("ai.tokens", { in: n(r.tokens_in), out: n(r.tokens_out) })}</td>
              </tr>
            ))}
          </tbody>
        </table>
        {last && (
          <p className={last.failing_since ? f.error : f.hint}>
            {last.failing_since
              ? t("ai.failing", { reason: t("ai.reason." + last.reason, { defaultValue: last.reason }), since: formatTime(last.failing_since, i18n.language, tz) })
              : t("ai.last_failure", { reason: t("ai.reason." + last.reason, { defaultValue: last.reason }), at: formatTime(last.at, i18n.language, tz) })}
          </p>
        )}
      </div>
    </section>
  );
}

// Mcp is the Model Context Protocol switch (spec 010, story 5): AI assistants read Epiak, and act
// only with a token allowed to write.
function Mcp() {
  const { t } = useTranslation();
  const id = useId();
  const qc = useQueryClient();
  const settings = useQuery({ queryKey: ["settings"], queryFn: () => get<{ mcp_enabled: boolean; version: number }>("/settings") });
  const [error, setError] = useState<string | null>(null);
  const endpoint = window.location.origin + "/api/v1/mcp";
  const [draft, setDraft] = useState<boolean | null>(null); // the switch as chosen here, until saved
  const [saved, setSaved] = useState(false);
  const on = draft ?? !!settings.data?.mcp_enabled;
  const dirty = draft !== null && draft !== !!settings.data?.mcp_enabled;
  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    if (!settings.data) return;
    setError(null);
    try {
      await patch("/settings", { mcp_enabled: on }, { ifMatch: settings.data.version });
      await qc.invalidateQueries({ queryKey: ["settings"] });
      await qc.invalidateQueries({ queryKey: ["ai", "status"] });
      setDraft(null);
      setSaved(true);
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("ai.mcp")}</h2>
        <p>{t("ai.mcp_explain")}</p>
      </div>
      <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={t("ai.mcp")}>
        <div className={f.rows}>
          <Toggle
            label={t("ai.mcp_on")}
            hint={t("ai.mcp_on_hint")}
            checked={on}
            onChange={(v) => {
              setSaved(false);
              setDraft(v);
            }}
          />
        </div>
        {error && (
          <p className={f.error} role="alert">
            {error}
          </p>
        )}
        <TextField label={t("ai.mcp_endpoint")} value={endpoint} onChange={() => undefined} readOnly spellCheck={false} />
        <p className={f.hint}>{t("ai.mcp_example")}</p>
        <pre className={`${c.calendarWrap} ${c.request}`} tabIndex={0} role="region" aria-label={t("ai.mcp_example")}>
          {pretty({ mcpServers: { epiak: { type: "http", url: endpoint, headers: { Authorization: "Bearer <" + t("ai.mcp_token") + ">" } } } })}
        </pre>
        <p className={f.hint}>
          {t("ai.mcp_tokens")} <Link to="/settings/tokens">{t("settings.area.tokens.title")}</Link>
        </p>
        <SaveBar dirty={dirty} saved={saved} onCancel={() => setDraft(null)} />
      </form>
    </section>
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, del, get, patch, post, put } from "../../api/client";
import {
  getLearningSettings,
  learningSettingsKey,
  listNights,
  nightsQueryKey,
  saveLearningSettings,
  type LearningSettings,
  type NightsResponse,
} from "../../api/learning";
import { Empty } from "../../components/Empty";
import { SettingsFrame } from "../../components/SettingsFrame";
import { LoadFailed } from "../../components/LoadFailed";
import { dayTime, stamp, useTimeZone } from "../../components/Time";
import { useNow } from "../../components/useNow";
import { ChoiceRow } from "../../forms/ChoiceRow";
import { Confirm } from "../../forms/Confirm";
import { Conflict } from "../../forms/Conflict";
import { NumberField, Select, TextField } from "../../forms/fields";
import { SaveBar } from "../../forms/SaveBar";
import { SecretField } from "../../forms/SecretField";
import { placeError, useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import f from "../Form.module.css";
import { HostAccessSection } from "./HostAccessSection";
import { LearningSection } from "./LearningSection";
import { learningBody, toLearningDraft, validateLearningDraft, type LearningDraft } from "../learningModel";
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

interface McpSettings {
  mcp_enabled: boolean;
  version: number;
}

interface ProviderDraft {
  kind: Kind;
  base_url: string;
  model: string;
  key: string | undefined;
  version: number;
}

interface FeatureDraft {
  enabled: boolean;
  model: string;
  raw_metrics: boolean;
}

interface CapDraft {
  monthly_tokens: number | null;
  version: number;
}

const toProviderDraft = (p: Provider | null): ProviderDraft => ({
  kind: p?.kind ?? "ollama",
  base_url: p?.base_url ?? ollamaDefault,
  model: p?.model ?? "",
  key: undefined,
  version: p?.version ?? 0,
});

const toCapDraft = (st: CapStatus | undefined): CapDraft => ({
  monthly_tokens: st ? st.monthly_tokens || null : null,
  version: st?.version ?? 0,
});

const toMcpDraft = (s: McpSettings | undefined): McpSettings => ({
  mcp_enabled: !!s?.mcp_enabled,
  version: s?.version ?? 0,
});

// Ai is Settings › AI (spec 010, story 2): one provider, each feature switched on by itself after
// seeing what it would send, the monthly cap, this month's usage and the MCP server. Every editable
// setting on the screen shares one sticky SaveBar; nothing saves on change.
export default function Ai() {
  const { t } = useTranslation();
  const provider = useQuery({
    queryKey: ["ai", "provider"],
    queryFn: () => get<Provider>("/ai/provider").catch((e: unknown) => (e instanceof ApiError && e.status === 404 ? null : Promise.reject(e))),
  });
  const features = useQuery({ queryKey: ["ai", "features"], queryFn: () => get<Feature[]>("/ai/features") });
  const cap = useQuery({ queryKey: ["ai", "cap"], queryFn: () => get<CapStatus>("/ai/cap") });
  const settings = useQuery({ queryKey: ["settings"], queryFn: () => get<McpSettings>("/settings") });
  const learning = useQuery({
    queryKey: learningSettingsKey,
    queryFn: () => getLearningSettings().catch((e: unknown) => (e instanceof ApiError && e.status === 404 ? null : Promise.reject(e))),
  });
  const nights = useQuery({
    queryKey: nightsQueryKey,
    queryFn: () => listNights().catch(() => null),
  });

  if (provider.isPending) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  // A failed read is not "no provider": the form would offer to create one over the real one.
  if (provider.isError && provider.data === undefined) {
    return (
      <SettingsFrame area="ai" description={t("ai.intro")}>
        <LoadFailed query={provider} />
      </SettingsFrame>
    );
  }
  return (
    <SettingsFrame area="ai" description={t("ai.intro")}>
      <AiForm
        provider={provider.data ?? null}
        features={features.data ?? []}
        cap={cap.data}
        settings={settings.data}
        learning={learning.data ?? undefined}
        nights={nights.data ?? undefined}
      />
    </SettingsFrame>
  );
}

function AiForm({
  provider,
  features,
  cap,
  settings,
  learning,
  nights,
}: {
  provider: Provider | null;
  features: Feature[];
  cap: CapStatus | undefined;
  settings: McpSettings | undefined;
  learning: LearningSettings | undefined;
  nights: NightsResponse | undefined;
}) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const now = useNow();
  const qc = useQueryClient();
  const ids = { provider: useId(), features: useId(), hosts: useId(), learning: useId(), cap: useId(), mcp: useId() };

  // Provider draft
  const reloadProvider = async () => {
    const fresh = await get<Provider>("/ai/provider").catch((e: unknown) => (e instanceof ApiError && e.status === 404 ? null : Promise.reject(e)));
    qc.setQueryData<Provider | null>(["ai", "provider"], fresh);
    return toProviderDraft(fresh);
  };
  const provForm = useForm(toProviderDraft(provider), reloadProvider, t("common.network_error"), (field, d) => field !== "key" || d.kind === "openai");
  const { dirty: provDirty, conflict: provConflict, reset: resetProv } = provForm;
  useEffect(() => {
    if (!provDirty && !provConflict) resetProv(toProviderDraft(provider));
  }, [provider, provDirty, provConflict, resetProv]);
  const [tested, setTested] = useState<TestResult | null>(null);
  const [provActionBusy, setProvActionBusy] = useState(false);
  const [provActionError, setProvActionError] = useState<string | null>(null);
  const [removing, setRemoving] = useState(false);

  // Feature drafts (keyed by feature name; absent means unchanged from server)
  const [featureDrafts, setFeatureDrafts] = useState<Record<string, FeatureDraft>>({});
  const [featureErrors, setFeatureErrors] = useState<Record<string, string>>({});
  const [savingFeatures, setSavingFeatures] = useState(false);

  // Monthly cap draft
  const reloadCap = async () => {
    const fresh = await get<CapStatus>("/ai/cap");
    qc.setQueryData<CapStatus>(["ai", "cap"], fresh);
    return toCapDraft(fresh);
  };
  const capForm = useForm(toCapDraft(cap), reloadCap, t("common.network_error"));
  const { dirty: capDirtyRaw, conflict: capConflict, reset: resetCap } = capForm;
  useEffect(() => {
    if (cap && !capDirtyRaw && !capConflict) resetCap(toCapDraft(cap));
  }, [cap, capDirtyRaw, capConflict, resetCap]);

  // MCP server draft
  const reloadMcp = async () => {
    const fresh = await get<McpSettings>("/settings");
    qc.setQueryData<McpSettings>(["settings"], (old) => (old ? { ...old, ...fresh } : fresh));
    return toMcpDraft(fresh);
  };
  const mcpForm = useForm(toMcpDraft(settings), reloadMcp, t("common.network_error"));
  const { dirty: mcpDirtyRaw, conflict: mcpConflict, reset: resetMcp } = mcpForm;
  useEffect(() => {
    if (settings && !mcpDirtyRaw && !mcpConflict) resetMcp(toMcpDraft(settings));
  }, [settings, mcpDirtyRaw, mcpConflict, resetMcp]);

  // Learning mode draft
  const reloadLearning = async () => {
    const fresh = await getLearningSettings();
    qc.setQueryData<LearningSettings>(learningSettingsKey, fresh);
    return toLearningDraft(fresh);
  };
  const learningForm = useForm(toLearningDraft(learning), reloadLearning, t("common.network_error"));
  const { dirty: learningDirtyRaw, conflict: learningConflict, reset: resetLearning } = learningForm;
  useEffect(() => {
    if (learning && !learningDirtyRaw && !learningConflict) resetLearning(toLearningDraft(learning));
  }, [learning, learningDirtyRaw, learningConflict, resetLearning]);

  const [saved, setSaved] = useState(false);

  const draftOf = (x: Feature): FeatureDraft => featureDrafts[x.feature] ?? { enabled: x.enabled, model: x.model, raw_metrics: x.raw_metrics };
  const editFeature = (x: Feature, patchVal: Partial<FeatureDraft>) => {
    setSaved(false);
    setFeatureErrors((prev) => {
      if (!(x.feature in prev)) return prev;
      return Object.fromEntries(Object.entries(prev).filter(([k]) => k !== x.feature));
    });
    setFeatureDrafts((prev) => {
      const next: FeatureDraft = { ...draftOf(x), ...patchVal };
      if (next.enabled === x.enabled && next.model === x.model && next.raw_metrics === x.raw_metrics) {
        return Object.fromEntries(Object.entries(prev).filter(([k]) => k !== x.feature));
      }
      return { ...prev, [x.feature]: next };
    });
  };

  const dirtyFeatures = features.filter((x) => {
    const d = featureDrafts[x.feature];
    return !!d && (d.enabled !== x.enabled || d.model !== x.model || d.raw_metrics !== x.raw_metrics);
  });
  const capDirty = !!cap && capForm.dirty;
  const mcpDirty = !!settings && mcpForm.dirty;
  const learningDirty = learningForm.dirty;
  const learningValid = !learningDirty || Object.keys(validateLearningDraft(learningForm.draft)).length === 0;
  const dirty = provForm.dirty || dirtyFeatures.length > 0 || learningDirty || capDirty || mcpDirty;
  const saving = provForm.saving || savingFeatures || learningForm.saving || capForm.saving || mcpForm.saving;
  const leave = useUnsaved(dirty);

  const changes: string[] = [
    ...provForm.changes({
      kind: t("ai.kind"),
      base_url: t("ai.base_url"),
      model: t("ai.model"),
      key: t("ai.key"),
    }),
    ...dirtyFeatures.flatMap((x) => {
      const d = draftOf(x);
      const name = t("ai.feature." + x.feature);
      const out: string[] = [];
      if (d.enabled !== x.enabled) out.push(name);
      if (d.model !== x.model) out.push(t("ai.feature_model", { feature: name }));
      if (d.raw_metrics !== x.raw_metrics) out.push(t("ai.feature_raw_metrics", { feature: name }));
      return out;
    }),
    ...(learningDirty
      ? learningForm.changes({
          enabled: t("learning.switch_label"),
          hour: t("learning.hour"),
          weekday: t("learning.weekday"),
          max_tokens: t("learning.max_tokens"),
          guidance: t("learning.guidance"),
        })
      : []),
    ...(capDirty ? capForm.changes({ monthly_tokens: t("ai.cap_field") }) : []),
    ...(mcpDirty ? mcpForm.changes({ mcp_enabled: t("ai.mcp_on") }) : []),
  ];

  const editLearning = <K extends keyof LearningDraft>(k: K, v: LearningDraft[K]) => {
    setSaved(false);
    learningForm.set(k, v);
  };

  const editProv = <K extends keyof ProviderDraft>(k: K, v: ProviderDraft[K]) => {
    setSaved(false);
    setTested(null);
    setProvActionError(null);
    provForm.set(k, v);
  };

  const testProvider = async () => {
    setProvActionBusy(true);
    setProvActionError(null);
    setTested(null);
    try {
      setTested(await post<TestResult>("/ai/provider/test", providerBody(provForm.draft, provider?.kind)));
    } catch (e) {
      const placed = placeError(e, t("common.network_error"));
      setProvActionError(Object.values(placed.fields)[0] ?? placed.form);
    } finally {
      setProvActionBusy(false);
    }
  };

  const removeProvider = async () => {
    setRemoving(false);
    setProvActionBusy(true);
    setProvActionError(null);
    setTested(null);
    try {
      if (provider) await del("/ai/provider", { ifMatch: provider.version });
      resetProv(toProviderDraft(null));
      await qc.invalidateQueries({ queryKey: ["ai"] });
    } catch (e) {
      setProvActionError(placeError(e, t("common.network_error")).form);
    } finally {
      setProvActionBusy(false);
    }
  };

  const saveAll = async (ev: FormEvent) => {
    ev.preventDefault();
    if (!learningValid) return;
    setSaved(false);
    let allOk = true;

    if (provForm.dirty) {
      const ok = await provForm.submit(async (draft) => {
        const out = await put<Provider>("/ai/provider", providerBody(draft, provider?.kind), draft.version > 0 ? { ifMatch: draft.version } : {});
        qc.setQueryData<Provider | null>(["ai", "provider"], out);
        void qc.invalidateQueries({ queryKey: ["ai"] });
        return toProviderDraft(out);
      });
      if (!ok) allOk = false;
    }

    if (dirtyFeatures.length > 0) {
      setSavingFeatures(true);
      const nextErrors: Record<string, string> = {};
      const savedFeatures = new Set<string>();
      for (const x of dirtyFeatures) {
        const d = draftOf(x);
        const body: Partial<Feature> = {};
        if (d.enabled !== x.enabled) body.enabled = d.enabled;
        if (d.model !== x.model) body.model = d.model;
        if (d.raw_metrics !== x.raw_metrics) body.raw_metrics = d.raw_metrics;
        try {
          const out = await put<Feature>(`/ai/features/${x.feature}`, body, { ifMatch: x.version });
          savedFeatures.add(x.feature);
          qc.setQueryData<Feature[]>(["ai", "features"], (old) => old?.map((item) => (item.feature === out.feature ? out : item)));
        } catch (e) {
          nextErrors[x.feature] = e instanceof ApiError ? e.message : t("common.network_error");
          allOk = false;
        }
      }
      setFeatureDrafts(Object.fromEntries(Object.entries(featureDrafts).filter(([name]) => !savedFeatures.has(name))));
      setFeatureErrors(nextErrors);
      void qc.invalidateQueries({ queryKey: ["ai", "features"] });
      setSavingFeatures(false);
    }

    if (learningDirty) {
      const ok = await learningForm.submit(async (draft) => {
        const out = await saveLearningSettings(learningBody(draft), draft.version);
        qc.setQueryData<LearningSettings>(learningSettingsKey, out);
        void qc.invalidateQueries({ queryKey: nightsQueryKey });
        return toLearningDraft(out);
      });
      if (!ok) allOk = false;
    }

    if (capDirty && cap) {
      const ok = await capForm.submit(async (draft) => {
        const out = await put<CapStatus>("/ai/cap", capBody(draft.monthly_tokens), { ifMatch: draft.version });
        qc.setQueryData<CapStatus>(["ai", "cap"], out);
        void qc.invalidateQueries({ queryKey: ["ai"] });
        return toCapDraft(out);
      });
      if (!ok) allOk = false;
    }

    if (mcpDirty && settings) {
      const ok = await mcpForm.submit(async (draft) => {
        const out = await patch<McpSettings>("/settings", { mcp_enabled: draft.mcp_enabled }, { ifMatch: draft.version });
        const fresh = out && typeof out.version === "number" ? out : { mcp_enabled: draft.mcp_enabled, version: draft.version + 1 };
        qc.setQueryData<McpSettings>(["settings"], (old) => (old ? { ...old, ...fresh } : fresh));
        void qc.invalidateQueries({ queryKey: ["settings"] });
        void qc.invalidateQueries({ queryKey: ["ai", "status"] });
        return toMcpDraft(fresh);
      });
      if (!ok) allOk = false;
    }

    if (allOk) setSaved(true);
  };

  const discard = () => {
    setSaved(false);
    setTested(null);
    setProvActionError(null);
    provForm.revert();
    setFeatureDrafts({});
    setFeatureErrors({});
    learningForm.revert();
    capForm.revert();
    mcpForm.revert();
  };

  const pd = provForm.draft;
  const endpoint = window.location.origin + "/api/v1/mcp";
  const n = (v: number) => v.toLocaleString(i18n.language);
  const resetDate = cap ? dayTime(cap.resets_at, i18n.language, tz, now) : "";
  const exactReset = cap ? stamp(cap.resets_at, i18n.language, tz) : "";

  return (
    <form onSubmit={(ev) => void saveAll(ev)} aria-label={t("settings.area.ai.title")}>
      <fieldset className={f.sections} disabled={saving}>
        <section className={f.section} aria-labelledby={ids.provider}>
          <div className={f.about}>
            <h2 id={ids.provider}>{t("ai.provider")}</h2>
            <p>{t("ai.provider_explain")}</p>
          </div>
          <div className={`${f.form} ${f.box}`}>
            {provForm.conflict && (
              <Conflict
                mine={pd}
                theirs={provForm.conflict}
                label={(k) => {
                  const labels: Record<string, string> = { kind: t("ai.kind"), base_url: t("ai.base_url"), model: t("ai.model"), key: t("ai.key") };
                  return labels[k] ?? k;
                }}
                onReload={provForm.takeTheirs}
                onOverwrite={provForm.keepMine}
              />
            )}
            <Select
              label={t("ai.kind")}
              value={pd.kind}
              onChange={(v) => {
                editProv("kind", v as Kind);
                if (v === "ollama" && !pd.base_url) editProv("base_url", ollamaDefault);
              }}
              options={[
                { value: "ollama", label: t("ai.kind_ollama") },
                { value: "openai", label: t("ai.kind_openai") },
              ]}
              hint={t("ai.kind_hint_" + pd.kind)}
            />
            <TextField
              label={t("ai.base_url")}
              value={pd.base_url}
              onChange={(v) => editProv("base_url", v)}
              error={provForm.errors.base_url}
              example={pd.kind === "ollama" ? ollamaDefault : "https://api.example.com/v1"}
              spellCheck={false}
            />
            <TextField
              label={t("ai.model")}
              value={pd.model}
              onChange={(v) => editProv("model", v)}
              error={provForm.errors.model}
              example={pd.kind === "ollama" ? "llama3.2" : "gpt-4.1-mini"}
              spellCheck={false}
            />
            {pd.kind === "openai" && (
              <SecretField label={t("ai.key")} hint={t("ai.key_hint")} hasSecret={!!provider?.key_set} value={pd.key} onChange={(v) => editProv("key", v)} error={provForm.errors.key} removable={false} />
            )}
            {(provForm.formError || provActionError) && (
              <p className={f.error} role="alert">
                {provForm.formError ?? provActionError}
              </p>
            )}
            {tested && (
              <p className={f.ok} role="status">
                {t("ai.tested", { model: tested.model, ms: tested.duration_ms, tokens: tested.tokens_in + tested.tokens_out })}
              </p>
            )}
            <div className={f.buttons}>
              <button type="button" className={f.secondary} aria-busy={provActionBusy} disabled={provActionBusy} onClick={() => void testProvider()}>
                {t("ai.test")}
              </button>
              {provider && (
                <button type="button" className={f.secondary} aria-busy={provActionBusy} disabled={provActionBusy} onClick={() => setRemoving(true)}>
                  {t("ai.remove")}
                </button>
              )}
            </div>
          </div>
        </section>

        <section className={f.section} aria-labelledby={ids.features}>
          <div className={f.about}>
            <h2 id={ids.features}>{t("ai.features")}</h2>
            <p>{t("ai.features_explain")}</p>
          </div>
          <div className={`${f.form} ${f.box}`}>
            <p className={f.hint}>{t("ai.feature_model_hint")}</p>
            <p className={f.hint}>
              {t("ai.raw_metrics")} — {t("ai.raw_metrics_hint")}
            </p>
            {features.map((x) => (
              <FeatureRow
                key={x.feature}
                feature={x}
                draft={draftOf(x)}
                provider={provider}
                error={featureErrors[x.feature]}
                onChange={(patchVal) => editFeature(x, patchVal)}
              />
            ))}
          </div>
        </section>

        <HostAccessSection id={ids.hosts} />

        <LearningSection
          id={ids.learning}
          featuresId={ids.features}
          form={learningForm}
          nights={nights}
          onEdit={editLearning}
        />

        {cap && (
          <section className={f.section} aria-labelledby={ids.cap}>
            <div className={f.about}>
              <h2 id={ids.cap}>{t("ai.cap")}</h2>
              <p>{t("ai.cap_explain")}</p>
            </div>
            <div className={`${f.form} ${f.box}`}>
              {capForm.conflict && (
                <Conflict
                  mine={capForm.draft}
                  theirs={capForm.conflict}
                  label={(k) => (k === "monthly_tokens" ? t("ai.cap_field") : k)}
                  onReload={capForm.takeTheirs}
                  onOverwrite={capForm.keepMine}
                />
              )}
              <div className={c.capBlock} data-state={cap.state}>
                <p className={c.capValue}>
                  {cap.monthly_tokens > 0
                    ? t("ai.cap_used", { used: n(cap.used), cap: n(cap.monthly_tokens), percent: cap.percent })
                    : t("ai.cap_used_none", { used: n(cap.used) })}
                </p>
                {cap.monthly_tokens > 0 && (
                  <div
                    className={c.meter}
                    role="meter"
                    aria-label={t("ai.cap_meter")}
                    aria-valuemin={0}
                    aria-valuemax={cap.monthly_tokens}
                    aria-valuenow={Math.min(cap.used, cap.monthly_tokens)}
                    aria-valuetext={t("ai.cap_used", { used: n(cap.used), cap: n(cap.monthly_tokens), percent: cap.percent })}
                  >
                    <span style={{ width: `${capFill(cap)}%` }} />
                    <i style={{ left: `${capWarnAt}%` }} />
                  </div>
                )}
                {cap.state === "warning" && (
                  <p className={f.error} role="status">
                    {t("ai.cap_warning", { percent: cap.percent, date: resetDate })}
                  </p>
                )}
                {cap.state === "reached" && (
                  <p className={f.error} role="alert">
                    {t("ai.cap_reached", { date: resetDate })}
                  </p>
                )}
                <p className={f.hint} title={exactReset}>
                  {t("ai.cap_resets", { date: resetDate })}
                </p>
              </div>
              <NumberField
                label={t("ai.cap_field")}
                hint={t("ai.cap_hint")}
                value={capForm.draft.monthly_tokens}
                onChange={(v) => {
                  setSaved(false);
                  capForm.set("monthly_tokens", v);
                }}
                min={0}
                step={1}
                example="2000000"
                error={capForm.errors.monthly_tokens ?? capForm.formError ?? undefined}
              />
            </div>
          </section>
        )}

        <UsageTable />

        <section className={f.section} aria-labelledby={ids.mcp}>
          <div className={f.about}>
            <h2 id={ids.mcp}>{t("ai.mcp")}</h2>
            <p>{t("ai.mcp_explain")}</p>
          </div>
          <div className={`${f.form} ${f.box}`}>
            {mcpForm.conflict && (
              <Conflict
                mine={mcpForm.draft}
                theirs={mcpForm.conflict}
                label={(k) => (k === "mcp_enabled" ? t("ai.mcp_on") : k)}
                onReload={mcpForm.takeTheirs}
                onOverwrite={mcpForm.keepMine}
              />
            )}
            <ChoiceRow
              label={t("ai.mcp_on")}
              hint={t("ai.mcp_on_hint")}
              checked={mcpForm.draft.mcp_enabled}
              onChange={(v) => {
                setSaved(false);
                mcpForm.set("mcp_enabled", v);
              }}
            />
            {mcpForm.formError && (
              <p className={f.error} role="alert">
                {mcpForm.formError}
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
          </div>
        </section>
      </fieldset>
      <SaveBar dirty={dirty} canSave={learningValid} saving={saving} saved={saved} changes={changes} onDiscard={discard} />
      <Confirm
        open={removing}
        title={t("ai.remove_title")}
        consequences={[t("ai.remove_features"), t("ai.remove_keeps")]}
        action={t("ai.remove")}
        danger
        onConfirm={() => void removeProvider()}
        onCancel={() => setRemoving(false)}
      />
      {leave}
    </form>
  );
}

function FeatureRow({
  feature,
  draft,
  provider,
  error,
  onChange,
}: {
  feature: Feature;
  draft: FeatureDraft;
  provider: Provider | null;
  error?: string;
  onChange: (patch: Partial<FeatureDraft>) => void;
}) {
  const { t } = useTranslation();
  const [shown, setShown] = useState<unknown>(null);
  const [example, setExample] = useState(false);
  // What the raw-metrics switch said when the request was shown: the request holds those metrics or
  // not, so a preview covers only the setting it was made with.
  const [previewedRaw, setPreviewedRaw] = useState<boolean | null>(null);
  const previewed = previewedRaw === draft.raw_metrics;
  const [previewError, setPreviewError] = useState<string | null>(null);
  const state = switchState(provider, feature, previewed);
  const name = t("ai.feature." + feature.feature);

  const preview = async () => {
    setPreviewError(null);
    try {
      const p = await get<{ example: boolean; request: unknown }>(`/ai/features/${feature.feature}/preview?raw_metrics=${draft.raw_metrics}`);
      setShown(p.request);
      setExample(p.example);
      setPreviewedRaw(draft.raw_metrics);
    } catch (e) {
      setPreviewError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };

  return (
    <div className={`${f.field} ${f.full}`} data-feature={feature.feature}>
      <ChoiceRow
        label={name}
        hint={t("ai.feature_explain." + feature.feature) + (state === "ready" ? "" : " " + t("ai.switch_" + state))}
        checked={draft.enabled}
        onChange={(on) => {
          if (state === "ready" || !on) onChange({ enabled: on });
        }}
      />
      <TextField label={t("ai.feature_model", { feature: name })} value={draft.model} onChange={(v) => onChange({ model: v })} example={provider?.model || undefined} spellCheck={false} />
      {/* a question or a conversation is not an incident: no raw metrics (specs 072, 109) */}
      {feature.feature !== "promql_assist" && feature.feature !== "agent" && (
        <ChoiceRow
          label={t("ai.raw_metrics")}
          checked={draft.raw_metrics}
          // A feature about to be switched on goes back off: its request changed since it was shown.
          onChange={(v) => onChange(draft.enabled && !feature.enabled ? { raw_metrics: v, enabled: false } : { raw_metrics: v })}
        />
      )}
      {(error || previewError) && (
        <p className={f.error} role="alert">
          {error ?? previewError}
        </p>
      )}
      <div className={f.buttons}>
        <button type="button" className={f.secondary} onClick={() => void preview()}>
          {t("ai.preview")}
        </button>
      </div>
      {shown !== null && previewed && (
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

function UsageTable() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const now = useNow();
  const id = useId();
  const usage = useQuery({ queryKey: ["ai", "usage"], queryFn: () => get<Usage>("/ai/usage") });
  const rows = usage.data?.features ?? [];
  const sum = totals(rows);
  const n = (v: number) => v.toLocaleString(i18n.language);
  const last = usage.data?.last_failure;
  const noCalls = usage.isSuccess && sum.calls === 0 && sum.failed === 0 && sum.skipped === 0 && sum.tokens_in === 0 && sum.tokens_out === 0;
  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("ai.usage")}</h2>
        <p>{t("ai.usage_explain")}</p>
      </div>
      <div className={`${f.box} ${c.calendarWrap}`} tabIndex={0} role="region" aria-labelledby={id}>
        {noCalls ? (
          <Empty inPanel className={f.full}>
            {t("ai.usage_none")}
          </Empty>
        ) : (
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
                  <th scope="row" className={c.usageName}>
                    {t("ai.feature." + r.feature)}
                  </th>
                  <td className={r.calls === 0 ? `${c.usageNum} ${c.zero}` : c.usageNum}>{n(r.calls)}</td>
                  <td className={r.failed === 0 ? `${c.usageNum} ${c.zero}` : c.usageNum}>{n(r.failed)}</td>
                  <td className={r.skipped === 0 ? `${c.usageNum} ${c.zero}` : c.usageNum}>{n(r.skipped)}</td>
                  <td className={r.tokens_in === 0 && r.tokens_out === 0 ? `${c.usageNum} ${c.zero}` : c.usageNum}>
                    {t("ai.tokens", { in: n(r.tokens_in), out: n(r.tokens_out) })}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {last && (
          <p className={last.failing_since ? f.error : f.hint} title={stamp(last.failing_since || last.at, i18n.language, tz)}>
            {last.failing_since
              ? t("ai.failing", { reason: t("ai.reason." + last.reason, { defaultValue: last.reason }), since: dayTime(last.failing_since, i18n.language, tz, now) })
              : t("ai.last_failure", { reason: t("ai.reason." + last.reason, { defaultValue: last.reason }), at: dayTime(last.at, i18n.language, tz, now) })}
          </p>
        )}
      </div>
    </section>
  );
}

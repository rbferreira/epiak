// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, del, get, patch, post } from "../../api/client";
import { Empty } from "../../components/Empty";
import { LoadFailed } from "../../components/LoadFailed";
import { ChoiceRow } from "../../forms/ChoiceRow";
import { Confirm } from "../../forms/Confirm";
import { Conflict } from "../../forms/Conflict";
import { Select, TextField } from "../../forms/fields";
import { useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import s from "../../forms/Forms.module.css";
import f from "../Form.module.css";
import h from "../Host.module.css";
import { labelsText, parseLabels, parsePorts, portsText, type DiscoveryRange, type DiscoveryRule } from "../discovery-data";

const message = (e: unknown, fallback: string) => (e instanceof ApiError ? e.message : fallback);

// The packages a host can be given (spec 005): the choices of the host page.
const hostPackages = ["linux", "windows"] as const;
const LABELS_EXAMPLE = "role=server";

// DiscoveryRules is the rules section of Settings › Discovery (spec 066, ADR-0018): optional rules an
// administrator writes. After each scan a rule makes the host for the devices it matches, through
// the same path as "Add as host", with the package and labels written here.
export function DiscoveryRules() {
  const { t } = useTranslation();
  const rules = useQuery({ queryKey: ["discovery-rules"], queryFn: () => get<{ rules: DiscoveryRule[] }>("/discovery/rules") });
  const ranges = useQuery({ queryKey: ["discovery-ranges"], queryFn: () => get<{ ranges: DiscoveryRange[] }>("/discovery/ranges") });
  const [adding, setAdding] = useState(false);
  const list = ranges.data?.ranges ?? [];
  return (
    <section className={f.section} aria-labelledby="discovery-rules">
      <div className={f.about}>
        <h2 id="discovery-rules">{t("discovery.rules_title")}</h2>
        <p>{t("discovery.rules_explain")}</p>
      </div>
      <div className={f.form}>
        <LoadFailed query={rules} />
        {rules.isSuccess && rules.data.rules.length === 0 && !adding ? (
          <Empty
            action={
              <button type="button" className={f.secondary} onClick={() => setAdding(true)}>
                {t("discovery.add_rule")}
              </button>
            }
          >
            {t("discovery.no_rules")}
          </Empty>
        ) : (
          <>
            {(rules.data?.rules ?? []).length > 0 && (
              <ul className={h.list}>
                {(rules.data?.rules ?? []).map((r) => (
                  <RuleRow key={`${r.id}-${r.version}`} rule={r} ranges={list} />
                ))}
              </ul>
            )}
            {adding ? (
              <RuleForm rule={null} ranges={list} onDone={() => setAdding(false)} />
            ) : (
              <div className={f.buttons}>
                <button type="button" className={f.secondary} onClick={() => setAdding(true)}>
                  {t("discovery.add_rule")}
                </button>
              </div>
            )}
          </>
        )}
      </div>
    </section>
  );
}

// RuleRow is one rule: what it matches, how many hosts it made, and a way to change it.
function RuleRow({ rule: r, ranges }: { rule: DiscoveryRule; ranges: DiscoveryRange[] }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const what = [
    r.range ? t("discovery.rule_range", { name: r.range }) : "",
    r.ports.length > 0 ? t("discovery.rule_ports", { ports: portsText(r.ports) }) : "",
    r.vendor ? t("discovery.rule_vendor", { vendor: r.vendor }) : "",
  ].filter(Boolean);
  return (
    <li>
      <strong className={h.mono}>{r.name}</strong>
      <span className={h.mono}>{t("discovery.rule_matches", { what: what.join(" · ") })}</span>
      <span className={h.muted}>
        {r.package ? t("found.package_" + r.package, { defaultValue: r.package }) : t("discovery.no_package")}
        {" · "}
        {t("discovery.rule_hosts", { count: r.hosts })}
        {!r.enabled && ` · ${t("discovery.rule_off")}`}
      </span>
      {!open && (
        <span className={f.buttons}>
          <button type="button" className={f.secondary} onClick={() => setOpen(true)}>
            {t("checkform.edit")}
          </button>
        </span>
      )}
      {open && <RuleForm rule={r} ranges={ranges} onDone={() => setOpen(false)} />}
    </li>
  );
}

interface RuleDraft {
  name: string;
  range_id: string; // "" is any range
  ports: string;
  vendor: string;
  package: string;
  labels: string;
  enabled: boolean;
  version: number;
}

const toDraft = (r: DiscoveryRule | null): RuleDraft => ({
  name: r?.name ?? "",
  range_id: r?.range_id != null ? String(r.range_id) : "",
  ports: portsText(r?.ports ?? []),
  vendor: r?.vendor ?? "",
  package: r?.package ?? "",
  labels: labelsText(r?.labels ?? {}),
  enabled: r?.enabled ?? true,
  version: r?.version ?? 0,
});

// RuleForm writes a rule (rule null) or changes one.
function RuleForm({ rule, ranges, onDone }: { rule: DiscoveryRule | null; ranges: DiscoveryRange[]; onDone: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const path = rule ? `/discovery/rules/${rule.id}` : "/discovery/rules";
  const reload = async () => toDraft((await get<{ rules: DiscoveryRule[] }>("/discovery/rules")).rules.find((x) => x.id === rule?.id) ?? null);
  const form = useForm(toDraft(rule), reload, t("common.network_error"));
  const leave = useUnsaved(form.dirty);
  const d = form.draft;
  const [removing, setRemoving] = useState(false);
  const [removeError, setRemoveError] = useState<string | null>(null);
  const [badInput, setBadInput] = useState<{ ports?: string; labels?: string }>({});

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const ports = parsePorts(d.ports);
    const labels = parseLabels(d.labels);
    if (ports.bad || labels.bad) {
      setBadInput({ ports: ports.bad ? t("discovery.extra_ports_bad") : undefined, labels: labels.bad ? t("discovery.labels_bad") : undefined });
      return;
    }
    setBadInput({});
    const ok = await form.submit(async (draft) => {
      const body = {
        name: draft.name,
        range_id: draft.range_id === "" ? null : Number(draft.range_id),
        ports: ports.ports,
        vendor: draft.vendor,
        package: draft.package,
        labels: labels.labels,
        enabled: draft.enabled,
      };
      const saved = rule ? await patch<DiscoveryRule>(path, body, { ifMatch: draft.version }) : await post<DiscoveryRule>(path, body);
      return toDraft(saved);
    });
    if (ok) {
      await qc.invalidateQueries({ queryKey: ["discovery-rules"] });
      onDone();
    }
  };
  const remove = async () => {
    try {
      await del(path, { ifMatch: d.version });
      await qc.invalidateQueries({ queryKey: ["discovery-rules"] });
      onDone();
    } catch (e) {
      setRemoveError(message(e, t("common.network_error")));
    }
  };

  return (
    <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={rule ? t("discovery.edit_rule", { name: rule.name }) : t("discovery.add_rule")}>
      {form.conflict && <Conflict mine={d} theirs={form.conflict} label={(k) => t("discovery.field_" + k)} onReload={form.takeTheirs} onOverwrite={form.keepMine} />}
      <TextField label={t("discovery.field_name")} example="ssh-in-the-lab" value={d.name} onChange={(v) => form.set("name", v)} error={form.errors.name} spellCheck={false} />
      <Select
        label={t("discovery.field_range_id")}
        value={d.range_id}
        onChange={(v) => form.set("range_id", v)}
        error={form.errors.range_id}
        options={[{ value: "", label: t("discovery.range_any") }, ...ranges.map((x) => ({ value: String(x.id), label: `${x.name} (${x.cidr})` }))]}
      />
      <TextField
        label={t("discovery.field_ports")}
        hint={t("discovery.ports_hint")}
        example="22, 443"
        value={d.ports}
        onChange={(v) => form.set("ports", v)}
        error={badInput.ports ?? form.errors.ports}
        spellCheck={false}
      />
      <TextField label={t("discovery.field_vendor")} hint={t("discovery.vendor_hint")} example="raspberry" value={d.vendor} onChange={(v) => form.set("vendor", v)} error={form.errors.vendor} spellCheck={false} />
      <Select
        label={t("discovery.field_package")}
        value={d.package}
        onChange={(v) => form.set("package", v)}
        error={form.errors.package}
        options={[{ value: "", label: t("discovery.no_package") }, ...hostPackages.map((p) => ({ value: p, label: t("found.package_" + p) }))]}
      />
      <label className={f.field}>
        <span>{t("discovery.field_labels")}</span>
        <textarea rows={3} value={d.labels} onChange={(e) => form.set("labels", e.target.value)} spellCheck={false} aria-describedby="rule-labels-hint" />
        <span className={f.hint} id="rule-labels-hint">
          {t("discovery.labels_hint")} <span className={s.example}>{LABELS_EXAMPLE}</span>
        </span>
        {(badInput.labels ?? form.errors.labels) && (
          <span className={s.fieldError} role="alert">
            {badInput.labels ?? form.errors.labels}
          </span>
        )}
      </label>
      <ChoiceRow label={t("discovery.field_enabled")} checked={d.enabled} onChange={(v) => form.set("enabled", v)} />
      {form.formError && (
        <p className={f.error} role="alert">
          {form.formError}
        </p>
      )}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={form.saving} disabled={form.saving || !form.dirty}>
          {rule ? t("form.save") : t("discovery.create_rule")}
        </button>
        <button
          type="button"
          className={f.secondary}
          onClick={() => {
            form.revert();
            onDone();
          }}
        >
          {rule ? t("form.discard") : t("common.cancel")}
        </button>
        {rule && (
          <button type="button" className={`${f.secondary} ${s.danger}`} onClick={() => setRemoving(true)}>
            {t("discovery.remove_rule")}
          </button>
        )}
      </div>
      {rule && (
        <Confirm
          open={removing}
          title={t("discovery.remove_rule_title", { name: rule.name })}
          consequences={[t("discovery.remove_rule_kept")]}
          action={t("discovery.remove_rule")}
          danger
          error={removeError}
          onConfirm={() => void remove()}
          onCancel={() => setRemoving(false)}
        />
      )}
      {leave}
    </form>
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Trans, useTranslation } from "react-i18next";
import { get } from "../api/client";
import f from "./Form.module.css";
import s from "./CheckVantages.module.css";
import {
  SERVER,
  VANTAGE_FILE,
  VANTAGE_GUIDE,
  agentVantage,
  allowsText,
  canChooseVantage,
  policyWords,
  problemsOf,
  serverOnly,
  setVantage,
  sortAgents,
  targetOf,
  type Rule,
  type VantageAgent,
  type VantageDraft,
  type VantageWarning,
} from "./checkVantagesModel";

export const vantageAgentsKey = ["agents", "vantages"] as const;

// useVantageAgents reads the agents that could run checks, and what each one's host allows.
export const useVantageAgents = () => useQuery({ queryKey: vantageAgentsKey, queryFn: () => get<VantageAgent[]>("/agents/vantages") });

interface Props {
  draft: VantageDraft;
  value: string[];
  rule: Rule;
  onChange: (vantages: string[], rule: Rule) => void;
  warnings: VantageWarning[];
  error?: string;
  ruleError?: string;
}

// CheckVantages is the "Run from" part of the check editor (spec 092, FR-030). A check runs from
// the Epiak server alone unless someone chooses otherwise, and then this is one quiet line. An
// agent is offered with what its host allows, and a chosen one that cannot run this check says so
// before saving. What an agent allows is its host's file: nothing here edits it.
export function CheckVantages({ draft, value, rule, onChange, warnings, error, ruleError }: Props) {
  const { t } = useTranslation();
  const q = useVantageAgents();
  const [open, setOpen] = useState(!serverOnly(value));
  if (!canChooseVantage(draft.type) || q.isPending) return null;
  // A list that failed is not an empty one: "install the agent there" would be a false answer.
  if (q.isError && !q.data) {
    return (
      <p className={s.quiet} role="alert">
        {t("common.load_failed")}
      </p>
    );
  }
  const agents = sortAgents(q.data ?? []);
  if (agents.length === 0 && serverOnly(value)) {
    return (
      <p className={s.quiet}>
        <Trans i18nKey="vantage.no_agents" values={{ file: VANTAGE_FILE, guide: VANTAGE_GUIDE }} components={{ code: <code /> }} />
      </p>
    );
  }
  if (!open) {
    return (
      <div className={s.collapsed}>
        <span>{t("vantage.only_server")}</span>
        <button type="button" className={f.secondary} aria-expanded={false} onClick={() => setOpen(true)}>
          {t("vantage.change")}
        </button>
      </div>
    );
  }

  const target = targetOf(draft).host || t("vantage.this_target");
  const port = targetOf(draft).port;
  const toggle = (v: string, on: boolean) => {
    const next = setVantage(value, v, on);
    if (next.length > 0) onChange(next, rule);
  };

  return (
    <>
      <fieldset className={s.group}>
        <legend className={s.legend}>{t("vantage.title")}</legend>
        <p className={s.hint}>{t("vantage.hint")}</p>
        <ul className={s.options}>
          <li className={s.option}>
            <input
              id="vantage-server"
              type="checkbox"
              checked={value.includes(SERVER)}
              disabled={value.length === 1 && value[0] === SERVER}
              aria-describedby="vantage-server-detail"
              onChange={(e) => toggle(SERVER, e.target.checked)}
            />
            <label htmlFor="vantage-server" className={s.name}>
              {t("vantage.server")}
            </label>
            <span id="vantage-server-detail" className={s.detail}>
              {t("vantage.server_explain")}
            </span>
          </li>
          {agents.map((a) => {
            const v = agentVantage(a.host);
            const id = "vantage-agent-" + a.host;
            const chosen = value.includes(v);
            const problems = chosen ? problemsOf(a, draft, warnings) : [];
            const words = policyWords(a.policy);
            return (
              <li key={a.host} className={s.option}>
                <input
                  id={id}
                  type="checkbox"
                  checked={chosen}
                  disabled={(!a.eligible && !chosen) || (chosen && value.length === 1)}
                  aria-describedby={id + "-detail"}
                  onChange={(e) => toggle(v, e.target.checked)}
                />
                <label htmlFor={id} className={s.name}>
                  {a.host}
                </label>
                <span id={id + "-detail"} className={s.detail}>
                  {a.eligible && words
                    ? allowsText(words, t)
                    : t("vantage.reason_" + (a.reason ?? "off"), { why: a.file_reason ?? "", file: VANTAGE_FILE })}
                  {a.eligible && !a.connected && ` · ${t("vantage.not_connected")}`}
                </span>
                {problems.length > 0 && (
                  <ul className={s.problems} aria-live="polite">
                    {problems.map((p) => (
                      <li key={p.code} data-blocks={p.blocks}>
                        <b>{t(p.blocks ? "vantage.label_refused" : "vantage.label_warning")}</b>
                        {t("vantage.problem_" + p.code, { host: a.host, kind: draft.type, target, port, why: a.file_reason ?? "", file: VANTAGE_FILE })}
                      </li>
                    ))}
                  </ul>
                )}
              </li>
            );
          })}
        </ul>
        {error && (
          <p className={s.fieldError} role="alert">
            {error}
          </p>
        )}
        {agents.every((a) => !a.eligible) && (
          <p className={s.quiet}>
            <Trans i18nKey="vantage.none_eligible" values={{ file: VANTAGE_FILE, guide: VANTAGE_GUIDE }} components={{ code: <code /> }} />
          </p>
        )}
      </fieldset>
      {value.length >= 2 && (
        <fieldset className={s.rule}>
          <legend className={s.legend}>{t("vantage.rule")}</legend>
          {(["all", "any"] as const).map((r) => (
            <label key={r}>
              <input type="radio" name="vantage_rule" value={r} checked={rule === r} onChange={() => onChange(value, r)} />
              <strong>{t("vantage.rule_" + r)}</strong>
              <span>{t("vantage.rule_" + r + "_explain")}</span>
            </label>
          ))}
          {ruleError && (
            <p className={s.fieldError} role="alert">
              {ruleError}
            </p>
          )}
        </fieldset>
      )}
    </>
  );
}


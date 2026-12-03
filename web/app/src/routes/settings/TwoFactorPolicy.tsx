// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, get, put } from "../../api/client";
import { meKey, useMe } from "../../api/session";
import { twoFactorKey } from "../../components/TwoFactor";
import f from "../Form.module.css";
import type { Policy } from "./usersModel";

const policies: Policy[] = ["off", "admins", "everyone"];

export interface TwoFactorPolicyState {
  current: Policy | undefined;
  value: Policy | undefined;
  dirty: boolean;
  saving: boolean;
  error: string | null;
  saved: Policy | null; // the policy just saved on this screen, until the next choice
  set: (policy: Policy) => void;
  revert: () => void;
  save: () => Promise<boolean>;
}

// useTwoFactorPolicy reads and writes Settings › Server › Two-factor sign-in (spec 089, US5) so it
// saves through the screen's single SaveBar (spec 098, FR-007) instead of a second Save button.
// Requiring two-factor still needs it on the administrator's own account first and triggers
// re-authentication on PUT /settings/two-factor.
export function useTwoFactorPolicy(): TwoFactorPolicyState {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["two-factor-policy"], queryFn: () => get<{ policy: Policy }>("/settings/two-factor") });
  const [draft, setDraft] = useState<Policy | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState<Policy | null>(null);
  const current = q.data?.policy;
  const value = draft ?? current;
  const dirty = draft !== null && draft !== current;

  const set = (p: Policy) => {
    setError(null);
    setSaved(null);
    setDraft(p === current ? null : p);
  };
  const revert = () => {
    setError(null);
    setSaved(null);
    setDraft(null);
  };
  const save = async () => {
    if (!dirty || !draft) return true;
    setError(null);
    setSaving(true);
    try {
      const savedPolicy = draft;
      await put("/settings/two-factor", { policy: savedPolicy });
      qc.setQueryData<{ policy: Policy }>(["two-factor-policy"], { policy: savedPolicy });
      setDraft(null);
      setSaved(savedPolicy);
      void qc.invalidateQueries({ queryKey: ["two-factor-policy"] });
      void qc.invalidateQueries({ queryKey: meKey });
      void qc.invalidateQueries({ queryKey: twoFactorKey });
      return true;
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
      return false;
    } finally {
      setSaving(false);
    }
  };

  return { current, value, dirty, saving, error, saved, set, revert, save };
}

// TwoFactorPolicy is the two-factor sign-in section inside Settings › Server's form.
export function TwoFactorPolicy({ state, onChange }: { state: TwoFactorPolicyState; onChange: (p: Policy) => void }) {
  const { t } = useTranslation();
  const me = useMe().data;
  if (!state.current) return null;
  return (
    <section className={f.section} aria-labelledby="g-two-factor">
      <div className={f.about}>
        <h2 id="g-two-factor">{t("policy.title")}</h2>
        <p>{t("policy.explain")}</p>
      </div>
      <div className={`${f.form} ${f.box}`}>
        <fieldset className={f.choices}>
          <legend className={f.legend}>{t("policy.who")}</legend>
          {policies.map((p) => (
            <label key={p} className={f.choice}>
              <input type="radio" name="two-factor-policy" value={p} checked={state.value === p} onChange={() => onChange(p)} />
              <strong>{t("policy." + p)}</strong>
              <span>{t("policy." + p + "_explain")}</span>
            </label>
          ))}
        </fieldset>
        {state.current === "off" && <p className={f.hint}>{t("policy.recommended")}</p>}
        {state.value !== "off" && !me?.two_factor && (
          <p className={f.hint}>
            {t("policy.yours_first")} <Link to="/settings/me#security">{t("policy.set_up_mine")}</Link>
          </p>
        )}
        {state.saved === "off" && me?.role === "admin" && me.two_factor && (
          // What the choice does to the person choosing: they may now turn theirs off. Nothing was
          // turned off by the change itself (spec 110).
          <p className={f.hint} role="status">
            {t("policy.off_yours")} <Link to="/settings/me#security">{t("policy.turn_off_mine")}</Link>
          </p>
        )}
        {state.error && (
          <p className={f.bad} role="alert">
            {state.error}
          </p>
        )}
      </div>
    </section>
  );
}

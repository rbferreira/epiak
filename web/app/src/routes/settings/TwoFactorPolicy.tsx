// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, get, put } from "../../api/client";
import { meKey, useMe } from "../../api/session";
import f from "../Form.module.css";
import type { Policy } from "./usersModel";

const policies: Policy[] = ["off", "admins", "everyone"];

// TwoFactorPolicy is Settings › Server › Two-factor sign-in (spec 089, US5): who must sign in with
// a code. Requiring it needs it on the administrator's own account first; saving it asks for the
// password again.
export function TwoFactorPolicy() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const me = useMe().data;
  const q = useQuery({ queryKey: ["two-factor-policy"], queryFn: () => get<{ policy: Policy }>("/settings/two-factor") });
  const [draft, setDraft] = useState<Policy | null>(null);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [saving, setSaving] = useState(false);
  const current = q.data?.policy;
  const value = draft ?? current;
  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    if (!draft) return;
    setMsg(null);
    setSaving(true);
    try {
      await put("/settings/two-factor", { policy: draft });
      setDraft(null);
      setMsg({ ok: true, text: t("policy.saved") });
      await qc.invalidateQueries({ queryKey: ["two-factor-policy"] });
      await qc.invalidateQueries({ queryKey: meKey });
    } catch (e) {
      setMsg({ ok: false, text: e instanceof ApiError ? e.message : t("common.network_error") });
    } finally {
      setSaving(false);
    }
  };
  if (!current) return null;
  return (
    <section className={f.section} aria-labelledby="g-two-factor">
      <div className={f.about}>
        <h2 id="g-two-factor">{t("policy.title")}</h2>
        <p>{t("policy.explain")}</p>
      </div>
      <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={t("policy.title")}>
        <fieldset className={f.choices}>
          <legend className={f.legend}>{t("policy.who")}</legend>
          {policies.map((p) => (
            <label key={p} className={f.choice}>
              <input type="radio" name="two-factor-policy" value={p} checked={value === p} onChange={() => { setMsg(null); setDraft(p === current ? null : p); }} />
              <strong>{t("policy." + p)}</strong>
              <span>{t("policy." + p + "_explain")}</span>
            </label>
          ))}
        </fieldset>
        {current === "off" && <p className={f.hint}>{t("policy.recommended")}</p>}
        {value !== "off" && !me?.two_factor && (
          <p className={f.hint}>
            {t("policy.yours_first")} <Link to="/settings/me#security">{t("policy.set_up_mine")}</Link>
          </p>
        )}
        {msg && (
          <p className={msg.ok ? f.ok : f.bad} role={msg.ok ? "status" : "alert"}>
            {msg.text}
          </p>
        )}
        <div className={f.buttons}>
          <button className={f.primary} aria-busy={saving} disabled={saving || !draft}>
            {t("form.save")}
          </button>
          {draft && (
            <button type="button" className={f.secondary} onClick={() => setDraft(null)}>
              {t("common.cancel")}
            </button>
          )}
        </div>
      </form>
    </section>
  );
}

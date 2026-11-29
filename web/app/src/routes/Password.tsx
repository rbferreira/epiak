// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate, useSearchParams } from "react-router";
import { ApiError, safeNext } from "../api/client";
import { changePassword, meKey, useMe } from "../api/session";
import { BackupPassword } from "../components/BackupPassword";
import { BrandBand } from "../components/Brand";
import { Field } from "../components/Field";
import s from "../components/Page.module.css";

// Password is the only screen of a user who must change their password (FR-004), and the first
// screen of a fresh install. A backup is restored only once a real password is set (spec 082), so
// the first start says where to do it after.
export default function Password() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const me = useMe().data;
  const [params] = useSearchParams();
  const next = safeNext(params.get("next"));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [backup, setBackup] = useState("");
  const forced = !!me?.must_change_password;

  const submit = async (ev: FormEvent<HTMLFormElement>) => {
    ev.preventDefault();
    const form = ev.currentTarget;
    const f = new FormData(form);
    if (f.get("next") !== f.get("confirm")) {
      setError(t("password.mismatch"));
      return;
    }
    setBusy(true);
    setError("");
    try {
      const a = await changePassword(String(f.get("current")), String(f.get("next")));
      form.reset();
      await qc.invalidateQueries({ queryKey: meKey });
      if (a.backup_password_once) setBackup(a.backup_password_once);
      else navigate(next, { replace: true });
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <main className={s.center}>
      <div className={s.card}>
        <BrandBand />
        {backup ? (
          <BackupPassword password={backup} onDone={() => navigate(next, { replace: true })} />
        ) : (
          <form className={s.form} onSubmit={submit}>
            <h1>{t("password.heading")}</h1>
            {forced && <p className={s.muted}>{t("password.forced")}</p>}
            <Field label={t("password.current")} name="current" type="password" autoComplete="current-password" required />
            <Field label={t("password.new")} name="next" type="password" autoComplete="new-password" minLength={12} required />
            <Field label={t("password.confirm")} name="confirm" type="password" autoComplete="new-password" minLength={12} required />
            {error && (
              <p className={s.error} role="alert">
                {error}
              </p>
            )}
            <button className={s.primary} aria-busy={busy} disabled={busy}>
              {t("password.submit")}
            </button>
            {forced && me?.role === "admin" && (
              <p className={s.muted}>{t("restore.offer")}</p>
            )}
          </form>
        )}
      </div>
    </main>
  );
}

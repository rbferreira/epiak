// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate, useSearchParams } from "react-router";
import { ApiError, safeNext } from "../api/client";
import { login, meKey, secondFactor, type LoginAnswer } from "../api/session";
import { BackupPassword } from "../components/BackupPassword";
import { BrandBand } from "../components/Brand";
import { Field } from "../components/Field";
import { codeOf, CodeField } from "../components/SecondFactor";
import s from "../components/Page.module.css";

// Login is the password and, for an account with two-factor, the second step on the same card
// (spec 089): one field, a code from the app or a recovery code.
export default function Login() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [params] = useSearchParams();
  const next = safeNext(params.get("next"));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [backup, setBackup] = useState("");
  const [pending, setPending] = useState("");
  const [recovery, setRecovery] = useState(false);
  const [left, setLeft] = useState<number | null>(null);

  const signedIn = async (a: LoginAnswer) => {
    await qc.invalidateQueries({ queryKey: meKey });
    if (a.user.must_change_password) navigate("/password?next=" + encodeURIComponent(next), { replace: true });
    else if (a.backup_password_once) setBackup(a.backup_password_once);
    else if (a.must_set_up_two_factor) navigate("/two-factor?next=" + encodeURIComponent(next), { replace: true });
    else if (a.recovery_codes_left !== undefined) setLeft(a.recovery_codes_left);
    else navigate(next, { replace: true });
  };

  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await fn();
    } catch (e) {
      if (e instanceof ApiError && e.code === "sign_in_expired") {
        setPending("");
        setRecovery(false);
      }
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };

  const submit = (ev: FormEvent<HTMLFormElement>) => {
    ev.preventDefault();
    const f = new FormData(ev.currentTarget);
    void run(async () => {
      const a = await login(String(f.get("username")), String(f.get("password")));
      if ("second_factor_required" in a) setPending(a.pending);
      else await signedIn(a);
    });
  };

  const submitCode = (ev: FormEvent<HTMLFormElement>) => {
    ev.preventDefault();
    const f = new FormData(ev.currentTarget);
    void run(async () => signedIn(await secondFactor(pending, codeOf(f))));
  };

  return (
    <main className={s.center}>
      <div className={s.card}>
        <BrandBand />
        {backup ? (
          <BackupPassword password={backup} onDone={() => navigate(next, { replace: true })} />
        ) : left !== null ? (
          <div className={s.form}>
            <h1>{t("twofactor.recovery_used_title")}</h1>
            <p className={left <= 3 ? s.error : s.muted} role="status">
              {t("twofactor.recovery_left", { count: left })}
            </p>
            <p className={s.muted}>{t("twofactor.recovery_used_explain")}</p>
            <button type="button" className={s.primary} onClick={() => navigate("/settings/me#security", { replace: true })}>
              {t("twofactor.recovery_new")}
            </button>
            <button type="button" className={s.secondary} onClick={() => navigate(next, { replace: true })}>
              {t("twofactor.recovery_later")}
            </button>
          </div>
        ) : pending ? (
          <form className={s.form} onSubmit={submitCode}>
            <h1>{t("twofactor.step_heading")}</h1>
            <p className={s.muted}>{recovery ? t("twofactor.step_recovery_explain") : t("twofactor.step_explain")}</p>
            <CodeField recovery={recovery} onRecovery={setRecovery} autoFocus />
            {error && (
              <p className={s.error} role="alert">
                {error}
              </p>
            )}
            <button className={s.primary} aria-busy={busy} disabled={busy}>
              {t("twofactor.step_submit")}
            </button>
            <button type="button" className={s.secondary} onClick={() => { setPending(""); setError(""); }}>
              {t("twofactor.step_back")}
            </button>
          </form>
        ) : (
          <form className={s.form} onSubmit={submit}>
            <h1>{t("login.heading")}</h1>
            <Field label={t("login.username")} name="username" autoComplete="username" required autoFocus />
            <Field label={t("login.password")} name="password" type="password" autoComplete="current-password" required />
            {error && (
              <p className={s.error} role="alert">
                {error}
              </p>
            )}
            <button className={s.primary} aria-busy={busy} disabled={busy}>
              {t("login.submit")}
            </button>
          </form>
        )}
      </div>
    </main>
  );
}

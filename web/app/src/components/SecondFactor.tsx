// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useId } from "react";
import { useTranslation } from "react-i18next";
import s from "./SecondFactor.module.css";

// CodeField is the one field of a second step (spec 089): six digits from the authenticator app,
// or, switched, a recovery code. It takes a paste with spaces, and phones offer the code from a
// message or a password manager (autocomplete one-time-code).
export function CodeField({ recovery, onRecovery, autoFocus }: { recovery: boolean; onRecovery: (on: boolean) => void; autoFocus?: boolean }) {
  const { t } = useTranslation();
  const id = useId();
  return (
    <div className={s.field}>
      <label htmlFor={id}>{recovery ? t("twofactor.recovery_code") : t("twofactor.code")}</label>
      {recovery ? (
        <input key="recovery" id={id} name="recovery_code" autoComplete="off" autoCapitalize="none" spellCheck={false} required autoFocus={autoFocus} className={s.code} />
      ) : (
        <input
          key="code"
          id={id}
          name="code"
          inputMode="numeric"
          autoComplete="one-time-code"
          pattern="[0-9 ]{6,7}"
          maxLength={7}
          required
          autoFocus={autoFocus}
          className={s.code}
        />
      )}
      <button type="button" className={s.switch} onClick={() => onRecovery(!recovery)}>
        {recovery ? t("twofactor.use_app") : t("twofactor.use_recovery")}
      </button>
    </div>
  );
}

// codeOf reads what a form with a CodeField holds, for the API.
export function codeOf(form: FormData): { code?: string; recovery_code?: string } {
  const r = form.get("recovery_code");
  if (r !== null) return { recovery_code: String(r) };
  return { code: String(form.get("code") ?? "").replace(/\s/g, "") };
}

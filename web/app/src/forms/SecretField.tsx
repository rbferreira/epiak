// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import f from "../routes/Form.module.css";
import s from "./Forms.module.css";

interface Props {
  label: string;
  hint?: string;
  error?: string;
  hasSecret: boolean; // what the API says: a secret is set or not; never its value (FR-005)
  // undefined: unchanged; a string: the new secret; "": remove it.
  value: string | undefined;
  onChange: (v: string | undefined) => void;
  removable?: boolean; // false: the secret is required, so it can be replaced but not removed
}

// SecretField never shows a secret back (Principle VI): it says whether one is set, and lets the
// person replace or remove it. Only what is typed is sent.
export function SecretField({ label, hint, error, hasSecret, value, onChange, removable = true }: Props) {
  const { t } = useTranslation();
  const id = useId();
  const [editing, setEditing] = useState(false);
  const state = value === "" ? t("form.secret_removed") : value !== undefined ? t("form.secret_replaced") : hasSecret ? t("form.secret_set") : t("form.secret_not_set");
  return (
    <div className={f.field}>
      <label htmlFor={editing ? id : undefined}>{label}</label>
      <div className={s.secret}>
        <span className={s.secretState}>{state}</span>
        {editing ? (
          <input id={id} type="password" autoComplete="new-password" value={value ?? ""} onChange={(e) => onChange(e.target.value === "" ? undefined : e.target.value)} />
        ) : (
          <button type="button" className={f.secondary} aria-label={`${hasSecret ? t("form.secret_replace") : t("form.secret_set_one")} · ${label}`} onClick={() => setEditing(true)}>
            {hasSecret ? t("form.secret_replace") : t("form.secret_set_one")}
          </button>
        )}
        {((hasSecret && removable) || value !== undefined) && (
          <button
            type="button"
            className={f.secondary}
            aria-label={`${value === undefined && hasSecret ? t("form.secret_remove") : t("common.cancel")} · ${label}`}
            onClick={() => {
              setEditing(false);
              onChange(value === undefined && hasSecret ? "" : undefined);
            }}
          >
            {value === undefined && hasSecret ? t("form.secret_remove") : t("common.cancel")}
          </button>
        )}
      </div>
      {hint && <p className={f.hint}>{hint}</p>}
      {error && (
        <p className={s.fieldError} role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

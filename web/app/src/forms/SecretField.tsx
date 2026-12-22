// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useId, useRef, useState } from "react";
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
  const back = useRef(false); // leaving the input hands the focus back to the button that opened it
  // While editing, the second button is always Cancel; only a secret at rest can be removed.
  const canRemove = !editing && value === undefined && hasSecret && removable;
  const described = [hint && id + "-hint", error && id + "-error"].filter(Boolean).join(" ") || undefined;
  const state = value === "" ? t("form.secret_removed") : value !== undefined ? t("form.secret_replaced") : hasSecret ? t("form.secret_set") : t("form.secret_not_set");
  return (
    <div className={f.field}>
      <label htmlFor={editing ? id : undefined}>{label}</label>
      <div className={s.secret}>
        <span className={s.secretState}>{state}</span>
        {editing ? (
          <input
            id={id}
            type="password"
            autoComplete="new-password"
            autoFocus
            aria-invalid={error ? true : undefined}
            aria-describedby={described}
            value={value ?? ""}
            onChange={(e) => onChange(e.target.value === "" ? undefined : e.target.value)}
          />
        ) : (
          <button
            type="button"
            className={f.secondary}
            ref={(el) => {
              if (el && back.current) {
                back.current = false;
                el.focus();
              }
            }}
            aria-label={`${hasSecret ? t("form.secret_replace") : t("form.secret_set_one")} · ${label}`}
            onClick={() => setEditing(true)}
          >
            {hasSecret ? t("form.secret_replace") : t("form.secret_set_one")}
          </button>
        )}
        {(canRemove || value !== undefined || editing) && (
          <button
            type="button"
            className={f.secondary}
            aria-label={`${canRemove ? t("form.secret_remove") : t("common.cancel")} · ${label}`}
            onClick={() => {
              back.current = true;
              setEditing(false);
              onChange(canRemove ? "" : undefined);
            }}
          >
            {canRemove ? t("form.secret_remove") : t("common.cancel")}
          </button>
        )}
      </div>
      {hint && (
        <p id={id + "-hint"} className={f.hint}>
          {hint}
        </p>
      )}
      {error && (
        <p id={id + "-error"} className={s.fieldError} role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

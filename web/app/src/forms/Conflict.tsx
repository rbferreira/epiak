// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import f from "../routes/Form.module.css";
import s from "./Forms.module.css";
import { changedFields } from "./useForm";

interface Props<T extends object> {
  mine: T;
  theirs: T;
  label: (field: string) => string;
  onReload: () => void;
  onOverwrite: () => void;
}

const show = (v: unknown) => (v === undefined || v === null || v === "" ? "—" : typeof v === "string" ? v : JSON.stringify(v));

// What a draft holds as a secret, by field name: typed once, never shown back (Principle VI), so the
// table says one was typed and not what it is.
const secretFields = new Set(["key", "secret", "secrets", "password", "privateKey", "private_key", "token", "heartbeat_url"]);
const typed = (v: unknown): boolean => (typeof v === "object" && v !== null ? Object.values(v).some(typed) : v !== undefined && v !== null && v !== "");

// Conflict shows what someone else changed while this form was open (FR-003) and lets the person
// choose: take theirs, or save theirs over with this draft. Nothing is merged.
export function Conflict<T extends object>({ mine, theirs, label, onReload, onOverwrite }: Props<T>) {
  const { t } = useTranslation();
  const fields = changedFields(mine, theirs);
  const get = (o: T, k: string) => (o as Record<string, unknown>)[k];
  const cell = (o: T, k: string) => (secretFields.has(k) ? (typed(get(o, k)) ? t("form.conflict_secret") : "—") : show(get(o, k)));
  return (
    <div className={s.conflict} role="alert">
      <strong>{t("form.conflict_title")}</strong>
      {fields.length > 0 && (
        <table>
          <thead>
            <tr>
              <th scope="col">{t("form.conflict_field")}</th>
              <th scope="col">{t("form.conflict_theirs")}</th>
              <th scope="col">{t("form.conflict_mine")}</th>
            </tr>
          </thead>
          <tbody>
            {fields.map((k) => (
              <tr key={k}>
                <th scope="row">{label(k)}</th>
                <td>{cell(theirs, k)}</td>
                <td>{cell(mine, k)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <div className={f.buttons}>
        <button type="button" className={f.secondary} onClick={onReload}>
          {t("form.conflict_reload")}
        </button>
        <button type="button" className={f.secondary} onClick={onOverwrite}>
          {t("form.conflict_overwrite")}
        </button>
      </div>
    </div>
  );
}

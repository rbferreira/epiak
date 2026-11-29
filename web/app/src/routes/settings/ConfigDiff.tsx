// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import f from "../Form.module.css";
import h from "../Host.module.css";
import s from "../../forms/Forms.module.css";

export interface Change {
  kind: string;
  name: string;
  fields?: string[];
}

// Diff is what an import would do (the server's answer to a preview).
export interface Diff {
  added: Change[] | null;
  changed: Change[] | null;
  removed: Change[] | null;
  missing_secrets: string[] | null;
  diff_hash: string;
}

// isEmpty: the import would change nothing.
export function isEmpty(d: Diff): boolean {
  return !d.added?.length && !d.changed?.length && !d.removed?.length;
}

// DiffView lists what an import would add, change and remove (spec 006 story 5, spec 050). The
// file screen and the YAML editor show the same view.
export function DiffView({ diff }: { diff: Diff }) {
  const { t } = useTranslation();
  return (
    <>
      {isEmpty(diff) && <p className={h.muted}>{t("config.nothing")}</p>}
      {(["added", "changed", "removed"] as const).map((k) =>
        diff[k]?.length ? (
          <div key={k} className={f.field}>
            <span className={f.legend}>{t("config.diff_" + k, { count: diff[k]?.length ?? 0 })}</span>
            <ul className={s.consequences}>
              {(diff[k] ?? []).map((c) => (
                <li key={c.kind + c.name}>
                  {t("config.kind_" + c.kind, { defaultValue: c.kind })} <span className={s.example}>{c.name}</span>
                  {c.fields?.length ? ` · ${c.fields.join(", ")}` : ""}
                </li>
              ))}
            </ul>
          </div>
        ) : null,
      )}
      {diff.missing_secrets?.length ? <p className={f.hint}>{t("config.missing_secrets", { names: diff.missing_secrets.join(", ") })}</p> : null}
    </>
  );
}

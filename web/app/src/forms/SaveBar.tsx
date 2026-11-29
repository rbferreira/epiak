// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Icon } from "../components/Icon";
import f from "../routes/Form.module.css";
import s from "../components/SettingsFrame.module.css";

// SaveBar is the end of every form that changes something (spec 030): Save, on only once something
// changed, and Cancel, which drops the changes. It says whether there are unsaved changes, and shows
// "Saved" after a save. Anything else the form does (test, remove) goes in children.
export function SaveBar({
  dirty,
  saving,
  saved,
  onCancel,
  children,
}: {
  dirty: boolean;
  saving?: boolean;
  saved?: boolean;
  onCancel: () => void;
  children?: ReactNode;
}) {
  const { t } = useTranslation();
  return (
    <div className={s.savebar} data-dirty={dirty} role="group" aria-label={t("form.actions")}>
      <button type="submit" className={f.primary} aria-busy={saving} disabled={saving || !dirty}>
        {t("form.save")}
      </button>
      <button type="button" className={f.secondary} onClick={onCancel} aria-busy={saving} disabled={saving || !dirty}>
        {t("common.cancel")}
      </button>
      {children}
      <span className={`${s.status} ${saved && !dirty ? s.statusOk : ""}`} role="status">
        {dirty ? (
          t("form.unsaved")
        ) : saved ? (
          // The save confirms itself: a check mark that draws in beside the word (DESIGN.md §10).
          <span className={s.done} data-motion="draw">
            <Icon name="check" size={15} />
            {t("form.saved")}
          </span>
        ) : (
          ""
        )}
      </span>
    </div>
  );
}

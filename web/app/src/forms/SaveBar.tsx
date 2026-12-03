// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Icon } from "../components/Icon";
import f from "../routes/Form.module.css";
import s from "../components/SettingsFrame.module.css";

// SaveBar is the end of every settings screen that changes what already exists (spec 030, spec 105):
// Save, on only once something changed, and Discard, which throws the changes away. It names what
// waits to be saved, and shows "Saved" after a save. Anything else acting on the whole form goes in
// children.
export function SaveBar({
  dirty,
  saving,
  saved,
  canSave = true,
  changes,
  form,
  onDiscard,
  children,
}: {
  dirty: boolean;
  saving?: boolean;
  saved?: boolean;
  canSave?: boolean;
  changes?: string[];
  form?: string;
  onDiscard: () => void;
  children?: ReactNode;
}) {
  const { t } = useTranslation();
  const statusText = (() => {
    if (!dirty) return null;
    if (!changes || changes.length === 0) return t("form.unsaved");
    const shown = changes.slice(0, 4);
    const rest = changes.length - shown.length;
    const list = rest > 0 ? t("form.unsaved_more", { list: shown.join(", "), count: rest }) : shown.join(", ");
    return t("form.unsaved_changes", { count: changes.length, list });
  })();
  return (
    <div className={s.savebar} data-dirty={dirty} role="group" aria-label={t("form.actions")}>
      <button type="submit" form={form} className={f.primary} aria-busy={saving} disabled={saving || !dirty || !canSave}>
        {t("form.save")}
      </button>
      <button type="button" className={f.secondary} onClick={onDiscard} aria-busy={saving} disabled={saving || !dirty}>
        {t("form.discard")}
      </button>
      {children}
      <span className={`${s.status} ${saved && !dirty ? s.statusOk : ""}`} role="status">
        {dirty ? (
          statusText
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

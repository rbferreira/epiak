// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useState } from "react";
import { useTranslation } from "react-i18next";
import s from "./Page.module.css";

// BackupPassword shows the automatic backup's password, the only time it is ever shown (spec 001
// FR-022, Principle VI).
export function BackupPassword({ password, onDone }: { password: string; onDone: () => void }) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(password);
      setCopied(true);
    } catch {
      setCopied(false); // the text stays selectable
    }
  };
  return (
    <section className={s.form} aria-labelledby="backup-heading">
      <h1 id="backup-heading">{t("backup.heading")}</h1>
      <p className={s.muted}>{t("backup.explain")}</p>
      <div className={s.secret} data-testid="backup-password">
        {password}
      </div>
      <div className={s.row}>
        <button type="button" className={s.secondary} onClick={copy}>
          {copied ? t("common.copied") : t("common.copy")}
        </button>
        <button type="button" className={s.primary} onClick={onDone}>
          {t("backup.saved")}
        </button>
      </div>
    </section>
  );
}

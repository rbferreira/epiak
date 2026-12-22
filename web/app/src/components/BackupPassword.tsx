// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import { CopyButton } from "./CopyText";
import s from "./Page.module.css";

// BackupPassword shows the automatic backup's password, the only time it is ever shown (spec 001
// FR-022, Principle VI).
export function BackupPassword({ password, onDone }: { password: string; onDone: () => void }) {
  const { t } = useTranslation();
  return (
    <section className={s.form} aria-labelledby="backup-heading">
      <h1 id="backup-heading">{t("backup.heading")}</h1>
      <p className={s.muted}>{t("backup.explain")}</p>
      <div className={s.secret} data-testid="backup-password">
        {password}
      </div>
      <div className={s.row}>
        <CopyButton text={password} className={s.secondary} />
        <button type="button" className={s.primary} onClick={onDone}>
          {t("backup.saved")}
        </button>
      </div>
    </section>
  );
}

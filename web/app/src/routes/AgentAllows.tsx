// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { Trans, useTranslation } from "react-i18next";
import { useVantageAgents } from "./CheckVantages";
import { VANTAGE_FILE, VANTAGE_GUIDE, allowsText, policyWords } from "./checkVantagesModel";
import s from "./Host.module.css";

// AgentAllows is what a host lets the Epiak server run from it (spec 092, FR-032), read-only: the
// file on the host says it, the agent reports it, and Epiak only shows it (ADR-0021).
export function AgentAllows({ host }: { host: string }) {
  const { t } = useTranslation();
  const q = useVantageAgents();
  const a = q.data?.find((x) => x.host === host);
  if (!a) return null;
  const words = policyWords(a.policy);
  const file = a.policy?.path || VANTAGE_FILE;
  return (
    <section aria-labelledby="agent-allows" className={s.section}>
      <h2 id="agent-allows" className={s.heading}>
        {t("vantage.host_title")}
      </h2>
      <p>
        {a.eligible && words
          ? t("vantage.host_on", { allows: allowsText(words, t) })
          : t("vantage.host_" + (a.reason ?? "off"), { why: a.file_reason ?? "" })}
      </p>
      <p className={s.muted}>
        <Trans i18nKey={a.eligible ? "vantage.host_edit" : "vantage.host_how"} values={{ file, guide: VANTAGE_GUIDE }} components={{ code: <code /> }} />
      </p>
    </section>
  );
}

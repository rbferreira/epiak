// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { useAgent } from "../../api/agent";
import f from "../Form.module.css";

// HostAccessSection is the link to Access to hosts in Settings › AI. The AI's access to hosts
// exists only while an agent plugin is on (spec 109), so without one the section is not drawn.
export function HostAccessSection({ id }: { id: string }) {
  const { t } = useTranslation();
  const agent = useAgent();
  if (!agent.data?.on) return null;
  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("hostai.title")}</h2>
        <p>{t("hostai.link_explain")}</p>
      </div>
      <div className={f.form}>
        <Link to="/settings/ai/hosts">{t("hostai.open")}</Link>
      </div>
    </section>
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { useAgent } from "../api/agent";
import { askLink } from "../routes/agentModel";
import s from "./AskAgent.module.css";

// AskAgent is the button "Ask Epibot" on the page of an incident or a host (spec 109): it opens a
// new conversation about it, with the field focused. It exists only while an agent is on, and
// carries the agent's own name.
export function AskAgent({ incident, host }: { incident?: number; host?: string }) {
  const { t } = useTranslation();
  const info = useAgent().data;
  if (!info?.on) return null;
  return (
    <Link to={askLink({ incident, host })} className={s.ask}>
      {t("agent.ask_button", { name: info.name || "Epibot" })}
    </Link>
  );
}

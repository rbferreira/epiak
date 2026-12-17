// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { useAgent } from "../api/agent";
import { listProposals, proposalsQueryKey } from "../api/learning";
import { can, useMe } from "../api/session";
import { Segmented } from "../components/Segmented";
import s from "./EpibotTabs.module.css";

export type EpibotTab = "conversations" | "notes" | "nights" | "proposals";

const tabPaths: Record<EpibotTab, string> = {
  conversations: "/conversations",
  notes: "/conversations/notes",
  nights: "/conversations/nights",
  proposals: "/conversations/proposals",
};

// EpibotTabs are the screens of the agent's place, first on each of them: a quiet link inside the
// list of conversations was not found (#466). Only who may decide the proposals sees their tab.
export function EpibotTabs({ tab }: { tab: EpibotTab }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const name = useAgent().data?.name || "Epibot";
  const operator = can(useMe().data, "operator");
  const waiting = useQuery({ queryKey: proposalsQueryKey, queryFn: listProposals, enabled: operator }).data?.waiting ?? 0;
  const strip = useRef<HTMLDivElement>(null);
  // On a phone the strip is wider than the screen: the chosen tab is brought into sight.
  useEffect(() => {
    const el = strip.current;
    const on = el?.querySelector<HTMLElement>('[aria-checked="true"]');
    if (el && on) el.scrollLeft = on.offsetLeft - (el.clientWidth - on.offsetWidth) / 2;
  }, [tab, operator]);
  return (
    <div ref={strip} className={s.tabs}>
      <Segmented<EpibotTab>
        label={t("learning.tabs", { name })}
        value={tab}
        onChange={(v) => navigate(tabPaths[v])}
        options={[
          { value: "conversations", label: t("agent.list") },
          { value: "notes", label: t("learning.tab_notes") },
          { value: "nights", label: t("learning.tab_nights") },
          ...(operator ? [{ value: "proposals" as const, label: waiting > 0 ? t("learning.tab_proposals_n", { count: waiting }) : t("learning.tab_proposals") }] : []),
        ]}
      />
    </div>
  );
}

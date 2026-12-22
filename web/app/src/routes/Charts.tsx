// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { Outlet, useLocation, useNavigate } from "react-router";
import { useTranslation } from "react-i18next";
import { can, useMe } from "../api/session";
import { Segmented } from "../components/Segmented";
import s from "./Charts.module.css";

type Tab = "mine" | "panels" | "status";

const paths: Record<Tab, string> = { mine: "/charts", panels: "/charts/panels", status: "/charts/status-pages" };

// Charts is the page of charts that stay (spec 024): the person's pinned charts and, for an
// administrator, the panels that show charts on a wall and the public status pages (spec 107). One
// entry in the side bar, three tabs, as the sliding control the rest of Epiak uses for a choice of a
// few (spec 028).
export default function Charts() {
  const { t } = useTranslation();
  const admin = can(useMe().data, "admin");
  const nav = useNavigate();
  const path = useLocation().pathname;
  const tab: Tab = path.startsWith("/charts/panels") ? "panels" : path.startsWith("/charts/status-pages") ? "status" : "mine";
  const tabs = admin ? (
    <div className={s.tabs}>
      <Segmented<Tab>
        label={t("charts.tabs")}
        value={tab}
        onChange={(v) => nav(paths[v])}
        options={[
          { value: "mine", label: t("charts.tab_mine") },
          { value: "panels", label: t("charts.tab_panels") },
          { value: "status", label: t("charts.tab_status") },
        ]}
      />
    </div>
  ) : null;
  return (
    <div className={s.page}>
      <Outlet context={tabs} />
    </div>
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { Outlet, useLocation, useNavigate } from "react-router";
import { useTranslation } from "react-i18next";
import { useMe } from "../api/session";
import { Segmented } from "../components/Segmented";
import s from "./Charts.module.css";

type Tab = "mine" | "panels";

// Charts is the page of charts that stay (spec 024): the person's pinned charts and, for an
// administrator, the panels that show charts on a wall. One entry in the side bar, two tabs, as
// the sliding control the rest of Epiak uses for a choice of a few (spec 028).
export default function Charts() {
  const { t } = useTranslation();
  const admin = useMe().data?.role === "admin";
  const nav = useNavigate();
  const tab: Tab = useLocation().pathname.startsWith("/charts/panels") ? "panels" : "mine";
  return (
    <div className={s.page}>
      {admin && (
        <div className={s.tabs}>
          <Segmented<Tab>
            label={t("charts.tabs")}
            value={tab}
            onChange={(v) => nav(v === "panels" ? "/charts/panels" : "/charts")}
            options={[
              { value: "mine", label: t("charts.tab_mine") },
              { value: "panels", label: t("charts.tab_panels") },
            ]}
          />
        </div>
      )}
      <Outlet />
    </div>
  );
}

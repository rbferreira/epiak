// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { get } from "../api/client";
import { Empty } from "../components/Empty";
import { formatTime, useTimeZone } from "../components/Time";
import f from "./Form.module.css";
import h from "./Host.module.css";
import type { PageItem } from "./settings/healthreportModel";

// Reports lists the kept health reports and check-ups, newest first (spec 044).
export default function Reports() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const q = useQuery({ queryKey: ["health-reports"], queryFn: () => get<PageItem[]>("/health-reports") });
  return (
    <section className={`${f.page}`}>
      <h1>{t("reports.title")}</h1>
      <p className={f.lead}>{t("reports.explain")}</p>
      {q.isPending && <p role="status" data-motion="wait">{t("common.loading")}</p>}
      {q.isError && (
        <p className={f.error} role="alert">
          {t("common.network_error")}
        </p>
      )}
      {q.data && q.data.length === 0 && <Empty>{t("reports.none")}</Empty>}
      {q.data && q.data.length > 0 && (
        <ul className={h.muted}>
          {q.data.map((p) => (
            <li key={p.id}>
              <Link to={`/reports/${p.id}`}>
                {t("reports.kind_" + p.kind)} {formatTime(p.to, i18n.language, tz)}
              </Link>{" "}
              <span>
                {p.failed ? t("reports.failed_short") : p.kind === "report" ? t("reports.opened", { count: p.opened }) : t("reports.attention", { count: p.attention })}
                {p.manual ? ` ${t("reports.manual")}` : ""}
                {p.sent_to ? ` ${t("reports.sent_to", { channel: p.sent_to })}` : ""}
              </span>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

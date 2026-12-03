// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { get } from "../api/client";
import { Empty } from "../components/Empty";
import { ruleValues, tuningLine, type Tuning } from "./tuning-data";
import s from "./Insights.module.css";

// TuningSuggestions is spec 057: changes the incident history suggests for confirmation times and
// thresholds. It proposes and links; it never changes a setting. Nothing shows when the request fails.
export default function TuningSuggestions({ lang }: { lang: string }) {
  const { t } = useTranslation();
  const q = useQuery({ queryKey: ["tuning"], queryFn: () => get<Tuning>("/insights/tuning") });
  const r = q.data;
  if (!r) return null;
  return (
    <section className={s.panel} aria-labelledby="tuning-title">
      <div className={s.head}>
        <h2 id="tuning-title">{t("tuning.title")}</h2>
        <span className={s.hint}>{t("tuning.hint")}</span>
      </div>
      <div className={s.body}>
        {r.suggestions.length === 0 ? (
          <Empty inPanel>{t("tuning.none")}</Empty>
        ) : (
          <ul className={s.noise}>
            {r.suggestions.map((sug) => {
              const line = tuningLine(sug, lang);
              return (
                <li key={sug.object.key + ":" + sug.kind}>
                  <b>{sug.avoided ?? "—"}</b>
                  <span>
                    {t(line.key, line.values)}{" "}
                    <Link to={sug.link}>{t("tuning.open")}</Link>
                  </span>
                </li>
              );
            })}
          </ul>
        )}
        <p className={s.def}>{t("tuning.rules", ruleValues(r.rules))}</p>
      </div>
    </section>
  );
}

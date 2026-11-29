// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Predictive alerts (spec 056): the imminent forecasts on a host's page and on the overview. Read
// only; a forecast opens and notifies nothing, so it is shown as a plain line, never as an alert.
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { get } from "../api/client";
import { forecastName, forecastWhen, type Forecast } from "./forecast-data";
import s from "./Overview.module.css";

// useForecasts reads the imminent forecasts, of one host or of all of them.
export function useForecasts(host?: string) {
  const path = host ? `/forecasts?host=${encodeURIComponent(host)}` : "/forecasts";
  return useQuery({
    queryKey: ["forecasts", host ?? ""],
    queryFn: () => get<Forecast[]>(path),
    refetchInterval: 60_000,
    staleTime: 30_000,
    retry: 0,
  });
}

// ForecastText is one forecast in words: "Disk / reaches 90 % in about 4 days".
export function ForecastText({ forecast: f }: { forecast: Forecast }) {
  const { t } = useTranslation();
  const name = forecastName(f, t("forecast.disk"));
  const when = forecastWhen(f);
  if (when.kind === "less_than_day") {
    return <>{t("forecast.less_than_day", { name, limit: f.limit })}</>;
  }
  return <>{t("forecast.days", { name, limit: f.limit, count: when.count })}</>;
}

// ForecastPanel lists the forecasts of the overview; absent when there are none.
export function ForecastPanel({ forecasts }: { forecasts: Forecast[] }) {
  const { t } = useTranslation();
  if (forecasts.length === 0) return null;
  return (
    <section className={s.panel} aria-labelledby="forecast-title">
      <div className={s.head}>
        <h2 id="forecast-title">
          {t("forecast.overview_title")}
        </h2>
        <span className={s.hint}>{t("forecast.overview_hint")}</span>
      </div>
      <ul className={s.forecasts}>
        {forecasts.map((f) => (
          <li key={`${f.host}/${f.mountpoint}/${f.threshold}`} className={s.forecast}>
            <Link to={`/hosts/${encodeURIComponent(f.host)}`} className={s.alertName}>
              {f.host}
            </Link>{" "}
            <span className={s.reason}>
              <ForecastText forecast={f} />
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}

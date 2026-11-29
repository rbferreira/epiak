// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { get } from "../../api/client";
import { formatTime, useTimeZone } from "../../components/Time";
import f from "../Form.module.css";

interface Source {
  source: string;
  active_series: number;
  samples_per_s: number;
  samples_stored: number;
  samples_refused: number;
  samples_dropped: number;
  histograms_ignored: number;
  last_write_at: string;
}

interface State {
  enabled: boolean;
  series_cap: number;
  sources: Source[];
}

// RemoteWriteSources is what arrives from other Prometheus servers (spec 058): per source, the
// active series against the cap, samples per second, and what was refused. The switch and the cap
// are fields of Settings › Server above it.
export function RemoteWriteSources() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const id = useId();
  const q = useQuery({ queryKey: ["remote-write"], queryFn: () => get<State>("/remote-write"), refetchInterval: 10_000 });
  const n = (v: number, digits = 0) => v.toLocaleString(i18n.language, { maximumFractionDigits: digits });
  const endpoint = window.location.origin + "/api/v1/write";
  if (!q.data) return null;
  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("remote_write.title")}</h2>
        <p>{t("remote_write.explain")}</p>
      </div>
      <div className={`${f.form} ${f.box}`}>
        {q.data.enabled ? (
          <>
            <p className={f.hint}>{t("remote_write.endpoint", { url: endpoint })}</p>
            <p className={f.hint}>
              {t("remote_write.tokens")} <Link to="/settings/tokens">{t("settings.area.tokens.title")}</Link>
            </p>
          </>
        ) : (
          <p className={f.hint}>{t("remote_write.off")}</p>
        )}
        {q.data.sources.length === 0 ? (
          <p className={f.hint} role="status">
            {t("remote_write.none")}
          </p>
        ) : (
          <div className={f.rows}>
            {q.data.sources.map((s) => (
              <div key={s.source} className={f.row}>
                <div>
                  <strong>{s.source}</strong>
                  <span>
                    {t("remote_write.series", { active: n(s.active_series), cap: n(q.data.series_cap) })} · {t("remote_write.rate", { rate: n(s.samples_per_s, 1) })} ·{" "}
                    {t("remote_write.stored", { count: s.samples_stored, n: n(s.samples_stored) })} · {t("remote_write.refused", { count: s.samples_refused, n: n(s.samples_refused) })}
                    {s.samples_dropped > 0 && <> · {t("remote_write.dropped", { count: s.samples_dropped, n: n(s.samples_dropped) })}</>}
                    {s.histograms_ignored > 0 && <> · {t("remote_write.histograms", { count: s.histograms_ignored, n: n(s.histograms_ignored) })}</>}
                  </span>
                </div>
                <span>{t("remote_write.last", { when: formatTime(s.last_write_at, i18n.language, tz) })}</span>
              </div>
            ))}
          </div>
        )}
        <p className={f.hint}>{t("remote_write.since_start")}</p>
      </div>
    </section>
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// A host's presence (spec 048): seven days of online and gone, hour by hour, with each return
// marked, and the round-trip time and jitter of its ping checks over the page's period. Shown only
// for a host with an enabled ping check (Host.tsx).
import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { serverNow } from "../api/clock";
import { refetchEvery, useLive } from "../api/live";
import { Chart } from "../charts/Chart";
import { hostPlotHeight } from "../charts/host";
import { cellStarts, hours, jitterQuery, presenceStep, rttQuery, stripQuery, stripWindow, summarize, type Hour } from "../charts/presence";
import { queryRange } from "../charts/query";
import { useTimeZone } from "../components/Time";
import s from "./HostPresence.module.css";

export function HostPresence({ host, periodS }: { host: string; periodS: number }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const every = refetchEvery(useLive());
  const strip = useQuery({
    queryKey: ["host", host, "presence"],
    queryFn: ({ signal }) => {
      const { start, end } = stripWindow(serverNow() / 1000);
      return queryRange(stripQuery(host), start, end, presenceStep, signal);
    },
    refetchInterval: every,
  });

  const hs: Hour[] = useMemo(() => hours(cellStarts(strip.data?.x ?? []), strip.data?.series[0]?.values ?? []), [strip.data]);
  const sum = useMemo(() => summarize(hs), [hs]);

  const when = useMemo(() => new Intl.DateTimeFormat(i18n.language, { weekday: "short", day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone: tz }), [i18n.language, tz]);
  const day = useMemo(() => new Intl.DateTimeFormat(i18n.language, { day: "2-digit", month: "2-digit", timeZone: tz }), [i18n.language, tz]);

  const cellTitle = (h: Hour) =>
    [when.format(new Date(h.at * 1000)), t("presence.state." + h.state), h.returned ? t("presence.return") : ""].filter(Boolean).join(" · ");
  const summary = t("presence.summary", { online: sum.online, gone: sum.gone, none: sum.none });
  const label = `${t("presence.title")}: ${summary}. ${t("presence.returns", { count: sum.returns })}`;

  return (
    <section aria-labelledby="presence" className={s.section}>
      <h3 id="presence" className={s.subheading}>
        {t("presence.title")}
      </h3>
      <p className={s.lede}>{t("presence.lede")}</p>
      <div className={s.strip} role="img" aria-label={label}>
        <div className={s.marks} aria-hidden="true">
          {hs.map((h) => (
            <span key={h.at} className={h.returned ? s.mark : undefined} />
          ))}
        </div>
        <div className={s.cells} aria-hidden="true">
          {hs.map((h) => (
            <span key={h.at} className={s[h.state]} title={cellTitle(h)} />
          ))}
        </div>
        <div className={s.axis} aria-hidden="true">
          <span>{hs[0] ? day.format(new Date(hs[0].at * 1000)) : ""}</span>
          <span>{t("presence.now")}</span>
        </div>
      </div>
      <ul className={s.legend}>
        <li>
          <span className={s.swatchOnline} aria-hidden="true" /> {t("presence.state.online")}
        </li>
        <li>
          <span className={s.swatchGone} aria-hidden="true" /> {t("presence.state.gone")}
        </li>
        <li>
          <span className={s.swatchNone} aria-hidden="true" /> {t("presence.state.none")}
        </li>
        <li>
          <span className={s.swatchReturn} aria-hidden="true" /> {t("presence.return")}
        </li>
      </ul>
      <p className={s.summary}>
        {summary} · {t("presence.returns", { count: sum.returns })}
      </p>
      <div className={s.charts}>
        <Chart title={t("presence.rtt")} queries={rttQuery(host)} unit="seconds" periodS={periodS} height={hostPlotHeight} />
        <Chart title={t("presence.jitter")} queries={jitterQuery(host)} unit="seconds" periodS={periodS} height={hostPlotHeight} />
      </div>
    </section>
  );
}

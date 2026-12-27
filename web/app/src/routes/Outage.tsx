// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { get } from "../api/client";
import { serverNow } from "../api/clock";
import { useTimeZone } from "../components/Time";
import { byMachine, outageSentences, whenBack, type Outage, type OutageHost } from "./outageModel";
import { hourMinute, SETTLING_REFRESH_MS } from "./settlingModel";
import page from "./Overview.module.css";
import s from "./Outage.module.css";

// useOutages asks for the possible power cuts of a period (spec 119). key names the period in the
// query's key; the bounds are worked out when the request is made.
export function useOutages(key: string, bounds: () => string, enabled = true) {
  return useQuery({
    queryKey: ["outages", key],
    queryFn: () => get<Outage[]>(`/outages?${bounds()}`),
    enabled,
    refetchInterval: (q) => (q.state.data?.some((o) => o.settling) ? SETTLING_REFRESH_MS : 60_000),
  });
}

const DAY_MS = 86_400_000;

// useOutagesToday is the possible power cuts of the last 24 hours.
export const useOutagesToday = () => useOutages("day", () => `since=${encodeURIComponent(new Date(serverNow() - DAY_MS).toISOString())}`).data ?? [];

// OutageNotice is the possible power cuts of the last 24 hours, where the settling's line is: on the
// Overview and over the incident lists (FR-010).
export function OutageNotice() {
  return useOutagesToday().map((o) => (
    <section key={o.id} className={`${page.panel} ${s.notice}`} data-testid="outage">
      <span className={s.mark} aria-hidden="true" />
      <OutageBody outage={o} heading />
    </section>
  ));
}

// OutageBody is what the card says: when, how many hosts, what is missing, and behind Show the hosts
// of each machine. On the timeline the card shows the time itself.
export function OutageBody({ outage: o, heading = false }: { outage: Outage; heading?: boolean }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const [listed, setListed] = useState(false);
  const list = useId();
  const lang = i18n.language;
  const hm = (iso: string) => hourMinute(iso, lang, tz);
  const Title = heading ? "h2" : "div";
  return (
    <div>
      <Title className={s.title}>
        {heading && (
          <>
            <time dateTime={o.started_at}>{hm(o.started_at)}</time> ·{" "}
          </>
        )}
        {t("outage.title")}
      </Title>
      <div className={s.text}>
        {outageSentences(o, lang, t)
          .map((x) => t(x.key, x.params))
          .join(" ")}
      </div>
      <div className={s.away}>
        {t("outage.away", { from: hm(o.started_at), to: hm(o.ended_at) })}
        <button type="button" className={s.show} aria-expanded={listed} aria-controls={list} onClick={() => setListed(!listed)}>
          {listed ? t("timeline24.group_hide") : t("timeline24.group_show")}
        </button>
      </div>
      <ul id={list} className={s.machines} aria-label={t("outage.hosts")} hidden={!listed}>
        {listed &&
          byMachine(o).map((m) => (
            <li key={m.name}>
              <HostLink name={m.name} machine /> {m.self && <When outage={o} host={m.self} />}
              {m.guests.length > 0 && (
                <ul className={s.guests}>
                  {m.guests.map((h) => (
                    <li key={h.host}>
                      <HostLink name={h.host} /> <When outage={o} host={h} />
                    </li>
                  ))}
                </ul>
              )}
            </li>
          ))}
      </ul>
    </div>
  );
}

function HostLink({ name, machine }: { name: string; machine?: boolean }) {
  return (
    <Link to={`/hosts/${encodeURIComponent(name)}`} className={machine ? s.machine : undefined}>
      {name}
    </Link>
  );
}

function When({ outage, host }: { outage: Outage; host: OutageHost }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const w = whenBack(outage, host, i18n.language, tz);
  return w && <span className={s.when}>{t(w.key, w.params)}</span>;
}

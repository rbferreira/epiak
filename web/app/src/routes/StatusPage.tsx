// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { useParams } from "react-router";
import { ApiError, get } from "../api/client";
import { Brand } from "../components/Brand";
import { dayTime, stamp } from "../components/Time";
import { useNow } from "../components/useNow";
import { When } from "../components/When";
import s from "./StatusPage.module.css";
import { blockDay, level, percent, type PublicEntry, type PublicPage } from "./status-pages-data";

function Strip({ entry, generated }: { entry: PublicEntry; generated: string }) {
  const { t, i18n } = useTranslation();
  return (
    <ol className={s.strip} aria-label={t("statuspage.strip")}>
      {entry.days.map((d, i) => {
        const day = blockDay(generated, i, entry.days.length);
        return <li key={day} data-level={level(d)} title={`${day}: ${d === null ? t("statuspage.no_data") : percent(d, i18n.language)}`} />;
      })}
    </ol>
  );
}

function Row({ entry, generated, now }: { entry: PublicEntry; generated: string; now: number }) {
  const { t, i18n } = useTranslation();
  return (
    <li className={s.row}>
      <div className={s.rowHead}>
        <h2>{entry.name}</h2>
        <span className={s.state} data-state={entry.state}>
          <i aria-hidden="true" />
          {t(`statuspage.state.${entry.state}`)}
        </span>
      </div>
      <Strip entry={entry} generated={generated} />
      <p className={s.uptime}>
        <span>{t("statuspage.days_ago", { n: entry.days.length })}</span>
        <b>{t("statuspage.uptime", { value: percent(entry.uptime_percent, i18n.language) })}</b>
        <span>{t("statuspage.today")}</span>
      </p>
      {entry.incidents.length > 0 && (
        <ul className={s.incidents} aria-label={t("statuspage.incidents")}>
          {entry.incidents.map((x) => (
            <li key={x.opened_at + x.title}>
              <strong>{t("statuspage.incident", { name: x.title })}</strong>
              <When at={x.opened_at} now={now} since timeZone={null} />
            </li>
          ))}
        </ul>
      )}
    </li>
  );
}

// StatusPage is what anyone with a status page's link sees (spec 055): no login, nothing but what
// the administrator chose. It is outside the signed-in shell and reads the public route only.
export default function StatusPage() {
  const { t, i18n } = useTranslation();
  const now = useNow();
  const { slug } = useParams();
  const q = useQuery({
    queryKey: ["public-status", slug ?? ""],
    queryFn: () => get<PublicPage>(slug ? `/public/status/${encodeURIComponent(slug)}` : "/public/status", { quiet401: true }),
    refetchInterval: 60_000,
    retry: (n, e) => !(e instanceof ApiError && (e.status === 404 || e.status === 429)) && n < 2,
  });
  return (
    <main className={s.page}>
      <header className={s.head}>
        <Brand />
      </header>
      {q.isPending && <p role="status" data-motion="wait">{t("common.loading")}</p>}
      {q.isError && (
        <section className={s.gone} role="alert">
          <h1>{q.error instanceof ApiError && q.error.status === 429 ? t("statuspage.busy_title") : t("statuspage.gone_title")}</h1>
          <p>{q.error instanceof ApiError && q.error.status === 429 ? t("statuspage.busy") : t("statuspage.gone")}</p>
        </section>
      )}
      {q.data && (
        <>
          <h1 className={s.title}>{q.data.name}</h1>
          <p className={s.verdict} data-ok={q.data.entries.every((e) => e.state === "operational")}>
            {q.data.entries.every((e) => e.state === "operational") ? t("statuspage.all_ok") : t("statuspage.some_not_ok")}
          </p>
          <ul className={s.rows}>
            {q.data.entries.map((e, i) => (
              <Row key={i} entry={e} generated={q.data.generated_at} now={now} />
            ))}
          </ul>
          <p className={s.foot} title={stamp(q.data.generated_at, i18n.language)}>
            {t("statuspage.updated", { time: dayTime(q.data.generated_at, i18n.language, undefined, now) })}
          </p>
        </>
      )}
    </main>
  );
}

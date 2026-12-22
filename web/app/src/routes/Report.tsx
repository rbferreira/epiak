// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { BackLink } from "../components/BackLink";
import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";
import { ApiError, get } from "../api/client";
import { formatDay, formatTime, useTimeZone } from "../components/Time";
import f from "./Form.module.css";
import h from "./Host.module.css";
import { AWAY_SHOWN_S, duration } from "./availability-data";
import { percent } from "./status-pages-data";
import { checkupCount, type Checkup, type Page } from "./settings/healthreportModel";

// Report is one kept page (spec 044): the figures of a period, what is still open, and what is about
// to become a problem. Names are data from Epiak and are shown as they are.
export default function Report() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const { id } = useParams();
  const q = useQuery({ queryKey: ["health-report", id], queryFn: () => get<Page>(`/health-reports/${id}`) });
  const when = (iso: string) => formatTime(iso, i18n.language, tz);
  const day = (iso: string) => formatDay(iso, i18n.language, tz);
  if (q.isPending) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  if (q.isError || !q.data) {
    return (
      <section className={f.page}>
        <p className={f.error} role="alert">
          {q.error instanceof ApiError && q.error.status === 404 ? t("reports.not_found") : t("common.network_error")}
        </p>
        <Link to="/reports">{t("reports.title")}</Link>
      </section>
    );
  }
  const p = q.data;
  const c = p.content;
  const r = c.report;
  return (
    <section className={f.page}>
      <BackLink to="/reports" label={t("reports.title")} />
      <h1>{t("reports.kind_" + p.kind)}</h1>
      <p className={f.hint}>{p.kind === "report" ? t("reports.period", { from: when(p.from), to: when(p.to) }) : t("reports.as_of", { when: when(p.created_at) })}</p>
      {c.excluded && <p className={f.hint}>{t("reports.excluded")}</p>}
      {c.failed && <p className={f.error} role="alert">{t("reports.failed")}</p>}
      {p.summary && (
        <Block title={t("reports.summary")}>
          <p>{p.summary}</p>
          <p className={f.hint}>{t("reports.summary_by", { model: p.summary_model ?? "" })}</p>
        </Block>
      )}
      {r && (
        <>
          <Block title={t("reports.happened")}>
            <p>{t("reports.incidents", { opened: r.opened, down: duration(r.down_s) })}</p>
            {r.by_severity.length > 0 && <p>{r.by_severity.map((s) => `${t("severity." + s.severity)} ${s.count}`).join(", ")}</p>}
            <p>{r.taken_by.length > 0 ? t("reports.taken", { list: r.taken_by.map((x) => `${x.by} ${x.count}`).join(", ") }) : t("reports.taken_none")}</p>
            {r.not_taken > 0 && <p>{t("reports.not_taken", { count: r.not_taken })}</p>}
            <List items={r.objects.map((o) => `${o.name}: ${t("reports.object_item", { count: o.incidents, down: duration(o.down_s) })}`)} title={t("reports.failed_most")} />
          </Block>
          <Block title={t("reports.open_now")}>
            {r.open.length === 0 ? (
              <p>{t("reports.open_none")}</p>
            ) : (
              <>
                {(r.open_total ?? 0) > r.open.length && <p className={f.hint}>{t("reports.open_cut", { total: r.open_total, shown: r.open.length })}</p>}
                <ul>
                  {r.open.map((o) => (
                    <li key={o.id}>
                      <Link to={`/incidents/${o.id}`}>{o.name}</Link> {t("severity." + o.severity)} {t("reports.since", { when: when(o.since) })}
                    </li>
                  ))}
                </ul>
              </>
            )}
          </Block>
          {(r.intermittent.length > 0 || (r.unstable ?? 0) > 0) && (
            <Block title={t("reports.intermittent")}>
              <List items={r.intermittent.map((x) => t("reports.intermittent_item", { name: x.name, share: Math.round(x.share * 100) }))} />
              {(r.unstable ?? 0) > 0 && <p>{t("reports.unstable", { count: r.unstable })}</p>}
            </Block>
          )}
          <Block title={t("reports.availability")}>
            {r.availability.length > 0 ? (
              <List items={r.availability.map((a) => `${a.host}: ${percent(a.percent, i18n.language)}`)} title={t("reports.availability_lowest", { count: r.availability_hosts })} />
            ) : r.availability_hosts > 0 ? (
              <p>{t("reports.availability_all", { count: r.availability_hosts })}</p>
            ) : (
              <p>{t("reports.availability_none")}</p>
            )}
            {r.availability_hosts > 0 && (r.away_s ?? 0) >= AWAY_SHOWN_S && <p>{t("reports.availability_away", { duration: duration(r.away_s ?? 0) })}</p>}
          </Block>
        </>
      )}
      {c.checkup && (
        <Block title={t("reports.checkup")}>
          <CheckupView c={c.checkup} day={day} />
        </Block>
      )}
    </section>
  );
}

function Block({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className={f.section}>
      <div className={f.about}>
        <h2>{title}</h2>
      </div>
      <div className={h.page}>{children}</div>
    </section>
  );
}

function List({ items, title }: { items: string[]; title?: string }) {
  if (items.length === 0) return null;
  return (
    <>
      {title && <p className={f.hint}>{title}</p>}
      <ul>
        {items.map((i) => (
          <li key={i}>{i}</li>
        ))}
      </ul>
    </>
  );
}

function CheckupView({ c, day }: { c: Checkup; day: (iso: string) => string }) {
  const { t } = useTranslation();
  if (checkupCount(c) === 0) return <p>{t("reports.checkup_clean")}</p>;
  const join = (host: string, rest: string) => (host ? `${host} / ${rest}` : rest);
  return (
    <>
      <List title={t("reports.cert_title")} items={(c.certificates ?? []).map((x) => `${join(x.host, x.check)}: ${t("reports.cert_expires", { date: day(x.expires) })}`)} />
      <List
        title={t("reports.disk_title")}
        items={(c.disks ?? []).map((x) => `${join(x.host, x.mount)}: ${t("reports.disk_used", { percent: x.percent })}${x.full_in_days ? `, ${t("reports.disk_full", { count: x.full_in_days })}` : ""}`)}
      />
      <List title={t("reports.backup_title")} items={(c.backups ?? []).map((x) => `${join(x.host, x.id)}: ${t("reports.backup_last", { date: day(x.last) })}`)} />
      <List title={t("reports.disabled_title")} items={(c.disabled ?? []).map((x) => join(x.host, x.check))} />
      <List title={t("reports.maint_title")} items={(c.maintenance ?? []).map((x) => `${x.object}: ${t("reports.maint_since", { date: day(x.since) })}${x.note ? `, ${x.note}` : ""}`)} />
      <List title={t("reports.agents_title")} items={(c.agents ?? []).map((x) => `${x.host}: ${x.version}`)} />
    </>
  );
}

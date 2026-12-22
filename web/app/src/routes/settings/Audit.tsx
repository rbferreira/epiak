// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { get } from "../../api/client";
import { LoadFailed } from "../../components/LoadFailed";
import { Mark } from "../../components/Mark";
import { formatTime, useTimeZone } from "../../components/Time";
import { Select, TextField } from "../../forms/fields";
import { SettingsFrame } from "../../components/SettingsFrame";
import f from "../Form.module.css";
import { GroupHead, useView, ViewCounters } from "./ListParts";
import c from "./Lists.module.css";
import { useDebounced } from "../../components/useDebounced";
import {
  actorWords,
  auditQuery,
  auditViews,
  byDay,
  clock,
  countsQuery,
  dayTitle,
  detailWords,
  isSignin,
  matchingActions,
  objectRef,
  periods,
  type AuditView,
  type Counts,
  type Entry,
} from "./auditModel";

const PAGE = 100;

// Audit is who changed what, and when (spec 006 story 6), as a list of things (spec 079): it opens
// on the changes people made; Epiak's own work and the sign-ins are a click away. Grouped by day,
// each entry says what happened in words.
export default function Audit() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const [view, choose] = useView<AuditView>(auditViews, "people");
  const [search, setSearch] = useState("");
  const [days, setDays] = useState(7);
  const [limit, setLimit] = useState(PAGE);
  const [now] = useState(() => new Date());
  const q = useDebounced(search, 300);
  // The actions whose words, in this language, hold the search.
  const lang = i18n.language;
  const words = useMemo(() => {
    const bundle = (i18n.getResourceBundle(lang, "translation") ?? {}) as Record<string, string>;
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(bundle)) if (k.startsWith("audit.action.")) out[k.slice("audit.action.".length)] = v;
    return out;
  }, [i18n, lang]);
  const actions = matchingActions(q, words);
  const v = view ?? "people";
  const path = auditQuery(v, q, actions, days, limit, now);
  const list = useQuery({ queryKey: ["audit", path], queryFn: () => get<Entry[]>(path), placeholderData: keepPreviousData });
  const counts = useQuery({ queryKey: ["audit", "counts", countsQuery(q, actions, days, now)], queryFn: () => get<Counts>(countsQuery(q, actions, days, now)) });
  const rows = list.data ?? [];
  const n = counts.data;
  const groups = byDay(rows, tz);

  return (
    <SettingsFrame area="audit" wide>
      <ViewCounters<AuditView>
        label={t("audit.views")}
        view={v}
        onChoose={(x) => {
          setLimit(PAGE);
          choose(x);
        }}
        views={[
          { view: "people", label: t("audit.view_people"), count: n?.people, context: t("audit.ctx_people") },
          { view: "epiak", label: t("audit.view_epiak"), count: n?.epiak, context: t("audit.ctx_epiak") },
          { view: "sign_ins", label: t("audit.view_signins"), count: n?.sign_ins, context: n && n.failed_sign_ins > 0 ? t("audit.ctx_failed", { count: n.failed_sign_ins }) : t("audit.ctx_signins") },
          { view: "all", label: t("audit.view_all"), count: n?.all, context: t("audit.days", { count: days }) },
        ]}
      />

      <div className={c.tools}>
        <div className={c.search}>
          <TextField label={t("audit.search")} value={search} onChange={(x) => {
              setSearch(x);
              setLimit(PAGE);
            }} placeholder={t("audit.search_hint")} type="search" spellCheck={false} autoComplete="off" />
        </div>
        <div className={c.period}>
          <Select label={t("audit.period")} value={String(days)} onChange={(x) => {
              setDays(Number(x));
              setLimit(PAGE);
            }} options={periods.map((d) => ({ value: String(d), label: t("audit.period_days", { count: d }) }))} />
        </div>
      </div>

      <LoadFailed query={list} />
      {list.isSuccess && rows.length === 0 ? (
        <p className={c.empty}>{q ? t("audit.no_match") : t("audit.empty_" + v)}</p>
      ) : (
        <div className={c.wrap} role="region" aria-label={t("audit.list")}>
          <table className={c.table}>
            <colgroup>
              <col style={{ width: 76 }} />
              <col />
              <col style={{ width: "26%" }} />
            </colgroup>
            <thead>
              <tr>
                <th scope="col">{t("audit.when")}</th>
                <th scope="col">{t("audit.what")}</th>
                <th scope="col">{t("audit.who")}</th>
              </tr>
            </thead>
            {groups.map((g) => (
              <tbody key={g.day}>
                <GroupHead cols={3} title={dayTitle(g.day, now, i18n.language, t, tz)} count={g.entries.length} />
                {g.entries.map((e) => (
                  <AuditRow key={e.id} e={e} t={t} lang={i18n.language} tz={tz} />
                ))}
              </tbody>
            ))}
          </table>
        </div>
      )}
      {rows.length === limit && (
        <div className={c.more}>
          <button type="button" className={f.secondary} onClick={() => setLimit(limit + PAGE)}>
            {t("audit.more")}
          </button>
        </div>
      )}
    </SettingsFrame>
  );
}

// objectWords is how a row names what it is about: a host by name, a check by its name when the
// entry has it, an incident or an entry by number.
function objectWords(e: Entry, t: TFunction): { name: string; to?: string } | null {
  const ref = objectRef(e.object);
  // The configuration is already named by the action ("Configuração exportada").
  if (!ref || (ref.kind === "" && ref.name === "configuration")) return null;
  switch (ref.kind) {
    case "check":
      return { name: typeof e.detail?.name === "string" ? e.detail.name : t("audit.o.check", { id: ref.name }), to: ref.to };
    case "incident":
      return { name: t("audit.o.incident", { id: ref.name }), to: ref.to };
    case "knowledge":
      return { name: t("audit.o.knowledge", { id: ref.name }), to: ref.to };
  }
  return ref;
}

// AuditRow is one entry: when, what in words with what it touched, and who, from where.
function AuditRow({ e, t, lang, tz }: { e: Entry; t: TFunction; lang: string; tz?: string }) {
  const obj = objectWords(e, t);
  const failed = e.action === "login.failed";
  // The name a row already shows is not said again below it.
  const facts = [...detailWords(e, t, lang, tz).filter((w) => w !== obj?.name), e.action];
  const person = e.actor_kind !== "system" || e.actor_name.endsWith(" (Telegram)");
  return (
    <tr className={c.row} data-quiet={isSignin(e.action) && !failed ? "" : undefined}>
      <td className={c.cellFact}>
        <time dateTime={e.at} title={formatTime(e.at, lang, tz)} className={c.mono}>
          {clock(e.at, lang, tz)}
        </time>
      </td>
      <td className={c.cellMain}>
        <span className={c.line1}>
          <span className={c.what}>{t("audit.action." + e.action, { defaultValue: e.action })}</span>
          {obj &&
            (obj.to ? (
              <Link to={obj.to} className={`${c.objectLink} ${c.what}`}>
                {obj.name}
              </Link>
            ) : (
              <span className={`${c.objectLink} ${c.what}`}>{obj.name}</span>
            ))}
          {failed && (
            <Mark tone="medium" data-level="medium">
              {t("audit.failed")}
            </Mark>
          )}
        </span>
        <span className={c.sub} title={facts.join(" · ")}>
          {facts.join(" · ")}
        </span>
      </td>
      <td className={c.cellFact}>
        <span className={c.line1}>
          <span className={c.what}>{actorWords(e, t)}</span>
        </span>
        <span className={c.sub}>{person ? e.source || " " : t("audit.by_itself")}</span>
      </td>
    </tr>
  );
}

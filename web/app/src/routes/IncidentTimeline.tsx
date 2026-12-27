// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMemo, useState, type CSSProperties } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ago } from "../components/Time";
import { OutageBody } from "./Outage";
import type { Outage } from "./outageModel";
import { afterName, lineName, titleOf, byDay, duration, groupEvents, noted, withOutages, type IncidentSnapshot, type TimelineEvent, type TimelineGroup } from "./timeline-data";
import s from "./IncidentTimeline.module.css";

// Lines shown before "see more", and what each press adds: a long period must not build a
// thousand cards at once.
const PAGE = 30;

// IncidentTimeline is the timeline view of the Incidents screen: a line down the middle and the
// events of the period on either side of it, newest first, alternating. The symbols are those of
// DESIGN.md §4 (a diamond in the severity's color for an opening, a square for someone taking it,
// a green dot for the resolution). On a narrow screen the line moves to the left edge. A possible
// power cut is a card among them (spec 119).
export function IncidentTimeline({ events, outages, tz, now }: { events: TimelineEvent[]; outages: Outage[]; tz: string | undefined; now: number }) {
  const { t, i18n } = useTranslation();
  const [shown, setShown] = useState(PAGE);
  const groups = useMemo(() => withOutages(groupEvents(events), outages), [events, outages]);
  const dayOf = (d: Date) => new Intl.DateTimeFormat("en-CA", { timeZone: tz }).format(d);
  const today = dayOf(new Date(now));
  const days = useMemo(() => byDay(groups.slice(0, shown), (d) => new Intl.DateTimeFormat("en-CA", { timeZone: tz }).format(d)), [groups, shown, tz]);
  const hm = (d: Date) =>
    new Intl.DateTimeFormat(i18n.language, { hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone: tz }).format(d);
  const dayLabel = (d: Date) =>
    dayOf(d) === today
      ? t("incidents.today")
      : new Intl.DateTimeFormat(i18n.language, { weekday: "short", day: "2-digit", month: "short", year: "numeric", timeZone: tz }).format(d);
  let n = 0; // the card's position, for the stagger of its entrance
  return (
    <>
      <ol className={s.line}>
        {days.map((d) => (
          <li key={d.day} className={s.dayRow}>
            <h3 className={s.day}>{dayLabel(d.at)}</h3>
            <ol className={s.days}>
              {d.lines.map(({ group, side }) => (
                <Card key={group.key} group={group} side={side} index={n++} hm={hm} now={now} />
              ))}
            </ol>
          </li>
        ))}
      </ol>
      {groups.length > shown && (
        <button type="button" className={s.more} onClick={() => setShown(shown + PAGE)}>
          {t("overview.see_more", { count: groups.length - shown })}
        </button>
      )}
    </>
  );
}

function Card({ group: g, side, index, hm, now }: { group: TimelineGroup; side: "left" | "right"; index: number; hm: (d: Date) => string; now: number }) {
  const { t, i18n } = useTranslation();
  const [listed, setListed] = useState(false);
  const e = g.events[0];
  const style = { "--i": Math.min(index, 12) } as CSSProperties;
  if (g.outage) {
    return (
      <li className={s.row} data-side={side} data-severity="critical" data-kind="opened" style={style}>
        <span className={s.mark} aria-hidden="true" />
        <div className={s.card}>
          <time dateTime={g.at.toISOString()}>{hm(g.at)}</time>
          <OutageBody outage={g.outage} />
        </div>
      </li>
    );
  }
  if (!e) return null;
  const i: IncidentSnapshot = e.incident;
  const many = g.events.length > 1;
  const sameName = g.events.every((m) => m.incident.root_name === i.root_name);
  const open = !i.resolved_at;
  return (
    <li
      className={s.row}
      data-side={side}
      data-severity={i.severity}
      data-kind={e.kind}
      data-open={open ? "" : undefined}
      style={style}
    >
      <span className={s.mark} aria-hidden="true" />
      <div className={s.card}>
        <time dateTime={g.at.toISOString()}>{hm(g.at)}</time>
        <p>
          <Link to={`/incidents/${i.id}`} className={s.name}>
            {lineName(e, t)}
          </Link>
          {many && !sameName && <b className={s.count}> +{g.events.length - 1}</b>}
          {afterName(e, t)}
          {many && sameName && <b className={s.count}> · {t("timeline24.times", { count: g.events.length })}</b>}
        </p>
        <small>
          {t("severity." + i.severity)}
          {!many &&
            " · " +
              (noted(i)
                ? t("timeline24.noted")
                : e.kind === "resolved" && i.resolved_at
                ? t("timeline24.lasted", { time: duration(new Date(i.opened_at), new Date(i.resolved_at)) })
                : open
                  ? t("timeline24.open_for", { ago: ago(i.opened_at, now, i18n.language) })
                  : t("timeline24.lasted", { time: duration(new Date(i.opened_at), new Date(i.resolved_at as string)) }))}
          {many && (
            <button type="button" className={s.members} aria-expanded={listed} onClick={() => setListed(!listed)}>
              {listed ? t("timeline24.group_hide") : t("timeline24.group_show")}
            </button>
          )}
        </small>
        {many && listed && (
          <span className={s.memberList}>
            {g.events.map((m) => (
              <Link key={m.incident.id} to={`/incidents/${m.incident.id}`}>
                {sameName ? `#${m.incident.id}` : titleOf(m.incident)}
                {m.incident.resolved_at && ` · ${duration(new Date(m.incident.opened_at), new Date(m.incident.resolved_at))}`}
              </Link>
            ))}
          </span>
        )}
      </div>
    </li>
  );
}

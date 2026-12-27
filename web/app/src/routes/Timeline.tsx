// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { get } from "../api/client";
import { serverNow } from "../api/clock";
import { refetchEvery, useLive } from "../api/live";
import { can, useMe } from "../api/session";
import { ago, useTimeZone } from "../components/Time";
import { useNow } from "../components/useNow";
import { useOutagesToday } from "./Outage";
import { hourMinute } from "./settlingModel";
import { containerLines, type ContainerEvent, type ContainerLine } from "./containersModel";
import { afterName, lineName, titleOf, duration, groupEvents, lastDay, noted, withNewDevices, type IncidentSnapshot, type NewDeviceEntry, type TimelineGroup } from "./timeline-data";
import s from "./Overview.module.css";

// Lines shown before "see more": a day with many incidents must not stretch the screen.
const SHOWN = 8;

// Timeline is the last 24 hours of the overview (FR-008), newest first: the openings,
// acknowledgements and resolutions of incidents, with the symbols of DESIGN.md §4: the opening a
// diamond in the severity's color, someone taking it a square, the resolution a green dot. The
// detail of an incident still open is in its color; the text of a resolved one is gray.
export function Timeline() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const live = useLive();
  const now = useNow();
  // The window starts 24 hours before the server's now: worked out when the request is made, so the
  // query keys stay the same as the time goes by and what is on screen stays while it is asked again.
  const sinceNow = () => new Date(Math.floor(serverNow() / 60_000) * 60_000 - 86_400_000).toISOString();
  const since = sinceNow();
  const q = useQuery({
    queryKey: ["timeline"],
    queryFn: () => get<IncidentSnapshot[]>(`/incidents?state=all&limit=200&since=${encodeURIComponent(sinceNow())}`),
    refetchInterval: refetchEvery(live),
  });
  // Spec 066: devices discovery saw for the first time are a second kind of entry. Discovery is for
  // administrators, so only they ask; a failure leaves the incidents alone.
  const me = useMe().data;
  const found = useQuery({
    queryKey: ["timeline-new-devices"],
    queryFn: () => get<{ devices: NewDeviceEntry[] }>(`/discovery/new-devices?since=${encodeURIComponent(sinceNow())}`),
    enabled: can(me, "admin"),
    refetchInterval: refetchEvery(live),
    retry: false,
  });
  // Spec 081: what containers did (an exit nobody asked for, a new image, a kill for memory, a
  // vanishing) is information, never an incident: a few lines, one per host, kind and hour.
  const containers = useQuery({
    queryKey: ["containers", "events", "day"],
    queryFn: () => get<{ events: ContainerEvent[] }>(`/containers/events?since=${encodeURIComponent(sinceNow())}`),
    refetchInterval: refetchEvery(live),
    retry: false,
  });
  const cut = useOutagesToday().length > 0; // the card over the counters says it (spec 119)
  const events = useMemo(() => (q.data ? lastDay(q.data, new Date(since)) : []), [q.data, since]);
  const happened = useMemo(() => containerLines(containers.data?.events ?? [], new Date(since)), [containers.data, since]);
  const lines = useMemo(() => withNewDevices(groupEvents(events), found.data?.devices ?? [], new Date(since), happened), [events, found.data, since, happened]);
  const groups = lines;
  const eventCount = events.length + lines.filter((l) => l.device || l.containers).length;
  const [all, setAll] = useState(false);
  const openCount = q.data?.filter((i) => !i.resolved_at).length ?? 0;
  const hm = (d: Date) => hourMinute(d.toISOString(), i18n.language, tz);
  const day = (d: Date) => new Intl.DateTimeFormat("en-CA", { timeZone: tz }).format(d);
  const today = day(new Date(now));

  return (
    <section className={s.panel} aria-labelledby="timeline-title">
      <div className={s.head}>
        <h2 id="timeline-title">{t("timeline24.title")}</h2>
        {q.data && (
          <span className={s.hint}>
            {t("timeline24.summary", { count: eventCount })}
            {openCount > 0 && ` · ${t("timeline24.open", { count: openCount })}`}
          </span>
        )}
      </div>
      {q.isPending ? (
        <p className={s.calm} data-motion="wait">{t("common.loading")}</p>
      ) : eventCount === 0 ? (
        <p className={s.calm}>{t(cut ? "timeline24.empty_but_outage" : "timeline24.empty")}</p>
      ) : (
        <>
          <ol className={s.timeline}>
            {(all ? groups : groups.slice(0, SHOWN)).map((l) =>
              l.device ? (
                <NewDeviceLine key={`device-${l.device.id}`} device={l.device} at={l.at} hm={hm} today={today} day={day} />
              ) : l.containers ? (
                <ContainerLineItem key={`containers-${l.containers.host}-${l.containers.kind}-${l.at.getTime()}`} line={l.containers} hm={hm} today={today} day={day} />
              ) : (
                <Line key={l.group.key} group={l.group} hm={hm} today={today} day={day} now={now} />
              ),
            )}
          </ol>
          {groups.length > SHOWN && (
            <button type="button" className={s.seeMore} aria-expanded={all} onClick={() => setAll(!all)}>
              {all ? t("overview.see_less") : t("overview.see_more", { count: groups.length - SHOWN })}
            </button>
          )}
        </>
      )}
      <div className={s.foot}>
        <Link to="/incidents?view=timeline" className={s.footLink}>
          {t("overview.timeline_full")}
        </Link>
      </div>
    </section>
  );
}

// NewDeviceLine is a device found for the first time (issue #125): information only, so the hollow
// gray diamond of DESIGN.md §4, and a link to the Found list. It is not an incident.
function NewDeviceLine({ device, at, hm, day, today }: { device: NewDeviceEntry; at: Date; hm: (d: Date) => string; day: (d: Date) => string; today: string }) {
  const { t } = useTranslation();
  return (
    <li data-kind="device">
      <time dateTime={at.toISOString()}>
        {hm(at)}
        {day(at) !== today && <small>{t("timeline24.yesterday")}</small>}
      </time>
      <span className={s.diamond} aria-hidden="true" />
      <p>
        {t("timeline24.new_device_lead")}{" "}
        <Link to="/discovery" className={s.evName}>
          {device.name || device.address}
        </Link>{" "}
        {t("timeline24.new_device")}
        <small>{t("timeline24.new_device_at", { address: device.address })}</small>
      </p>
    </li>
  );
}

// ContainerLineItem is what containers of a host did in an hour (spec 081): information only, so the
// hollow gray diamond, and a link to the container, or to the host when there are several.
function ContainerLineItem({ line, hm, day, today }: { line: ContainerLine; hm: (d: Date) => string; day: (d: Date) => string; today: string }) {
  const { t } = useTranslation();
  const many = line.containers.length > 1 || line.count > 1;
  const shown = line.titles.slice(0, 3);
  return (
    <li data-kind="container">
      <time dateTime={line.at.toISOString()}>
        {hm(line.at)}
        {day(line.at) !== today && <small>{t("timeline24.yesterday")}</small>}
      </time>
      <span className={s.diamond} aria-hidden="true" />
      <p>
        {many ? (
          <>
            {t(`timeline24.${line.kind}_many`, { count: line.count })}{" "}
            <Link to={`/hosts/${encodeURIComponent(line.host)}`} className={s.evName}>
              {line.host}
            </Link>
          </>
        ) : (
          <>
            {t("timeline24.container_lead")}{" "}
            <Link to={`/hosts/${encodeURIComponent(line.host)}/containers/${encodeURIComponent(line.containers[0] ?? "")}`} className={s.evName}>
              {line.titles[0]}
            </Link>{" "}
            {t("timeline24.container_on", { host: line.host })} {t(`timeline24.${line.kind}`)}
          </>
        )}
        <small>
          {many ? shown.join(", ") + (line.containers.length > shown.length ? " " + t("timeline24.container_more", { count: line.containers.length - shown.length }) : "") : null}
        </small>
      </p>
    </li>
  );
}

// Line is one row: an event, or the events of one kind that read the same in the same minute, with
// their number and a button that lists them.
function Line({
  group: g,
  hm,
  day,
  today,
  now,
}: {
  group: TimelineGroup;
  hm: (d: Date) => string;
  day: (d: Date) => string;
  today: string;
  now: number;
}) {
  const { t, i18n } = useTranslation();
  const [listed, setListed] = useState(false);
  const e = g.events[0];
  if (!e) return null;
  const i = e.incident;
  const many = g.events.length > 1;
  const sameName = g.events.every((m) => m.incident.root_name === i.root_name);
  const open = !i.resolved_at;
  return (
    <li data-severity={i.severity} data-kind={e.kind} data-open={open ? "" : undefined} data-done={!open ? "" : undefined}>
      <time dateTime={g.at.toISOString()}>
        {hm(g.at)}
        {day(g.at) !== today && <small>{t("timeline24.yesterday")}</small>}
      </time>
      <span className={s.diamond} aria-hidden="true" />
      <p>
        <Link to={`/incidents/${i.id}`} className={s.evName}>
          {lineName(e, t)}
        </Link>
        {many && !sameName && <b className={s.count}> +{g.events.length - 1}</b>}
        {afterName(e, t)}
        {many && sameName && <b className={s.count}> · {t("timeline24.times", { count: g.events.length })}</b>}
        <small>
          {t("severity." + i.severity)}
          {many
            ? ""
            : " · "}
          {many
            ? ""
            : noted(i)
              ? t("timeline24.noted")
              : e.kind === "resolved" && i.resolved_at
              ? t("timeline24.lasted", { time: duration(new Date(i.opened_at), new Date(i.resolved_at)) })
              : open
                ? t("timeline24.open_for", { ago: ago(i.opened_at, now, i18n.language) })
                : t("timeline24.lasted", { time: duration(new Date(i.opened_at), new Date(i.resolved_at as string)) })}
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
      </p>
    </li>
  );
}

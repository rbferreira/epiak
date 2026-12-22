// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useMemo, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, get, put } from "../../api/client";
import { Empty } from "../../components/Empty";
import { SettingsFrame } from "../../components/SettingsFrame";
import { formatTime, usableZone, useTimeZone } from "../../components/Time";
import { Select, TextField } from "../../forms/fields";
import { placeError } from "../../forms/useForm";
import { Conflict } from "../../forms/Conflict";
import { SaveBar } from "../../forms/SaveBar";
import { useUnsaved } from "../../forms/useUnsaved";
import f from "../Form.module.css";
import type { Channel } from "./Channels";
import s from "./Routing.module.css";
import {
  blankRule,
  blankSchedule,
  memberLabel,
  move,
  removeSchedule,
  renameSchedule,
  severities,
  toBody,
  toDraft,
  toggle,
  weekdayKeys,
  type Draft,
  type OnCall,
  type RoutingView,
  type ScheduleDraft,
} from "./routingModel";

interface User {
  id: number;
  username: string;
}

// Routing is Settings › Routing and on-call (spec 060): the rules that choose which channels an
// incident reaches, by severity and label (the first that matches decides), and the weekly
// rotations a rule can send to. One Save writes both.
export default function Routing() {
  const { t } = useTranslation();
  const q = useQuery({ queryKey: ["routing"], queryFn: () => get<RoutingView>("/routing") });
  const channels = useQuery({ queryKey: ["channels"], queryFn: () => get<Channel[]>("/channels") });
  const users = useQuery({ queryKey: ["users"], queryFn: () => get<User[]>("/users") });
  return (
    <SettingsFrame area="routing">
      {users.isError && !(users.error instanceof ApiError && users.error.status === 403) && (
        <p className={f.error} role="alert">
          {t("common.load_failed")}
        </p>
      )}
      {q.data && channels.data ? (
        <RoutingForm saved={q.data} channels={channels.data.map((c) => c.name)} users={(users.data ?? []).map((u) => u.username)} />
      ) : (q.isError && !q.data) || (channels.isError && !channels.data) ? (
        <p className={f.error} role="alert">
          {t("common.load_failed")}
        </p>
      ) : (
        <p role="status">…</p>
      )}
    </SettingsFrame>
  );
}

function RoutingForm({ saved, channels, users }: { saved: RoutingView; channels: string[]; users: string[] }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const zone = useTimeZone() ?? Intl.DateTimeFormat().resolvedOptions().timeZone;
  const [d, setD] = useState<Draft>(() => toDraft(saved));
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(false);
  const [error, setError] = useState("");
  // The version the draft is based on: it moves only when the draft takes the server's, so a save
  // after someone else's meets the conflict instead of overwriting it (If-Match).
  const [based, setBased] = useState(saved.version);
  const [conflict, setConflict] = useState<RoutingView | null>(null);
  const dRef = useRef(d);
  dRef.current = d;
  // New data from the server (another tab, a refetch) replaces the draft only while the person has
  // not edited it, as Ai.tsx does; the draft survives a refetch. Our own save sets the draft to the
  // answer itself and marks it taken (below), so no flag waits for a refresh that may never come.
  const lastSaved = useRef(saved);
  useEffect(() => {
    if (lastSaved.current === saved) return;
    const before = JSON.stringify(toBody(toDraft(lastSaved.current)));
    lastSaved.current = saved;
    if (JSON.stringify(toBody(dRef.current)) === before) {
      setD(toDraft(saved));
      setBased(saved.version);
    }
  }, [saved]);
  const savedBody = useMemo(() => toBody(toDraft(saved)), [saved]);
  const draftBody = useMemo(() => toBody(d), [d]);
  const dirty = useMemo(() => JSON.stringify(draftBody) !== JSON.stringify(savedBody), [draftBody, savedBody]);
  const changes = useMemo(() => {
    if (!dirty) return [];
    const out: string[] = [];
    if (JSON.stringify(draftBody.rules) !== JSON.stringify(savedBody.rules)) out.push(t("routing.rules_title"));
    if (JSON.stringify(draftBody.schedules) !== JSON.stringify(savedBody.schedules)) out.push(t("routing.schedules_title"));
    return out;
  }, [dirty, draftBody, savedBody, t]);
  const leave = useUnsaved(dirty);
  const edit = (next: Draft) => {
    setD(next);
    setDone(false);
    setError("");
  };
  const scheduleOptions = d.schedules.filter((x) => x.name).map((x) => ({ value: x.ref, label: x.name }));

  // takeTheirs adopts the newer version after a conflict: with its content (reload) or keeping this
  // draft to save over it (overwrite).
  const takeTheirs = (theirs: RoutingView, content: boolean) => {
    lastSaved.current = theirs;
    qc.setQueryData(["routing"], theirs);
    setBased(theirs.version);
    if (content) setD(toDraft(theirs));
    setConflict(null);
  };

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    setBusy(true);
    setError("");
    try {
      const out = await put<RoutingView>("/routing", toBody(d), { ifMatch: based });
      lastSaved.current = out; // taken: the effect above has nothing to add for our own answer
      setD(toDraft(out));
      setBased(out.version);
      setConflict(null);
      qc.setQueryData(["routing"], out);
      setDone(true);
      void qc.invalidateQueries({ queryKey: ["routing"] });
    } catch (e) {
      const p = placeError(e, t("common.network_error"));
      if (p.conflict) {
        try {
          setConflict(await get<RoutingView>("/routing"));
          return;
        } catch (again) {
          const q = placeError(again, t("common.network_error"));
          setError(q.form ?? Object.values(q.fields)[0] ?? t("common.network_error")); // never mute
          return;
        }
      }
      setError(Object.values(p.fields)[0] ?? p.form ?? t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <form className={s.form} onSubmit={save} aria-label={t("settings.area.routing.title")}>
      <div className={f.sections}>
        <section className={f.section} aria-labelledby="routing-rules">
          <div className={f.about}>
            <h2 id="routing-rules">{t("routing.rules_title")}</h2>
            <p>{t("routing.rules_explain")}</p>
            <p>{t("routing.fallback_note")}</p>
          </div>
          <div className={s.list}>
            {d.rules.length === 0 ? (
              <Empty
                action={
                  <button type="button" className={f.secondary} onClick={() => edit({ ...d, rules: [...d.rules, blankRule()] })}>
                    {t("routing.add_rule")}
                  </button>
                }
              >
                {t("routing.none_rules")}
              </Empty>
            ) : (
              <>
                {d.rules.map((r, i) => {
                  const set = (next: Partial<typeof r>) => edit({ ...d, rules: d.rules.map((x, j) => (j === i ? { ...x, ...next } : x)) });
                  return (
                    <div key={i} className={s.card} role="group" aria-label={t("routing.rule_n", { n: i + 1 })}>
                      <div className={s.head}>
                        <h3>{t("routing.rule_n", { n: i + 1 })}</h3>
                        <div className={s.tools}>
                          <button type="button" className={f.secondary} disabled={i === 0} onClick={() => edit({ ...d, rules: move(d.rules, i, -1) })}>
                            {t("routing.move_up")}
                          </button>
                          <button type="button" className={f.secondary} disabled={i === d.rules.length - 1} onClick={() => edit({ ...d, rules: move(d.rules, i, 1) })}>
                            {t("routing.move_down")}
                          </button>
                          <button type="button" className={f.secondary} onClick={() => edit({ ...d, rules: d.rules.filter((_, j) => j !== i) })}>
                            {t("routing.remove")}
                          </button>
                        </div>
                      </div>
                      <Checks legend={t("routing.severities")} hint={t("routing.severities_hint")} options={severities.map((v) => ({ value: v, label: t("severity." + v) }))} value={r.severities} onChange={(v) => set({ severities: v })} />
                      <TextField label={t("routing.labels")} hint={t("routing.labels_hint")} example="env=prod, tier" value={r.labels} onChange={(v) => set({ labels: v })} spellCheck={false} />
                      <Checks legend={t("routing.channels")} empty={t("routing.no_channels_yet")} options={channels.map((v) => ({ value: v, label: v }))} value={r.channels} onChange={(v) => set({ channels: v })} />
                      {scheduleOptions.length > 0 && (
                        <Checks legend={t("routing.on_call")} options={scheduleOptions} value={r.on_call} onChange={(v) => set({ on_call: v })} />
                      )}
                    </div>
                  );
                })}
                <div className={f.buttons}>
                  <button type="button" className={f.secondary} onClick={() => edit({ ...d, rules: [...d.rules, blankRule()] })}>
                    {t("routing.add_rule")}
                  </button>
                </div>
              </>
            )}
          </div>
        </section>

        <section className={f.section} aria-labelledby="routing-schedules">
          <div className={f.about}>
            <h2 id="routing-schedules">{t("routing.schedules_title")}</h2>
            <p>{t("routing.schedules_explain")}</p>
          </div>
          <div className={s.list}>
            {d.schedules.length === 0 ? (
              <Empty
                action={
                  <button type="button" className={f.secondary} onClick={() => edit({ ...d, schedules: [...d.schedules, blankSchedule(nextName(d.schedules), zone)] })}>
                    {t("routing.add_schedule")}
                  </button>
                }
              >
                {t("routing.none_schedules")}
              </Empty>
            ) : (
              <>
                {d.schedules.map((sc, i) => (
                  <ScheduleCard
                    key={i}
                    schedule={sc}
                    index={i}
                    now={saved.on_call.find((o) => o.schedule === sc.name && saved.schedules.some((x) => x.name === sc.name))}
                    channels={channels}
                    users={users}
                    onChange={(next) => edit({ ...d, schedules: d.schedules.map((x, j) => (j === i ? next : x)) })}
                    onRename={(name) => edit(renameSchedule(d, i, name))}
                    onRemove={() => edit(removeSchedule(d, i))}
                  />
                ))}
                <div className={f.buttons}>
                  <button type="button" className={f.secondary} onClick={() => edit({ ...d, schedules: [...d.schedules, blankSchedule(nextName(d.schedules), zone)] })}>
                    {t("routing.add_schedule")}
                  </button>
                </div>
              </>
            )}
          </div>
        </section>
      </div>
      {conflict && (
        <Conflict
          mine={draftBody}
          theirs={toBody(toDraft(conflict))}
          label={(k) => (k === "rules" ? t("routing.rules_title") : k === "schedules" ? t("routing.schedules_title") : k)}
          onReload={() => takeTheirs(conflict, true)}
          onOverwrite={() => takeTheirs(conflict, false)}
        />
      )}
      {error && (
        <p className={f.error} role="alert">
          {error}
        </p>
      )}
      <SaveBar dirty={dirty} saving={busy} saved={done} changes={changes} onDiscard={() => edit(toDraft(saved))} />
      {leave}
    </form>
  );
}

// nextName is a name for a new schedule that no other has: oncall, oncall-2, ...
function nextName(list: ScheduleDraft[]): string {
  const taken = new Set(list.flatMap((x) => [x.name, x.ref]));
  for (let n = 1; ; n++) {
    const name = n === 1 ? "oncall" : `oncall-${n}`;
    if (!taken.has(name)) return name;
  }
}

// Checks is a set of choices written as toggles: which of the options are on.
function Checks({ legend, hint, empty, options, value, onChange }: { legend: string; hint?: string; empty?: string; options: { value: string; label: string }[]; value: string[]; onChange: (v: string[]) => void }) {
  return (
    <fieldset className={s.group}>
      <legend>{legend}</legend>
      {hint && <p className={s.note}>{hint}</p>}
      {options.length === 0 && empty && <p className={s.note}>{empty}</p>}
      <div className={s.checks}>
        {options.map((o) => (
          <label key={o.value} className={s.check}>
            <input type="checkbox" checked={value.includes(o.value)} onChange={() => onChange(toggle(value, o.value))} />
            {o.label}
          </label>
        ))}
      </div>
    </fieldset>
  );
}

function ScheduleCard({
  schedule: sc,
  index,
  now,
  channels,
  users,
  onChange,
  onRename,
  onRemove,
}: {
  schedule: ScheduleDraft;
  index: number;
  now?: OnCall;
  channels: string[];
  users: string[];
  onChange: (s: ScheduleDraft) => void;
  onRename: (name: string) => void;
  onRemove: () => void;
}) {
  const { t, i18n } = useTranslation();
  const id = useId();
  const set = (next: Partial<ScheduleDraft>) => onChange({ ...sc, ...next });
  const setMember = (i: number, next: Partial<ScheduleDraft["members"][number]>) => set({ members: sc.members.map((m, j) => (j === i ? { ...m, ...next } : m)) });
  const when = (iso: string) => formatTime(iso, i18n.language, usableZone(sc.timezone));
  return (
    <div className={s.card} role="group" aria-label={sc.name || t("routing.schedule_n", { n: index + 1 })}>
      <div className={s.head}>
        <h3>{sc.name || t("routing.schedule_n", { n: index + 1 })}</h3>
        <div className={s.tools}>
          <button type="button" className={f.secondary} onClick={onRemove}>
            {t("routing.remove")}
          </button>
        </div>
      </div>
      {now?.now && (
        <p className={s.who}>
          <span>
            {t("routing.on_call_now")}: <strong>{memberLabel(now.now.member)}</strong> · {t("routing.until", { when: when(now.now.end) })}
          </span>
          {now.next && (
            <span>
              {t("routing.next")}: <strong>{memberLabel(now.next.member)}</strong> · {t("routing.from", { when: when(now.next.start) })}
            </span>
          )}
        </p>
      )}
      <div className={s.fields}>
        <TextField label={t("routing.schedule_name")} value={sc.name} onChange={onRename} spellCheck={false} required />
        <TextField label={t("routing.timezone")} hint={t("routing.timezone_hint")} example="America/Sao_Paulo" value={sc.timezone} onChange={(v) => set({ timezone: v })} spellCheck={false} required />
        <Select label={t("routing.weekday")} value={String(sc.weekday)} onChange={(v) => set({ weekday: Number(v) })} options={weekdayKeys.map((k, n) => ({ value: String(n), label: t("weekday." + k) }))} />
        <TextField label={t("routing.handover")} type="time" value={sc.handover} onChange={(v) => set({ handover: v })} required />
        <TextField label={t("routing.starts_on")} hint={t("routing.starts_on_hint")} type="date" value={sc.starts_on} onChange={(v) => set({ starts_on: v })} />
      </div>
      <ol className={s.members} aria-label={t("routing.members")}>
        {sc.members.map((m, i) => (
          <li key={i} className={s.member}>
            <div className={s.head}>
              <h3 id={`${id}-${i}`}>{t("routing.member_n", { n: i + 1 })}</h3>
              <div className={s.tools}>
                <button type="button" className={f.secondary} disabled={i === 0} onClick={() => set({ members: move(sc.members, i, -1) })}>
                  {t("routing.move_up")}
                </button>
                <button type="button" className={f.secondary} disabled={i === sc.members.length - 1} onClick={() => set({ members: move(sc.members, i, 1) })}>
                  {t("routing.move_down")}
                </button>
                <button type="button" className={f.secondary} disabled={sc.members.length === 1} onClick={() => set({ members: sc.members.filter((_, j) => j !== i) })}>
                  {t("routing.remove")}
                </button>
              </div>
            </div>
            <Select
              label={t("routing.user")}
              value={m.user ?? ""}
              onChange={(v) => setMember(i, { user: v })}
              options={[{ value: "", label: t("routing.no_user") }, ...users.map((u) => ({ value: u, label: u }))]}
            />
            <Checks legend={t("routing.channels")} empty={t("routing.no_channels_yet")} options={channels.map((v) => ({ value: v, label: v }))} value={m.channels} onChange={(v) => setMember(i, { channels: v })} />
          </li>
        ))}
      </ol>
      <div className={f.buttons}>
        <button type="button" className={f.secondary} onClick={() => set({ members: [...sc.members, { channels: [] }] })}>
          {t("routing.add_member")}
        </button>
      </div>
    </div>
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent, type ReactNode } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, del, get, patch, post } from "../../api/client";
import { ago, dayTime, formatTime, useTimeZone } from "../../components/Time";
import { useNow } from "../../components/useNow";
import { Conflict } from "../../forms/Conflict";
import { Confirm } from "../../forms/Confirm";
import { DurationField, Select, TextField } from "../../forms/fields";
import { useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import { useDebounced } from "../../components/useDebounced";
import { SettingsFrame } from "../../components/SettingsFrame";
import { duration } from "../availability-data";
import f from "../Form.module.css";
import h from "../Host.module.css";
import s from "../../forms/Forms.module.css";
import { GroupHead, RowMenu, useView, ViewCounters } from "./ListParts";
import c from "./Lists.module.css";
import k from "./Settings.module.css";
import { calendarDays, dayKey, fromLocalInput, toLocalInput, maintenanceViews, objectLink, openOn, phaseGroups, phaseOf, until, viewCounts, type MaintenanceView } from "./maintenanceModel";

export type Kind = "switch" | "once" | "weekly" | "monthly" | "cron";
export const weekdays = ["mon", "tue", "wed", "thu", "fri", "sat", "sun"];

export interface Window {
  id?: number;
  object: string;
  kind: Kind;
  starts_at?: string | null;
  ends_at?: string | null;
  weekdays?: string[] | null;
  month_day?: number;
  month_week?: number;
  month_weekday?: string;
  cron?: string;
  local_start?: string;
  duration_s?: number;
  note: string;
  version?: number;
  active_now?: boolean;
  next_start?: string | null;
  created_by?: string;
}

interface Run {
  starts_at: string;
  ends_at: string | null;
}

// body keeps only what the window's kind uses, so the API sees one clear request.
export function body(w: Window): Record<string, unknown> {
  const out: Record<string, unknown> = { object: w.object, kind: w.kind, note: w.note };
  switch (w.kind) {
    case "switch":
      out.active = true;
      break;
    case "once":
      out.starts_at = w.starts_at;
      out.ends_at = w.ends_at;
      break;
    case "weekly":
      Object.assign(out, { weekdays: w.weekdays ?? [], local_start: w.local_start, duration_s: w.duration_s });
      break;
    case "monthly":
      Object.assign(out, w.month_week ? { month_week: w.month_week, month_weekday: w.month_weekday } : { month_day: w.month_day });
      Object.assign(out, { local_start: w.local_start, duration_s: w.duration_s });
      break;
    case "cron":
      Object.assign(out, { cron: w.cron, duration_s: w.duration_s });
      break;
  }
  return out;
}

// The labels of the fields a window sends (body), as the form names them.
const fieldLabels: Record<string, string> = {
  object: "maintenance.object",
  kind: "maintenance.kind",
  active: "maintenance.kind",
  starts_at: "maintenance.starts_at",
  ends_at: "maintenance.ends_at",
  weekdays: "maintenance.weekdays",
  month_day: "maintenance.month_day_field",
  month_week: "maintenance.month_day_field",
  month_weekday: "maintenance.month_day_field",
  cron: "maintenance.cron",
  local_start: "maintenance.local_start",
  duration_s: "maintenance.duration",
  note: "maintenance.note",
};

const blank = (object = ""): Window => ({ object, kind: "weekly", weekdays: ["sun"], local_start: "02:00", duration_s: 7200, note: "" });

// objectName is how a maintenance object reads: a host's name, a check as host/check.
function useObjects() {
  const hosts = useQuery({ queryKey: ["hosts", "names"], queryFn: () => get<{ name: string }[]>("/hosts") });
  const checks = useQuery({ queryKey: ["checks", "all"], queryFn: () => get<{ id: number; name: string; host?: string }[]>("/checks") });
  const options = [
    ...(hosts.data ?? []).map((x) => ({ value: "host:" + x.name, label: x.name })),
    ...(checks.data ?? []).map((x) => ({ value: "check:" + x.id, label: (x.host ? x.host + "/" : "") + x.name })),
  ];
  const name = (key: string) => options.find((o) => o.value === key)?.label ?? key.replace(/^(host|check):/, "");
  return { options, name };
}

// Maintenance is planned work (spec 006 story 3) as a list of things (spec 079): it opens on what
// runs now and what is planned, the windows that are over a click away; a calendar of the next 30
// days for the windows that still run, and a form that shows when a window will run before it is
// saved.
export default function Maintenance() {
  const { t } = useTranslation();
  const list = useQuery({ queryKey: ["maintenance"], queryFn: () => get<Window[]>("/maintenance") });
  const objects = useObjects();
  const [editing, setEditing] = useState<Window | null>(null);
  const [menu, setMenu] = useState<number | null>(null);
  const [removing, setRemoving] = useState<Window | null>(null);
  const windows = list.data ?? [];
  const n = viewCounts(windows);
  const [view, choose] = useView<MaintenanceView>(maintenanceViews, list.isSuccess ? openOn(windows) : null);
  const groups = view ? phaseGroups(windows, view, objects.name) : [];
  const running = windows.filter((w) => phaseOf(w) !== "ended");
  return (
    <SettingsFrame
      area="maintenance"
      wide
      actions={
        <button type="button" className={editing !== null ? f.secondary : f.primary} disabled={editing !== null} onClick={() => setEditing(blank())}>
          {t("maintenance.add")}
        </button>
      }
    >
      {editing && !editing.id && <WindowForm initial={editing} objects={objects.options} onDone={() => setEditing(null)} />}
      {list.isSuccess && windows.length === 0 ? (
        <p className={c.empty}>{t("maintenance.none")}</p>
      ) : (
        <>
          <ViewCounters<MaintenanceView>
            label={t("maintenance.views")}
            view={view}
            onChoose={choose}
            views={[
              { view: "current", label: t("maintenance.view_current"), count: list.isSuccess ? n.current : undefined, context: [t("maintenance.ctx_now", { count: n.now }), t("maintenance.ctx_next", { count: n.next })].join(" · ") },
              { view: "ended", label: t("maintenance.view_ended"), count: list.isSuccess ? n.ended : undefined, context: t("maintenance.ctx_ended") },
              { view: "all", label: t("maintenance.view_all"), count: list.isSuccess ? n.all : undefined, context: "" },
            ]}
          />
          {view && groups.length === 0 ? (
            <p className={c.empty}>{t("maintenance.empty_" + view)}</p>
          ) : (
            <div className={c.wrap} role="region" aria-label={t("maintenance.list")}>
              <table className={c.table}>
                <colgroup>
                  <col />
                  <col style={{ width: 210 }} />
                  <col style={{ width: 200 }} />
                </colgroup>
                <thead>
                  <tr>
                    <th scope="col">{t("maintenance.col_window")}</th>
                    <th scope="col">{t("maintenance.col_when")}</th>
                    <th scope="col">
                      <span className={c.sr}>{t("lists.col_actions")}</span>
                    </th>
                  </tr>
                </thead>
                {groups.map((g) => (
                  <tbody key={g.phase}>
                    <GroupHead cols={3} title={t("maintenance.group_" + g.phase)} count={g.windows.length} />
                    {g.windows.map((w) => (
                      <WindowRow
                        key={w.id}
                        w={w}
                        name={objects.name(w.object)}
                        editing={editing?.id === w.id}
                        onEdit={() => setEditing(w)}
                        onRemove={() => setRemoving(w)}
                        menuOpen={menu === w.id}
                        onMenu={(open) => setMenu(open ? (w.id ?? null) : null)}
                        form={editing && editing.id === w.id ? <WindowForm key={w.id} initial={editing} objects={objects.options} onDone={() => setEditing(null)} /> : null}
                      />
                    ))}
                  </tbody>
                ))}
              </table>
            </div>
          )}
          {view !== "ended" && running.length > 0 && (
            <>
              <h2 className={f.legend}>{t("maintenance.calendar")}</h2>
              <Calendar windows={running} name={objects.name} />
            </>
          )}
        </>
      )}
      {removing && <RemoveWindow w={removing} onDone={() => setRemoving(null)} />}
    </SettingsFrame>
  );
}

// withSaved is the list with a window just saved, in its place or at the end.
const withSaved = (all: Window[], saved: Window) =>
  all.some((x) => x.id === saved.id) ? all.map((x) => (x.id === saved.id ? saved : x)) : [...all, saved];

// describe says a window's schedule in a few words.
function describe(w: Window, t: TFunction): string {
  const dur = w.duration_s ? ` · ${duration(w.duration_s)}` : "";
  switch (w.kind) {
    case "switch":
      return t("maintenance.kind_switch");
    case "once":
      return t("maintenance.kind_once");
    case "weekly":
      return `${(w.weekdays ?? []).map((d) => t("weekday." + d)).join(", ")} ${w.local_start}${dur}`;
    case "monthly":
      return (w.month_week ? t("maintenance.month_week", { n: w.month_week, day: t("weekday." + w.month_weekday) }) : t("maintenance.month_day", { n: w.month_day })) + ` ${w.local_start}${dur}`;
    case "cron":
      return `cron ${w.cron}${dur}`;
  }
}

// WindowRow is one window: what it is for and its schedule, when it runs or ran, and its one action,
// ending it while it runs or editing it while it is planned; the rest in the menu.
function WindowRow({
  w,
  name,
  editing,
  onEdit,
  onRemove,
  menuOpen,
  onMenu,
  form,
}: {
  w: Window;
  name: string;
  editing: boolean;
  onEdit: () => void;
  onRemove: () => void;
  menuOpen: boolean;
  onMenu: (open: boolean) => void;
  form: ReactNode;
}) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const qc = useQueryClient();
  const now = useNow();
  const [error, setError] = useState<string | null>(null);
  const phase = phaseOf(w);
  const to = objectLink(w.object);
  const endable = phase === "now" && (w.kind === "switch" || w.kind === "once");
  const endNow = async () => {
    setError(null);
    try {
      // The server ends it at its own now; the browser's clock may be minutes off.
      await patch(`/maintenance/${w.id}`, { active: false }, { ifMatch: w.version });
      await qc.invalidateQueries({ queryKey: ["maintenance"] });
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  const short = (iso: string) => dayTime(iso, i18n.language, tz);
  const when =
    phase === "now"
      ? w.ends_at && (w.kind === "once" || w.kind === "switch")
        ? { line: t("maintenance.until_short", { when: until(w.ends_at, now, i18n.language) }), sub: short(w.ends_at), iso: w.ends_at }
        : { line: t("maintenance.active_now"), sub: w.kind === "switch" ? t("maintenance.until_ended") : "", iso: null }
      : phase === "next" && w.next_start
        ? { line: until(w.next_start, now, i18n.language), sub: short(w.next_start), iso: w.next_start }
        : w.ends_at
          ? { line: t("maintenance.ended_ago", { when: ago(w.ends_at, now, i18n.language) }), sub: short(w.ends_at), iso: w.ends_at }
          : { line: t("maintenance.over"), sub: "", iso: null };
  const facts = [phase === "ended" && w.kind === "switch" ? t("maintenance.kind_switch_ended") : describe(w, t), w.note, w.created_by ? t("maintenance.by", { name: w.created_by }) : ""].filter(Boolean);
  const items = [
    ...(phase === "next" || editing ? [] : [{ label: t("checkform.edit"), onClick: onEdit }]),
    { label: t("maintenance.remove"), onClick: onRemove, danger: true },
  ];
  return (
    <>
      <tr className={c.row} data-quiet={phase === "ended" ? "" : undefined}>
        <td className={c.cellMain}>
          <span className={c.line1}>
            {to ? (
              <Link to={to} className={c.name}>
                {name}
              </Link>
            ) : (
              <span className={c.name}>{name}</span>
            )}
          </span>
          <span className={c.sub} title={facts.join(" · ")}>
            {facts.join(" · ")}
          </span>
          {error && (
            <span className={f.error} role="alert">
              {error}
            </span>
          )}
        </td>
        <td className={c.cellFact}>
          <span className={c.line1}>{when.iso ? <time dateTime={when.iso} title={formatTime(when.iso, i18n.language, tz)}>{when.line}</time> : when.line}</span>
          {when.sub && <span className={c.sub}>{when.sub}</span>}
        </td>
        <td className={c.cellActions}>
          <span className={c.actions}>
            {endable ? (
              <button type="button" className={`${f.secondary} ${k.rowAction}`} onClick={endNow}>
                {t("maintenance.end_now")}
              </button>
            ) : phase === "next" && !editing ? (
              <button type="button" className={`${f.secondary} ${k.rowAction}`} onClick={onEdit}>
                {t("checkform.edit")}
              </button>
            ) : null}
            <RowMenu name={name} items={items} open={menuOpen} onOpen={onMenu} />
          </span>
        </td>
      </tr>
      {form && (
        <tr className={c.formRow}>
          <td colSpan={3}>
            <div data-motion="grow">
              <div>{form}</div>
            </div>
          </td>
        </tr>
      )}
    </>
  );
}

// RemoveWindow asks before a window is removed, saying what that does now.
function RemoveWindow({ w, onDone }: { w: Window; onDone: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [error, setError] = useState<string | null>(null);
  const remove = async () => {
    try {
      await del(`/maintenance/${w.id}`, { ifMatch: w.version });
      await qc.invalidateQueries({ queryKey: ["maintenance"] });
      onDone();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  return (
    <Confirm
      open
      title={t("maintenance.remove_title")}
      consequences={[t(w.active_now ? "maintenance.remove_active" : w.next_start ? "maintenance.remove_future" : "maintenance.remove_ended")]}
      action={t("maintenance.remove")}
      danger
      error={error}
      onConfirm={remove}
      onCancel={onDone}
    />
  );
}

function WindowForm({ initial, objects, onDone }: { initial: Window; objects: { value: string; label: string }[]; onDone: () => void }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const qc = useQueryClient();
  const id = useId();
  const form = useForm<Window>(
    initial,
    async () => {
      const fresh = (await get<Window[]>("/maintenance")).find((x) => x.id === initial.id);
      if (!fresh) throw new Error("gone");
      return fresh;
    },
    t("common.network_error"),
  );
  const { draft: w, errors, formError, saving, dirty } = form;
  const leave = useUnsaved(dirty);
  const set = (patchW: Partial<Window>) => (Object.keys(patchW) as (keyof Window)[]).forEach((key) => form.set(key, patchW[key] as never));
  const typed = useDebounced(w, 300);
  const preview = useQuery({
    queryKey: ["maintenance", "preview", JSON.stringify(body(typed))],
    queryFn: () => post<{ runs: Run[] }>("/maintenance/preview", body(typed)),
    enabled: typed.object !== "",
    retry: false,
  });
  const previewError = preview.error instanceof ApiError ? preview.error : null;

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const ok = await form.submit(async (draft) => {
      const saved = draft.id
        ? await patch<Window>(`/maintenance/${draft.id}`, body(draft), { ifMatch: draft.version })
        : await post<Window>("/maintenance", body(draft));
      // The answer is the window as the list shows it. Waiting for the refresh would hold the form
      // until the list and every window's preview came back (spec 006, FR-010).
      qc.setQueryData<Window[]>(["maintenance"], (all) => all && withSaved(all, saved));
      void qc.invalidateQueries({ queryKey: ["maintenance"] });
      return saved;
    });
    if (ok) onDone();
  };

  return (
    <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={w.id ? t("maintenance.edit_title") : t("maintenance.add")}>
      <h2>{w.id ? t("maintenance.edit_title") : t("maintenance.add")}</h2>
      {form.conflict && (
        <Conflict
          mine={body(w)}
          theirs={body(form.conflict)}
          label={(k) => t(fieldLabels[k] ?? "maintenance.kind")}
          onReload={form.takeTheirs}
          onOverwrite={form.keepMine}
        />
      )}
      <div className={f.field}>
        <label htmlFor={id + "-object"}>{t("maintenance.object")}</label>
        <input id={id + "-object"} list={id + "-objects"} value={objects.find((o) => o.value === w.object)?.label ?? w.object} onChange={(e) => {
          const o = objects.find((x) => x.label === e.target.value);
          set({ object: o ? o.value : e.target.value });
        }} />
        <datalist id={id + "-objects"}>
          {objects.map((o) => (
            <option key={o.value} value={o.label} />
          ))}
        </datalist>
        {errors.object && <p className={s.fieldError} role="alert">{errors.object}</p>}
      </div>
      <Select
        label={t("maintenance.kind")}
        value={w.kind}
        onChange={(v) => set({ kind: v as Kind })}
        options={(["once", "weekly", "monthly", "cron", "switch"] as const).map((k) => ({ value: k, label: t("maintenance.kind_" + k) }))}
      />
      {w.kind === "once" && (
        <>
          <TextField label={t("maintenance.starts_at")} type="datetime-local" value={toLocalInput(w.starts_at, tz)} onChange={(v) => set({ starts_at: fromLocalInput(v, tz) })} hint={t(tz === "UTC" ? "maintenance.zone_utc" : "maintenance.zone_browser")} error={errors.starts_at} />
          <TextField label={t("maintenance.ends_at")} type="datetime-local" value={toLocalInput(w.ends_at, tz)} onChange={(v) => set({ ends_at: fromLocalInput(v, tz) })} hint={t(tz === "UTC" ? "maintenance.zone_utc" : "maintenance.zone_browser")} error={errors.ends_at} />
        </>
      )}
      {w.kind === "weekly" && (
        <fieldset className={f.choices}>
          <legend className={f.legend}>{t("maintenance.weekdays")}</legend>
          <div className={s.inline}>
            {weekdays.map((d) => (
              <label key={d} className={s.inline}>
                <input
                  type="checkbox"
                  checked={(w.weekdays ?? []).includes(d)}
                  onChange={(e) => set({ weekdays: e.target.checked ? [...(w.weekdays ?? []), d] : (w.weekdays ?? []).filter((x) => x !== d) })}
                />
                {t("weekday." + d)}
              </label>
            ))}
          </div>
          {errors.weekdays && <p className={s.fieldError} role="alert">{errors.weekdays}</p>}
        </fieldset>
      )}
      {w.kind === "monthly" && (
        <TextField
          label={t("maintenance.month_day_field")}
          hint={t("maintenance.month_day_hint")}
          type="number"
          min={1}
          max={31}
          value={String(w.month_day ?? "")}
          onChange={(v) => set({ month_day: v === "" ? undefined : Number(v), month_week: undefined })}
          error={errors.month_day ?? (w.month_day === undefined && !w.month_week ? t("form.required") : undefined)}
        />
      )}
      {w.kind === "cron" && (
        <TextField label={t("maintenance.cron")} hint={t("maintenance.cron_hint")} example="0 3 1 * *" value={w.cron ?? ""} onChange={(v) => set({ cron: v })} error={errors.cron} spellCheck={false} />
      )}
      {(w.kind === "weekly" || w.kind === "monthly") && (
        <TextField label={t("maintenance.local_start")} hint={t("maintenance.local_start_hint")} type="time" value={w.local_start ?? ""} onChange={(v) => set({ local_start: v })} error={errors.local_start} />
      )}
      {(w.kind === "weekly" || w.kind === "monthly" || w.kind === "cron") && (
        <DurationField label={t("maintenance.duration")} value={w.duration_s ?? 0} onChange={(v) => set({ duration_s: v })} error={errors.duration_s} />
      )}
      <TextField label={t("maintenance.note")} hint={t("maintenance.note_hint")} value={w.note} onChange={(v) => set({ note: v })} error={errors.note} />
      <div className={f.field}>
        <span className={f.legend}>{t("maintenance.runs")}</span>
        {previewError ? (
          <p className={s.fieldError} role="alert">
            {previewError.message}
          </p>
        ) : (
          <ul className={k.runs} aria-live="polite">
            {(preview.data?.runs ?? []).slice(0, 5).map((r) => (
              <li key={r.starts_at} className={h.mono}>
                {formatTime(r.starts_at, i18n.language, tz)} → {r.ends_at ? formatTime(r.ends_at, i18n.language, tz) : t("maintenance.until_ended")}
              </li>
            ))}
          </ul>
        )}
      </div>
      {formError && (
        <p className={f.error} role="alert">
          {formError}
        </p>
      )}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={saving} disabled={saving || !dirty}>
          {w.id ? t("form.save") : t("maintenance.create")}
        </button>
        <button type="button" className={f.secondary} onClick={onDone}>
          {w.id ? t("form.discard") : t("common.cancel")}
        </button>
      </div>
      {leave}
    </form>
  );
}

// Calendar shows the next 30 days, one row per window, a mark on each day it runs (story 3).
function Calendar({ windows, name }: { windows: Window[]; name: (k: string) => string }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const runs = useQueries({
    queries: windows.map((w) => ({
      queryKey: ["maintenance", "preview", w.id, w.version],
      queryFn: () => post<{ runs: Run[] }>("/maintenance/preview", body(w)),
      retry: false,
    })),
  });
  const days = calendarDays(new Date(), 30, tz);
  const fmt = (d: Date) => d.toLocaleDateString(i18n.language, { timeZone: tz });
  return (
    <div className={k.calendarWrap} tabIndex={0} role="region" aria-label={t("maintenance.calendar")}>
      <table className={k.calendar} aria-label={t("maintenance.calendar")}>
        <thead>
          <tr>
            <th scope="col">{t("maintenance.object")}</th>
            {days.map((d) => (
              <th key={d.key} scope="col" title={fmt(d.date)}>
                {d.day}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {windows.map((w, i) => {
            const on = new Set((runs[i]?.data?.runs ?? []).map((r) => dayKey(new Date(r.starts_at), tz)));
            if (w.active_now && days[0]) on.add(days[0].key);
            return (
              <tr key={w.id}>
                <th scope="row" className={h.mono}>
                  {name(w.object)}
                </th>
                {days.map((d) => (
                  <td key={d.key}>{on.has(d.key) ? <span className={k.mark} role="img" aria-label={t("maintenance.runs_on", { day: fmt(d.date) })} /> : null}</td>
                ))}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

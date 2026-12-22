// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { serverNow } from "../api/clock";
import { useTimeZone } from "./Time";
import { useGlide } from "./useGlide";
import g from "./Glide.module.css";
import s from "./RangePicker.module.css";

// The presets of a period, as the tools people know (Grafana, Zabbix) offer them: a length that
// ends now, or a calendar month.
export const rangePresets = [
  { id: "1h", s: 3600 },
  { id: "1d", s: 86_400 },
  { id: "7d", s: 7 * 86_400 },
  { id: "30d", s: 30 * 86_400 },
  { id: "90d", s: 90 * 86_400 },
  { id: "365d", s: 365 * 86_400 },
  { id: "this_month", s: 0 },
  { id: "last_month", s: 0 },
] as const;

export type RangePreset = (typeof rangePresets)[number]["id"];

const lengths: RangePreset[] = ["1h", "1d", "7d", "30d", "90d"];

// A period: a preset that ends now, or a start and an end (no end: now).
export type Range = { preset: RangePreset } | { from: Date; to: Date | null };

// bounds turns a period into its start and end at the given moment.
export function bounds(r: Range, now: number, timeZone?: string): [Date, Date] {
  if ("preset" in r) {
    const d = new Date(now);
    if (r.preset === "this_month") {
      const start = timeZone === "UTC" ? new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1)) : new Date(d.getFullYear(), d.getMonth(), 1);
      return [start, d];
    }
    if (r.preset === "last_month") {
      if (timeZone === "UTC") {
        return [new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() - 1, 1)), new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1))];
      }
      return [new Date(d.getFullYear(), d.getMonth() - 1, 1), new Date(d.getFullYear(), d.getMonth(), 1)];
    }
    const p = rangePresets.find((x) => x.id === r.preset) ?? rangePresets[2];
    return [new Date(now - p.s * 1000), d];
  }
  return [r.from, r.to ?? new Date(now)];
}

// localInput writes a date as a datetime-local field wants it, in the browser's time zone or, with
// "UTC", in UTC: the zone of the "Times" setting.
export function localInput(d: Date, timeZone?: string): string {
  const p = (n: number) => String(n).padStart(2, "0");
  if (timeZone === "UTC") return d.toISOString().slice(0, 16);
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

// parseInput is the date of a datetime-local field written in the same zone; an invalid one is NaN.
export function parseInput(v: string, timeZone?: string): Date {
  return new Date(timeZone === "UTC" && v ? v + ":00Z" : v);
}

// zoneName is the zone the fields are in, for the label beside them.
export function zoneName(timeZone?: string): string {
  return timeZone === "UTC" ? "UTC" : Intl.DateTimeFormat().resolvedOptions().timeZone;
}

// RangePicker is a button that names the period and opens the presets and a start and end.
export function RangePicker({ value, onChange, presets = lengths }: { value: Range; onChange: (r: Range) => void; presets?: RangePreset[] }) {
  const { t, i18n } = useTranslation();
  const [open, setOpen] = useState(false);
  // The panel opens toward the side with room: to the right of a picker on the left of the screen.
  const [side, setSide] = useState<"start" | "end">("end");
  const box = useRef<HTMLDivElement>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const ids = { panel: useId(), from: useId(), to: useId(), error: useId() };
  const tz = useTimeZone();
  // The preset in force and the one under the pointer or the arrow keys slide between the lines (DESIGN.md §10).
  const glide = useGlide<HTMLDivElement>({ items: "button", current: '[aria-pressed="true"]', follow: true });
  const [from, to] = bounds(value, serverNow(), tz);
  const seed = () => ({ from: localInput(from, tz), to: "preset" in value ? "" : localInput(to, tz) });
  const [draft, setDraft] = useState(seed);
  const [error, setError] = useState(false);
  // Closing by keyboard or by a choice hands the focus back to the button that opened the panel.
  const close = (refocus: boolean) => {
    setOpen(false);
    if (refocus) toggle.current?.focus();
  };
  // Opening puts the focus in the panel.
  useEffect(() => {
    if (open) panel.current?.querySelector<HTMLElement>("button, input")?.focus();
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => {
      if (box.current && !box.current.contains(e.target as Node)) setOpen(false);
    };
    // Escape closes this panel only: caught on the way down, before a dialog around the picker sees it.
    const esc = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setOpen(false);
        toggle.current?.focus();
      }
    };
    document.addEventListener("mousedown", away);
    window.addEventListener("keydown", esc, true);
    return () => {
      document.removeEventListener("mousedown", away);
      window.removeEventListener("keydown", esc, true);
    };
  }, [open]);

  const fmt = (d: Date) => new Intl.DateTimeFormat(i18n.language, { dateStyle: "short", timeStyle: "short", timeZone: tz }).format(d);
  const label = "preset" in value ? t("range.last." + value.preset) : `${fmt(from)} → ${value.to ? fmt(to) : t("range.now")}`;
  const apply = () => {
    const f = parseInput(draft.from, tz);
    const e = draft.to ? parseInput(draft.to, tz) : null;
    if (Number.isNaN(f.getTime()) || (e && (Number.isNaN(e.getTime()) || e <= f))) {
      setError(true);
      return;
    }
    onChange({ from: f, to: e });
    close(true);
  };

  return (
    <div
      className={s.picker}
      ref={box}
      // Tab out of the panel to the page behind it closes it; a click on its own text (no new focus) does not.
      onBlur={(e) => {
        if (open && e.relatedTarget instanceof Node && !e.currentTarget.contains(e.relatedTarget)) setOpen(false);
      }}
    >
      <button type="button" ref={toggle} className={s.button} aria-expanded={open} aria-controls={ids.panel} onClick={() => {
          const r = box.current?.getBoundingClientRect();
          setSide(r && r.left + 400 < window.innerWidth - 16 ? "start" : "end");
          if (!open) {
            // A period set from outside, or by a preset, shows in the fields.
            setDraft(seed());
            setError(false);
          }
          setOpen(!open);
        }}
      >
        <svg viewBox="0 0 16 16" aria-hidden="true">
          <rect x="2" y="3" width="12" height="11" />
          <path d="M2 6.5h12M5 1.5v3M11 1.5v3" />
        </svg>
        {label}
      </button>
      {open && (
        <div className={s.panel} id={ids.panel} data-float role="dialog" aria-label={t("range.title")} data-side={side} data-motion="pop" data-state="open" ref={panel}>
          <div className={s.presets} ref={glide.box}>
            <span ref={glide.hover} className={`${g.follow} ${s.presetHover}`} aria-hidden="true" />
            <span ref={glide.mark} className={`${g.mark} ${s.presetMark}`} aria-hidden="true" />
            {rangePresets
              .filter((p) => presets.includes(p.id))
              .map((p) => (
              <button
                key={p.id}
                type="button"
                aria-pressed={"preset" in value && value.preset === p.id}
                onClick={() => {
                  onChange({ preset: p.id });
                  close(true);
                }}
              >
                {t("range.last." + p.id)}
              </button>
              ))}
          </div>
          <div
            className={s.custom}
            onKeyDown={(e) => {
              if (e.key === "Enter" && e.target instanceof HTMLInputElement) {
                e.preventDefault();
                apply();
              }
            }}
          >
            <label htmlFor={ids.from}>{t("range.from")}</label>
            <input id={ids.from} type="datetime-local" value={draft.from} onChange={(e) => {
                setDraft({ ...draft, from: e.target.value });
                setError(false);
              }}
              aria-invalid={error || undefined}
              aria-describedby={error ? ids.error : undefined}
            />
            <label htmlFor={ids.to}>{t("range.to")}</label>
            <input id={ids.to} type="datetime-local" value={draft.to} onChange={(e) => {
                setDraft({ ...draft, to: e.target.value });
                setError(false);
              }}
              aria-invalid={error || undefined}
              aria-describedby={error ? ids.error : undefined}
            />
            <span className={s.hint}>
              {t("range.to_hint")} {t("range.zone", { zone: zoneName(tz) })}
            </span>
            {error && (
              <span id={ids.error} className={s.error} role="alert">
                {t("range.invalid")}
              </span>
            )}
            <button type="button" className={s.apply} onClick={apply}>
              {t("range.apply")}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}

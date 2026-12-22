// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Dialog from "@radix-ui/react-dialog";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, get, patch, post } from "../api/client";
import { serverNow } from "../api/clock";
import { refetchEvery, useLive } from "../api/live";
import { can, useMe } from "../api/session";
import { TextField } from "../forms/fields";
import { quicks, request, standing, type MaintWindow, type Quick, type Standing } from "../routes/maintenance-data";
import f from "../routes/Form.module.css";
import h from "../routes/Host.module.css";
import s from "../forms/Forms.module.css";
import m from "./MaintenanceControl.module.css";
import { Segmented } from "./Segmented";
import { useTimeZone } from "./Time";

// when is a moment as these controls say it: "Sat, Nov 15, 08:00".
function when(iso: string, lang: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(lang, { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone }).format(new Date(iso));
}

// What the control needs to know of its object.
interface Subject {
  object: string; // host:<name> or check:<id>
  name: string; // how it reads in the dialog
  state: string;
  stoppedNormal?: boolean; // a host whose machine is On demand
}

// useStanding reads the windows the Maintenance screen lists (the same query, so a change there is
// seen here) and says whether the object is in maintenance and why.
function useStanding({ object, state, stoppedNormal = false }: Subject): Standing {
  const live = useLive();
  const q = useQuery({ queryKey: ["maintenance"], queryFn: () => get<MaintWindow[]>("/maintenance"), refetchInterval: refetchEvery(live) });
  return standing(q.data ?? [], object, state, stoppedNormal);
}

// useEnd ends the windows of a standing now; they stay, ended, so the time they covered is on record.
function useEnd(st: Standing) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const end = async () => {
    setBusy(true);
    setError(null);
    try {
      for (const w of st.endable) await patch(`/maintenance/${w.id}`, { active: false }, { ifMatch: w.version });
      await qc.invalidateQueries();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };
  return { end, busy, error };
}

// MaintenanceControl is the pair of buttons of a header (spec 032): "Put in maintenance" and, while a
// window of its own runs, "In maintenance until … / End maintenance". For whoever may operate.
export function MaintenanceControl(subject: Subject) {
  const { t, i18n } = useTranslation();
  const me = useMe().data;
  const tz = useTimeZone();
  const st = useStanding(subject);
  const { end, busy, error } = useEnd(st);
  const [open, setOpen] = useState(false);
  // Starting or ending a window swaps one button for the other: a focus that was on it follows.
  const inWindow = st.why === "window";
  const wasIn = useRef(inWindow);
  const endBtn = useRef<HTMLButtonElement>(null);
  const putBtn = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (inWindow === wasIn.current) return;
    wasIn.current = inWindow;
    const lost = document.activeElement === null || document.activeElement === document.body;
    if (lost) (inWindow ? endBtn : putBtn).current?.focus();
  }, [inWindow]);
  if (!can(me, "operator")) return null;

  if (st.why === "window") {
    return (
      <>
        <span className={m.status} role="status">
          {st.until ? t("maintenance.until", { time: when(st.until, i18n.language, tz) }) : t("maintenance.until_open")}
        </span>
        <button ref={endBtn} type="button" className={f.secondary} aria-busy={busy} disabled={busy} onClick={() => void end()}>
          {t("maintenance.end")}
        </button>
        {error && (
          <p className={h.error} role="alert">
            {error}
          </p>
        )}
      </>
    );
  }
  return (
    <>
      <button ref={putBtn} type="button" className={f.secondary} onClick={() => setOpen(true)}>
        {t("maintenance.put")}
      </button>
      {open && <PutDialog subject={subject} onClose={() => setOpen(false)} />}
    </>
  );
}

// MaintenanceRow is the small form of a row in a list (a check of a host): while a window of its
// own runs, it says so and ends it.
export function MaintenanceRow({ className, ...subject }: Subject & { className?: string }) {
  const { t } = useTranslation();
  const me = useMe().data;
  const st = useStanding(subject);
  const { end, busy, error } = useEnd(st);
  if (st.why !== "window") return null;
  return (
    <span className={className ? `${m.row} ${className}` : m.row}>
      {t("maintenance.row")}
      {can(me, "operator") && (
        <button type="button" className={m.link} aria-busy={busy} disabled={busy} onClick={() => void end()}>
          {t("maintenance.end")}
        </button>
      )}
      {error && <span role="alert">{error}</span>}
    </span>
  );
}

// MaintenanceNote says, under the header, why an object is in maintenance when no window of its own
// can be ended from there (spec 032, #194): a recurring window, an On-demand machine that is
// stopped, or a window on what it depends on.
export function MaintenanceNote(subject: Subject) {
  const { t } = useTranslation();
  const st = useStanding(subject);
  if (st.why === null || st.why === "window") return null;
  return (
    <p className={h.suggestion}>
      {t("maintenance.why_" + st.why)}
      {st.why === "recurring" && (
        <>
          {" "}
          <Link to="/settings/maintenance">{t("maintenance.open_screen")}</Link>
        </>
      )}
    </p>
  );
}

// PutDialog asks for how long, and for a note if there is a reason to leave.
function PutDialog({ subject, onClose }: { subject: Subject; onClose: () => void }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const qc = useQueryClient();
  const [quick, setQuick] = useState<Quick>("1h");
  const [custom, setCustom] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [problem, setProblem] = useState<string | null>(null); // what is wrong with the end typed: said at that field
  const now = new Date(serverNow());
  const preview = request(subject.object, quick, now, tz === "UTC", custom || null, note);
  const ends = "body" in preview ? (preview.body.ends_at as string | undefined) : undefined;

  const send = async () => {
    const r = request(subject.object, quick, new Date(serverNow()), tz === "UTC", custom || null, note.trim());
    if ("problem" in r) {
      setProblem(t("maintenance.problem_" + r.problem));
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await post("/maintenance", r.body);
      await qc.invalidateQueries();
      onClose();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog.Root open onOpenChange={(o) => !o && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay data-motion="fade" className={s.overlay} />
        <Dialog.Content className={s.dialog} aria-describedby={undefined}>
          <Dialog.Title asChild>
            <h2>{t("maintenance.put_title", { name: subject.name })}</h2>
          </Dialog.Title>
          {/* Enter in a field sends it; the form leaves the dialog's own layout alone. */}
          <form
            style={{ display: "contents" }}
            onSubmit={(e) => {
              e.preventDefault();
              void send();
            }}
          >
          <p>{t("maintenance.put_explain")}</p>
          <Segmented<Quick>
            dense
            label={t("maintenance.for")}
            value={quick}
            onChange={setQuick}
            options={quicks.map((q) => ({ value: q, label: t("maintenance.quick_" + q) }))}
          />
          {quick === "custom" && (
            <TextField
              label={t("maintenance.ends_at")}
              type="datetime-local"
              value={custom}
              error={problem ?? undefined}
              onChange={(v) => {
                setCustom(v);
                setProblem(null);
              }}
            />
          )}
          <p className={m.ends} aria-live="polite">
            {quick === "open" ? t("maintenance.ends_open") : ends ? t("maintenance.ends_at_time", { time: when(ends, i18n.language, tz) }) : " "}
          </p>
          <TextField label={t("maintenance.note")} hint={t("maintenance.note_hint")} value={note} onChange={setNote} maxLength={500} />
          {error && (
            <p className={f.error} role="alert">
              {error}
            </p>
          )}
          <div className={s.buttons} style={{ gridTemplateColumns: "auto 1fr" }}>
            <Dialog.Close className={f.secondary}>{t("common.cancel")}</Dialog.Close>
            <button type="submit" className={f.primary} aria-busy={busy} disabled={busy}>
              {t("maintenance.put")}
            </button>
          </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

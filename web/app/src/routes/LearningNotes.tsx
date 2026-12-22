// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useMemo, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, get } from "../api/client";
import {
  confirmNote,
  createNote,
  deleteNote,
  listNotes,
  notesQueryKey,
  updateNote,
  type Note,
  type NoteKind,
  type NoteSource,
} from "../api/learning";
import { can, useMe } from "../api/session";
import { Empty } from "../components/Empty";
import { Mark } from "../components/Mark";
import { useTimeZone } from "../components/Time";
import { useNow } from "../components/useNow";
import { Confirm } from "../forms/Confirm";
import { Select, TextField } from "../forms/fields";
import f from "./Form.module.css";
import {
  NOTE_MAX_CHARS,
  filterNotes,
  formatEvery,
  formatShortDay,
  groupNotes,
  noteViewCounts,
  noteViews,
  queryStateForView,
  sourceLink,
  type NoteGroup,
  type NoteView,
} from "./learningModel";
import s from "./Learning.module.css";
import { RowMenu, ViewCounters, useView, type MenuItem } from "./settings/ListParts";
import c from "./settings/Lists.module.css";

const PAGE = 100;

interface LearningNotesProps {
  modeOn: boolean;
  hasNights: boolean;
}

// sliceGroups caps total rendered notes across already-sorted groups while keeping group order
// intact (so installation stays first even with 300 notes).
function sliceGroups(groups: NoteGroup[], limit: number): { groups: NoteGroup[]; shown: number } {
  const out: NoteGroup[] = [];
  let shown = 0;
  for (const g of groups) {
    if (shown >= limit) break;
    const take = g.notes.slice(0, limit - shown);
    if (take.length > 0) {
      out.push({ ...g, notes: take });
      shown += take.length;
    }
  }
  return { groups: out, shown };
}

export function LearningNotes({ modeOn, hasNights }: LearningNotesProps) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const now = useNow();
  const qc = useQueryClient();
  const me = useMe().data;
  const operator = can(me, "operator");

  const [view, setView] = useView<NoteView>(noteViews, "all");
  const activeView: NoteView = view ?? "all";
  const [search, setSearch] = useState("");
  const [shownLimit, setShownLimit] = useState(PAGE);
  const [writing, setWriting] = useState(false);
  // The button that opened the form goes while it is open: when it closes, the keyboard goes back to it.
  const writeButton = useRef<HTMLButtonElement>(null);
  const wasWriting = useRef(false);
  useEffect(() => {
    if (wasWriting.current && !writing) writeButton.current?.focus();
    wasWriting.current = writing;
  }, [writing]);
  const [editingId, setEditingId] = useState<number | null>(null);
  const [menuId, setMenuId] = useState<number | null>(null);
  const [toDelete, setToDelete] = useState<Note | null>(null);
  const [rowError, setRowError] = useState<{ id: number; message: string } | null>(null);

  const apiState = queryStateForView(activeView);
  const query = useQuery({
    queryKey: [...notesQueryKey, apiState ?? "active"],
    queryFn: () => listNotes(apiState ? { state: apiState } : undefined),
  });

  const invalidateNotes = () => qc.invalidateQueries({ queryKey: notesQueryKey });
  // A note that changed since the list was read answers 409: read the list again, or the next press
  // sends the same old version and gets the same answer.
  const readAgainOnConflict = (e: unknown) => {
    if (e instanceof ApiError && e.status === 409) void invalidateNotes();
  };

  const confirmMut = useMutation({
    mutationFn: (note: Note) => confirmNote(note.id, note.version),
    onSuccess: () => {
      setRowError(null);
      void invalidateNotes();
    },
    onError: (e, note) => {
      setRowError({ id: note.id, message: e instanceof ApiError ? e.message : t("common.network_error") });
      readAgainOnConflict(e);
    },
  });

  const pinMut = useMutation({
    mutationFn: (note: Note) => updateNote(note.id, { pinned: !note.pinned }, note.version),
    onSuccess: () => {
      setRowError(null);
      void invalidateNotes();
    },
    onError: (e, note) => {
      setRowError({ id: note.id, message: e instanceof ApiError ? e.message : t("common.network_error") });
      readAgainOnConflict(e);
    },
  });

  const deleteMut = useMutation({
    mutationFn: (note: Note) => deleteNote(note.id),
    onSuccess: () => {
      setToDelete(null);
      setRowError(null);
      void invalidateNotes();
    },
  });

  const counts = query.data ? noteViewCounts(query.data.counts) : null;
  const totalNotebook = query.data ? query.data.counts.settled + query.data.counts.tentative + query.data.counts.archived : 0;
  const installationLabel = t("learning.subject_installation");

  const filtered = useMemo(
    () => filterNotes(query.data?.notes ?? [], search, installationLabel),
    [query.data?.notes, search, installationLabel],
  );
  const allGroups = useMemo(() => groupNotes(filtered), [filtered]);
  const { groups: visibleGroups, shown } = useMemo(() => sliceGroups(allGroups, shownLimit), [allGroups, shownLimit]);

  const chooseView = (next: NoteView) => {
    setView(next);
    setShownLimit(PAGE);
    setEditingId(null);
    setMenuId(null);
    setRowError(null);
  };

  return (
    <>
      <ViewCounters<NoteView>
        label={t("learning.views")}
        view={activeView}
        onChoose={chooseView}
        views={[
          { view: "all", label: t("learning.view_all"), count: counts?.all, context: t("learning.ctx_all") },
          { view: "settled", label: t("learning.view_settled"), count: counts?.settled, context: t("learning.ctx_settled") },
          { view: "tentative", label: t("learning.view_tentative"), count: counts?.tentative, alert: true, context: t("learning.ctx_tentative") },
          { view: "archived", label: t("learning.view_archived"), count: counts?.archived, context: t("learning.ctx_archived") },
        ]}
      />

      <div className={c.tools}>
        <div className={c.search}>
          <TextField
            label={t("learning.search")}
            value={search}
            onChange={(v) => {
              setSearch(v);
              setShownLimit(PAGE);
            }}
            placeholder={t("learning.search_hint")}
            type="search"
            spellCheck={false}
          />
        </div>
        {operator && !writing && (
          <button ref={writeButton} type="button" className={`${s.secondary} ${s.toolEnd}`} onClick={() => setWriting(true)}>
            {t("learning.write")}
          </button>
        )}
      </div>

      {operator && writing && (
        <WriteNoteForm
          onDone={() => {
            setWriting(false);
            void invalidateNotes();
          }}
          onCancel={() => setWriting(false)}
        />
      )}

      {query.isPending ? (
        <p className={c.empty} role="status" data-motion="wait">
          {t("common.loading")}
        </p>
      ) : query.isError ? (
        <div className={c.empty}>
          <p className={s.error} role="alert">
            {query.error instanceof ApiError ? query.error.message : t("common.network_error")}
          </p>
          <button type="button" className={s.secondary} onClick={() => void query.refetch()}>
            {t("learning.retry")}
          </button>
        </div>
      ) : filtered.length === 0 ? (
        <Empty
          action={
            search.trim() ? (
              <button type="button" className={s.secondary} onClick={() => setSearch("")}>
                {t("learning.clear_search")}
              </button>
            ) : undefined
          }
        >
          {search.trim()
            ? t("learning.no_match")
            : totalNotebook === 0
              ? modeOn
                ? hasNights
                  ? t("learning.empty_on_no_notes")
                  : t("learning.empty_on_no_night")
                : t("learning.empty_off")
              : t("learning.empty_" + activeView)}
        </Empty>
      ) : (
        <>
          <div className={s.panel} role="region" aria-label={t("learning.notes_list")}>
            {visibleGroups.map((g) => {
              const titleText =
                g.display.kind === "installation"
                  ? installationLabel
                  : g.display.kind === "check" && g.display.gone
                    ? t("learning.subject_check_gone", { id: g.display.name })
                    : g.display.name;
              return (
                <section key={g.subject} className={s.group} aria-label={titleText}>
                  <header className={s.groupHead}>
                    <span className={s.groupTitle}>
                      {g.display.to ? (
                        <Link to={g.display.to}>{titleText}</Link>
                      ) : (
                        <span className={g.display.gone ? s.groupGone : undefined}>{titleText}</span>
                      )}
                      {g.display.gone && <Mark>{t("learning.subject_gone")}</Mark>}
                      <span className={s.groupCount}>{g.notes.length}</span>
                    </span>
                  </header>
                  <ul className={s.noteList}>
                    {g.notes.map((note) => (
                      <NoteRow
                        key={note.id}
                        note={note}
                        operator={operator}
                        editing={editingId === note.id}
                        menuOpen={menuId === note.id}
                        busy={
                          (confirmMut.isPending && confirmMut.variables?.id === note.id) ||
                          (pinMut.isPending && pinMut.variables?.id === note.id)
                        }
                        error={rowError?.id === note.id ? rowError.message : null}
                        lang={i18n.language}
                        tz={tz}
                        now={now}
                        onMenu={(open) => setMenuId(open ? note.id : null)}
                        onConfirm={() => confirmMut.mutate(note)}
                        onStartEdit={() => {
                          setRowError(null);
                          setEditingId(note.id);
                        }}
                        onDoneEdit={() => {
                          setEditingId(null);
                          void invalidateNotes();
                        }}
                        onCancelEdit={() => setEditingId(null)}
                        onTogglePin={() => pinMut.mutate(note)}
                        onDelete={() => setToDelete(note)}
                      />
                    ))}
                  </ul>
                </section>
              );
            })}
          </div>

          {filtered.length > shown && (
            <div className={s.pager}>
              <p className={s.pagerNote}>{t("learning.showing", { shown, total: filtered.length })}</p>
              <button type="button" className={s.secondary} onClick={() => setShownLimit((n) => n + PAGE)}>
                {t("learning.show_more", { count: Math.min(PAGE, filtered.length - shown) })}
              </button>
            </div>
          )}
        </>
      )}

      <Confirm
        open={toDelete !== null}
        title={t("learning.delete_title")}
        body={toDelete?.text}
        consequences={[t("learning.delete_consequence")]}
        action={t("learning.delete")}
        danger
        busy={deleteMut.isPending}
        error={deleteMut.error ? (deleteMut.error instanceof ApiError ? deleteMut.error.message : t("common.network_error")) : null}
        onConfirm={() => toDelete && deleteMut.mutate(toDelete)}
        onCancel={() => {
          deleteMut.reset();
          setToDelete(null);
        }}
      />
    </>
  );
}

function NoteRow({
  note,
  operator,
  editing,
  menuOpen,
  busy,
  error,
  lang,
  tz,
  now,
  onMenu,
  onConfirm,
  onStartEdit,
  onDoneEdit,
  onCancelEdit,
  onTogglePin,
  onDelete,
}: {
  note: Note;
  operator: boolean;
  editing: boolean;
  menuOpen: boolean;
  busy: boolean;
  error: string | null;
  lang: string;
  tz: string | undefined;
  now: number;
  onMenu: (open: boolean) => void;
  onConfirm: () => void;
  onStartEdit: () => void;
  onDoneEdit: () => void;
  onCancelEdit: () => void;
  onTogglePin: () => void;
  onDelete: () => void;
}) {
  const { t } = useTranslation();
  // The editor takes the row's buttons' place while open: when it closes, the keyboard goes back to them.
  const actions = useRef<HTMLDivElement>(null);
  const wasEditing = useRef(false);
  useEffect(() => {
    if (wasEditing.current && !editing) actions.current?.querySelector("button")?.focus();
    wasEditing.current = editing;
  }, [editing]);

  if (editing) {
    return (
      <li className={s.noteRow}>
        <InlineEditForm note={note} onDone={onDoneEdit} onCancel={onCancelEdit} />
      </li>
    );
  }

  const meta: string[] = [];
  if (note.seen > 0) {
    if (note.last_seen) {
      meta.push(t("learning.seen_last", { count: note.seen, day: formatShortDay(note.last_seen, lang, tz, now) }));
    } else {
      meta.push(t("learning.seen", { count: note.seen }));
    }
  }
  const every = formatEvery(note.every_s);
  if (every) {
    meta.push(t(every.key, { count: every.count, duration: every.duration }));
  }
  if (note.written_by === "person") {
    meta.push(note.confirmed_by ? t("learning.written_by", { who: note.confirmed_by }) : t("learning.written_by_person"));
  } else if (note.confirmed_by) {
    meta.push(t("learning.confirmed_by", { who: note.confirmed_by }));
  }
  if (note.pinned) {
    meta.push(t("learning.pinned"));
  }

  const archived = note.state === "archived";
  const tentative = note.state === "tentative";
  const sources = note.sources ?? [];

  const menuItems: MenuItem[] = [];
  if (operator && !archived) {
    if (tentative) {
      menuItems.push({ label: t("learning.edit"), onClick: onStartEdit });
    }
    menuItems.push({ label: note.pinned ? t("learning.unpin") : t("learning.pin"), onClick: onTogglePin });
    menuItems.push({ label: t("learning.delete"), onClick: onDelete, danger: true });
  }

  const menuName = note.text.length > 40 ? note.text.slice(0, 40) + "…" : note.text;

  return (
    <li className={s.noteRow} data-quiet={archived ? "" : undefined}>
      <div className={s.noteBody}>
        <div className={s.noteTextRow}>
          <p className={s.noteText}>{note.text}</p>
          {tentative && (
            <Mark tone="medium" dot>
              {t("learning.state.tentative")}
            </Mark>
          )}
        </div>
        {meta.length > 0 && <p className={s.noteMeta}>{meta.join(" · ")}</p>}
        {archived && (
          <p className={s.archivedWhy}>
            {t("learning.why_archived." + (note.why_archived ?? "night"), { defaultValue: t("learning.why_archived.night") })}
          </p>
        )}
        {sources.length > 0 && <SourcesFold sources={sources} lang={lang} tz={tz} now={now} />}
        {error && (
          <p className={s.error} role="alert">
            {error}
          </p>
        )}
      </div>

      {operator && (
        <div ref={actions} className={s.noteActions}>
          {archived ? (
            <>
              <button type="button" className={s.actCompact} disabled={busy} aria-busy={busy} onClick={onConfirm}>
                {t("learning.restore")}
              </button>
              <button type="button" className={s.actDanger} onClick={onDelete}>
                {t("learning.delete")}
              </button>
            </>
          ) : tentative ? (
            <>
              <button type="button" className={s.actCompact} disabled={busy} aria-busy={busy} onClick={onConfirm}>
                {t("learning.confirm")}
              </button>
              <RowMenu name={menuName} items={menuItems} open={menuOpen} onOpen={onMenu} />
            </>
          ) : (
            <>
              <button type="button" className={s.actCompact} disabled={busy} onClick={onStartEdit}>
                {t("learning.edit")}
              </button>
              <RowMenu name={menuName} items={menuItems} open={menuOpen} onOpen={onMenu} />
            </>
          )}
        </div>
      )}
    </li>
  );
}

function SourcesFold({ sources, lang, tz, now }: { sources: NoteSource[]; lang: string; tz: string | undefined; now: number }) {
  const { t } = useTranslation();
  return (
    <details className={s.sources}>
      <summary>{t("learning.sources_count", { count: sources.length })}</summary>
      <ul className={s.sourceList}>
        {sources.map((src, i) => {
          const link = sourceLink(src);
          const label =
            src.name?.trim() ||
            (src.kind === "incident"
              ? t("learning.source_incident", { id: link.id })
              : src.kind === "knowledge"
                ? t("learning.source_knowledge", { id: link.id })
                : src.kind === "check"
                  ? t("learning.source_check", { id: link.id })
                  : link.id);
          return (
            <li key={`${src.kind}:${src.ref}:${src.day}:${i}`} className={s.sourceItem}>
              <Mark>{t("agent.kind." + src.kind)}</Mark>
              {link.to ? (
                <Link to={link.to}>{label}</Link>
              ) : (
                <span className={s.sourceGone}>
                  {label}
                  {link.gone ? ` (${t("learning.subject_gone")})` : ""}
                </span>
              )}
              {src.day && <span className={s.sourceDay}>{formatShortDay(src.day, lang, tz, now)}</span>}
            </li>
          );
        })}
      </ul>
    </details>
  );
}

function InlineEditForm({ note, onDone, onCancel }: { note: Note; onDone: () => void; onCancel: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const id = useId();
  const [text, setText] = useState(note.text);
  const [error, setError] = useState<string | null>(null);
  const trimmed = text.trim();
  const over = text.length > NOTE_MAX_CHARS;
  const unchanged = trimmed === note.text;
  const saveMut = useMutation({
    mutationFn: () => updateNote(note.id, { text: trimmed }, note.version),
    onSuccess: () => onDone(),
    onError: (e) => {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
      // Changed since it was read: the note takes the new version, the text typed stays.
      if (e instanceof ApiError && e.status === 409) void qc.invalidateQueries({ queryKey: notesQueryKey });
    },
  });

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!trimmed || over || unchanged || saveMut.isPending) return;
    setError(null);
    saveMut.mutate();
  };

  return (
    <form className={s.editForm} onSubmit={submit} aria-label={t("learning.edit_note")}>
      <label className="visually-hidden" htmlFor={id}>
        {t("learning.note_text")}
      </label>
      <textarea
        id={id}
        className={s.textarea}
        value={text}
        rows={3}
        aria-invalid={over || undefined}
        aria-describedby={id + "-count"}
        autoFocus
        onChange={(e) => {
          setText(e.target.value);
          setError(null);
        }}
      />
      <div className={s.editFoot}>
        <span id={id + "-count"} className={s.counter} data-over={over ? "" : undefined}>
          {t("learning.chars_count", { count: text.length, max: NOTE_MAX_CHARS })}
        </span>
        <div className={s.buttons}>
          <button type="submit" className={s.primary} disabled={!trimmed || over || unchanged || saveMut.isPending} aria-busy={saveMut.isPending}>
            {t("form.save")}
          </button>
          <button type="button" className={s.secondary} onClick={onCancel}>
            {t("common.cancel")}
          </button>
        </div>
      </div>
      {over && (
        <p className={s.error} role="alert">
          {t("learning.err_note_too_long", { max: NOTE_MAX_CHARS })}
        </p>
      )}
      {error && (
        <p className={s.error} role="alert">
          {error}
        </p>
      )}
    </form>
  );
}

function WriteNoteForm({ onDone, onCancel }: { onDone: () => void; onCancel: () => void }) {
  const { t } = useTranslation();
  const id = useId();
  const hosts = useQuery({
    queryKey: ["hosts", "names"],
    queryFn: () => get<{ name: string }[]>("/hosts"),
    staleTime: 60_000,
  });
  const [subject, setSubject] = useState("installation");
  const [kind, setKind] = useState<NoteKind>("fact");
  const [text, setText] = useState("");
  const [error, setError] = useState<string | null>(null);

  const hostOptions = useMemo(() => {
    const names = (Array.isArray(hosts.data) ? hosts.data : []).map((h) => h.name).sort((a, b) => a.localeCompare(b));
    return [
      { value: "installation", label: t("learning.subject_installation") },
      ...names.map((name) => ({ value: `host:${name}`, label: name })),
    ];
  }, [hosts.data, t]);

  const trimmed = text.trim();
  const over = text.length > NOTE_MAX_CHARS;

  const createMut = useMutation({
    mutationFn: () => createNote({ subject, kind, text: trimmed }),
    onSuccess: () => onDone(),
    onError: (e) => setError(e instanceof ApiError ? e.message : t("common.network_error")),
  });

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!trimmed || over || createMut.isPending) return;
    setError(null);
    createMut.mutate();
  };

  return (
    <form className={s.composer} onSubmit={submit} aria-label={t("learning.write")}>
      <h2>{t("learning.write")}</h2>
      <div className={s.composerRow}>
        <Select label={t("learning.subject_field")} value={subject} onChange={setSubject} options={hostOptions} />
        <Select
          label={t("learning.kind_field")}
          value={kind}
          onChange={(v) => setKind(v as NoteKind)}
          options={[
            { value: "fact", label: t("learning.kind_fact") },
            { value: "pattern", label: t("learning.kind_pattern") },
          ]}
        />
      </div>
      <div className={f.field}>
        <label htmlFor={id + "-text"}>{t("learning.note_text")}</label>
        <textarea
          id={id + "-text"}
          className={s.textarea}
          value={text}
          rows={3}
          autoFocus
          placeholder={t("learning.note_placeholder")}
          aria-invalid={over || undefined}
          aria-describedby={id + "-count"}
          onChange={(e) => {
            setText(e.target.value);
            setError(null);
          }}
        />
        <span id={id + "-count"} className={s.counter} data-over={over ? "" : undefined}>
          {t("learning.chars_count", { count: text.length, max: NOTE_MAX_CHARS })}
        </span>
      </div>
      {over && (
        <p className={s.error} role="alert">
          {t("learning.err_note_too_long", { max: NOTE_MAX_CHARS })}
        </p>
      )}
      {error && (
        <p className={s.error} role="alert">
          {error}
        </p>
      )}
      <div className={s.buttons}>
        <button type="submit" className={s.primary} disabled={!trimmed || over || createMut.isPending} aria-busy={createMut.isPending}>
          {t("learning.create_note")}
        </button>
        <button type="button" className={s.secondary} onClick={onCancel}>
          {t("common.cancel")}
        </button>
      </div>
    </form>
  );
}

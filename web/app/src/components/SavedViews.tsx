// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState, type KeyboardEvent } from "react";
import { useTranslation } from "react-i18next";
import { del, get, patch, post } from "../api/client";
import { Confirm } from "../forms/Confirm";
import { LoadFailed } from "./LoadFailed";
import {
  filterOf,
  hasFilter,
  isCurrent,
  nameProblem,
  NAME_MAX,
  showMenu,
  sortedViews,
  type SavedView,
  type ViewFilter,
} from "./saved-views";
import s from "./SavedViews.module.css";

const KEY = ["saved-views"];

// SavedViews is the menu of saved filters (spec 047): the search text and label of the object list
// and of Insights, kept under a name for the person who saved them. It draws nothing until there is
// a filter to save or a view to choose, so a person without views sees the screen as before.
export function SavedViews({ filter, onApply }: { filter: ViewFilter; onApply: (f: ViewFilter) => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const list = useQuery({ queryKey: KEY, queryFn: () => get<SavedView[]>("/me/views") });
  const views = list.data ?? [];
  const [name, setName] = useState("");
  const [editing, setEditing] = useState<number | null>(null);
  const [editName, setEditName] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [removing, setRemoving] = useState<SavedView | null>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const backTo = useRef<number | null>(null); // the row whose Rename takes the focus back when its form goes
  const reload = () => qc.invalidateQueries({ queryKey: KEY });

  const create = useMutation({
    mutationFn: () => post<SavedView>("/me/views", { name: name.trim(), search: filter.search.trim(), label: filter.label }),
    onSuccess: () => {
      setName("");
      setErr(null);
      void reload();
    },
    onError: (e) => setErr((e as Error).message),
  });
  const rename = useMutation({
    mutationFn: (v: SavedView) => patch<SavedView>(`/me/views/${v.id}`, { name: editName.trim() }, { ifMatch: v.version }),
    onSuccess: () => {
      backTo.current = editing;
      setEditing(null);
      setErr(null);
      void reload();
    },
    // A stale version or a name taken: the list is fetched again, so the person sees what is saved.
    onError: (e) => {
      setErr((e as Error).message);
      void reload();
    },
  });
  const remove = useMutation({
    mutationFn: (v: SavedView) => del(`/me/views/${v.id}`, { ifMatch: v.version }),
    onSuccess: () => {
      setErr(null);
      setRemoving(null);
      // The row is gone with its button: the focus goes back to where the panel is opened.
      void reload().then(() => toggle.current?.focus());
    },
    onError: (e) => {
      setErr((e as Error).message);
      setRemoving(null);
      void reload();
    },
  });

  // A list that cannot be read still shows the menu, to say so: a missing menu would pass for "no views".
  const unread = list.isError && list.data === undefined;
  if (!showMenu(filter, views.length) && !unread) return null;

  const taken = views.map((v) => v.name);
  const problem = name.trim() === "" ? null : nameProblem(name, taken);
  const canSave = hasFilter(filter) && name.trim() !== "" && nameProblem(name, taken) === null && !create.isPending;
  const current = views.find((v) => isCurrent(v, filter));
  const close = (e: KeyboardEvent) => {
    if (e.key !== "Escape") return;
    if (editing !== null) {
      // Escape leaves the rename, not the panel.
      e.stopPropagation();
      backTo.current = editing;
      setEditing(null);
      return;
    }
    setOpen(false);
    toggle.current?.focus(); // the panel and the button in it are gone: keep the place in the page
  };

  return (
    <div className={s.wrap}>
      <button ref={toggle} type="button" className={s.toggle} aria-expanded={open} aria-controls="saved-views-panel" onClick={() => setOpen(!open)}>
        {current ? current.name : t("views.button")}
      </button>
      {open && (
        <div id="saved-views-panel" className={s.panel} data-float role="region" aria-label={t("views.button")} onKeyDown={close}>
          {list.isPending ? (
            <p className={s.muted} role="status" data-motion="wait">
              {t("common.loading")}
            </p>
          ) : unread ? (
            <LoadFailed query={list} />
          ) : views.length === 0 ? (
            <p className={s.muted}>{t("views.none")}</p>
          ) : (
            <ul className={s.list}>
              {sortedViews(views).map((v) => (
                <li key={v.id} className={s.row}>
                  {editing === v.id ? (
                    <form
                      className={s.rename}
                      onSubmit={(e) => {
                        e.preventDefault();
                        const problem = nameProblem(editName, taken, v.name);
                        if (problem === null) rename.mutate(v);
                        else setErr(t(`views.err_${problem}`));
                      }}
                    >
                      <input
                        className={s.input}
                        value={editName}
                        maxLength={NAME_MAX}
                        aria-label={t("views.new_name")}
                        aria-invalid={err ? true : undefined}
                        aria-describedby={err ? "saved-views-err" : undefined}
                        onChange={(e) => setEditName(e.target.value)}
                        autoFocus
                      />
                      <button type="submit" className={s.small} disabled={rename.isPending}>
                        {t("views.save_name")}
                      </button>
                      <button
                        type="button"
                        className={s.small}
                        onClick={() => {
                          backTo.current = v.id;
                          setEditing(null);
                        }}
                      >
                        {t("views.cancel")}
                      </button>
                    </form>
                  ) : (
                    <>
                      <button
                        type="button"
                        className={s.apply}
                        aria-current={isCurrent(v, filter) ? "true" : undefined}
                        onClick={() => onApply(filterOf(v))}
                      >
                        <span className={s.name}>{v.name}</span>
                        {v.search && <span className={s.mono}>{v.search}</span>}
                        {v.label && <span className={s.mono}>{v.label}</span>}
                      </button>
                      <button
                        type="button"
                        className={s.small}
                        ref={(el) => {
                          if (el && backTo.current === v.id) {
                            backTo.current = null;
                            el.focus();
                          }
                        }}
                        aria-label={t("views.rename_view", { name: v.name })}
                        onClick={() => {
                          setEditing(v.id);
                          setEditName(v.name);
                          setErr(null);
                        }}
                      >
                        {t("views.rename")}
                      </button>
                      <button
                        type="button"
                        className={s.small}
                        disabled={remove.isPending}
                        aria-label={t("views.delete_view", { name: v.name })}
                        onClick={() => setRemoving(v)}
                      >
                        {t("views.delete")}
                      </button>
                    </>
                  )}
                </li>
              ))}
            </ul>
          )}
          {hasFilter(filter) && (
            <form
              className={s.save}
              onSubmit={(e) => {
                e.preventDefault();
                if (canSave) create.mutate();
              }}
            >
              <label className={s.field}>
                <span className={s.label}>{t("views.name")}</span>
                <input
                  className={s.input}
                  value={name}
                  maxLength={NAME_MAX}
                  aria-describedby="saved-views-hint"
                  aria-invalid={problem ? true : undefined}
                  onChange={(e) => setName(e.target.value)}
                />
              </label>
              <p id="saved-views-hint" className={problem ? s.error : s.hint}>
                {problem ? t(`views.err_${problem}`) : t("views.name_hint")}
              </p>
              <button type="submit" className={s.primary} disabled={!canSave}>
                {t("views.save")}
              </button>
            </form>
          )}
          {err && (
            <p id="saved-views-err" className={s.error} role="alert">
              {err}
            </p>
          )}
        </div>
      )}
      {/* Beside the panel, not in it: an Escape that closes the question must not close the panel. */}
      <Confirm
        open={removing !== null}
        title={t("views.delete_title", { name: removing?.name ?? "" })}
        consequences={[t("views.delete_effect")]}
        action={t("views.delete")}
        danger
        busy={remove.isPending}
        onConfirm={() => removing && remove.mutate(removing)}
        onCancel={() => setRemoving(null)}
      />
    </div>
  );
}

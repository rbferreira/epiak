// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useCallback, useState } from "react";
import { ApiError } from "../api/client";

// Where a failed save's message goes: under the field the API names, or beside the save button.
export interface Placed {
  fields: Record<string, string>;
  form: string | null;
  conflict: boolean;
}

// placeError puts an error where the person looks (FR-002): an API error naming a field under
// that field, with the API's own message (it answers in the session's language); a version
// conflict as a conflict (FR-003); anything else beside the save button. A field that the screen
// does not draw right now (onScreen says no) goes beside the save button too, so no refusal is mute.
export function placeError(err: unknown, networkMessage: string, onScreen: (field: string) => boolean = () => true): Placed {
  if (!(err instanceof ApiError)) return { fields: {}, form: networkMessage, conflict: false };
  if (err.code === "version_conflict") return { fields: {}, form: null, conflict: true };
  const field = err.fields.field;
  if (typeof field === "string" && field !== "" && onScreen(field)) return { fields: { [field]: err.message }, form: null, conflict: false };
  return { fields: {}, form: err.message, conflict: false };
}

// changedFields lists the top-level fields whose values differ between two versions of an object,
// "version" aside: what someone else changed while the form was open.
export function changedFields<T extends object>(a: T, b: T): string[] {
  const keys = new Set([...Object.keys(a), ...Object.keys(b)]);
  keys.delete("version");
  return [...keys]
    .filter((k) => JSON.stringify((a as Record<string, unknown>)[k]) !== JSON.stringify((b as Record<string, unknown>)[k]))
    .sort();
}

export type FieldLabels<T> = Partial<Record<keyof T, string>> | ((key: string) => string | undefined);

// changedLabels maps the fields that differ between two versions to their on-screen labels, keeping
// the map's field order when an object is given and omitting empty or duplicate labels.
export function changedLabels<T extends object>(a: T, b: T, label: FieldLabels<T>): string[] {
  const diff = new Set(changedFields(a, b));
  const keys = typeof label === "function" ? [...diff] : Object.keys(label).filter((k) => diff.has(k));
  const seen = new Set<string>();
  const out: string[] = [];
  for (const k of keys) {
    const text = typeof label === "function" ? label(k) : (label as Record<string, string | undefined>)[k];
    if (text && !seen.has(text)) {
      seen.add(text);
      out.push(text);
    }
  }
  return out;
}

export interface Form<T> {
  draft: T;
  // base is what was loaded or last saved (or the other version, after "keep mine"): what a body
  // that sends only changes is measured against.
  base: T;
  set: <K extends keyof T>(k: K, v: T[K]) => void;
  dirty: boolean;
  // changes lists the on-screen labels of the fields whose draft value differs from base.
  changes: (label: FieldLabels<T>) => string[];
  errors: Record<string, string>;
  formError: string | null;
  conflict: T | null;
  saving: boolean;
  // submit runs save with the draft; on success the saved object becomes the form's loaded one.
  submit: (save: (draft: T) => Promise<T>) => Promise<boolean>;
  reset: (to: T) => void;
  // revert drops the changes: the draft goes back to what was loaded or last saved.
  revert: () => void;
  // After a conflict: take the other version, or keep this draft and save it over theirs.
  takeTheirs: () => void;
  keepMine: () => void;
}

// useForm keeps an edited copy of an object (data-model.md, Form draft). reload reads the object
// again when a save meets a version conflict.
// onScreen says whether the screen draws a field's error for this draft; an error for a field it
// does not draw (a key under a kind that has none) is shown beside the save button instead.
export function useForm<T extends object>(
  loaded: T,
  reload: () => Promise<T>,
  networkMessage: string,
  onScreen?: (field: string, draft: T) => boolean,
): Form<T> {
  const [base, setBase] = useState(loaded);
  const [draft, setDraft] = useState(loaded);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState<string | null>(null);
  const [conflict, setConflict] = useState<T | null>(null);
  const [saving, setSaving] = useState(false);

  const set = useCallback(<K extends keyof T>(k: K, v: T[K]) => {
    setDraft((d) => ({ ...d, [k]: v }));
    setErrors((e) => {
      if (!((k as string) in e)) return e;
      return Object.fromEntries(Object.entries(e).filter(([f]) => f !== k));
    });
  }, []);

  const reset = useCallback((to: T) => {
    setBase(to);
    setDraft(to);
    setErrors({});
    setFormError(null);
    setConflict(null);
  }, []);

  const takeTheirs = () => conflict && reset(conflict);
  const keepMine = () => {
    if (!conflict) return;
    const version = (conflict as { version?: unknown }).version;
    setBase(conflict);
    setDraft((d) => (version === undefined ? d : { ...d, version }));
    setConflict(null);
  };

  const submit = async (save: (draft: T) => Promise<T>) => {
    setSaving(true);
    setFormError(null);
    try {
      const saved = await save(draft);
      reset(saved);
      return true;
    } catch (err) {
      const placed = placeError(err, networkMessage, onScreen && ((field) => onScreen(field, draft)));
      setErrors(placed.fields);
      setFormError(placed.form);
      if (placed.conflict) {
        // The newer version could not be fetched (network, or the object is gone): say so beside
        // the button instead of rejecting.
        try {
          setConflict(await reload());
        } catch (again) {
          const p = placeError(again, networkMessage);
          setFormError(p.form ?? Object.values(p.fields)[0] ?? networkMessage); // never mute
        }
      }
      return false;
    } finally {
      setSaving(false);
    }
  };

  return {
    draft,
    base,
    set,
    dirty: JSON.stringify(draft) !== JSON.stringify(base),
    changes: (label) => changedLabels(base, draft, label),
    errors,
    formError,
    conflict,
    saving,
    submit,
    reset,
    revert: () => reset(base),
    takeTheirs,
    keepMine,
  };
}

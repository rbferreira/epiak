// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { get } from "../api/client";
import { LoadFailed } from "../components/LoadFailed";
import f from "../routes/Form.module.css";
import s from "./Forms.module.css";
import { checkIdOf, optionText, pick, refPath, type Candidate } from "./depends";

// DependencyName is what a reference is called: a host or target by its name, a check as
// "host/name" (asked of the API once, then cached).
function useDependencyName(reference: string): string {
  const id = checkIdOf(reference);
  const check = useQuery({
    queryKey: ["dep-check", id],
    queryFn: () => get<{ host?: string; name: string }>(`/checks/${id}`),
    enabled: id !== null,
    staleTime: 60_000,
    retry: 0,
  });
  if (id === null) return reference;
  return check.data ? (check.data.host ? `${check.data.host}/${check.data.name}` : check.data.name) : reference;
}

export function DependencyName({ reference }: { reference: string }) {
  return <>{useDependencyName(reference)}</>;
}

// DependencyChip is a chosen dependency with its way out; the button says the name shown, not the raw reference.
function DependencyChip({ reference, onRemove }: { reference: string; onRemove: () => void }) {
  const { t } = useTranslation();
  const name = useDependencyName(reference);
  return (
    <button type="button" className={f.secondary} aria-label={t("hostform.depends_remove", { name })} onClick={onRemove}>
      {name} ×
    </button>
  );
}

// DependencyLink is DependencyName, linking to the object's page when it has one.
export function DependencyLink({ reference, className }: { reference: string; className?: string }) {
  const path = refPath(reference);
  const name = <DependencyName reference={reference} />;
  return path ? (
    <Link to={path} className={className}>
      {name}
    </Link>
  ) : (
    <span className={className}>{name}</span>
  );
}

// DependsPicker edits what an object depends on (spec 051): chips for what is chosen, and a box
// that searches every host, check and target on the server as the person types. exclude is the
// object being edited, whose dependents the server leaves out so a cycle cannot be chosen.
export function DependsPicker({
  value,
  onChange,
  exclude,
  error,
  hint,
}: {
  value: string[];
  onChange: (next: string[]) => void;
  exclude?: string;
  error?: string;
  hint?: string;
}) {
  const { t } = useTranslation();
  const listId = useId();
  const noteId = useId();
  const errorId = useId();
  const box = useRef<HTMLInputElement>(null);
  const [typed, setTyped] = useState("");
  const term = typed.trim();
  const found = useQuery({
    queryKey: ["dep-candidates", term, exclude ?? ""],
    queryFn: () => get<Candidate[]>(`/dependencies/candidates?limit=20&q=${encodeURIComponent(term)}&exclude=${encodeURIComponent(exclude ?? "")}`),
    staleTime: 10_000,
    retry: 0,
  });
  const options = (found.data ?? []).filter((c) => !value.includes(c.ref));
  const chosen = pick(options, typed);
  const add = () => {
    if (!chosen) return;
    onChange([...value, chosen.ref]);
    setTyped("");
  };
  return (
    <fieldset className={f.choices}>
      <legend className={f.legend}>{t("host.depends_on")}</legend>
      <p id={noteId} className={f.hint}>
        {hint ?? t("depends.hint")}
      </p>
      <div className={s.inline}>
        {value.map((ref) => (
          <DependencyChip
            key={ref}
            reference={ref}
            onRemove={() => {
              onChange(value.filter((x) => x !== ref));
              box.current?.focus(); // the chip that had the focus is gone: keep the place in the form
            }}
          />
        ))}
      </div>
      <div className={s.inline}>
        <input
          ref={box}
          list={listId}
          aria-invalid={error ? true : undefined}
          aria-describedby={error ? `${noteId} ${errorId}` : noteId}
          value={typed}
          aria-label={t("depends.add")}
          placeholder={t("depends.add")}
          onChange={(e) => setTyped(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && chosen) {
              e.preventDefault();
              add();
            }
          }}
        />
        <datalist id={listId}>
          {options.map((c) => (
            <option key={c.ref} value={optionText(c)} label={t("depends.kind_" + c.kind)} />
          ))}
        </datalist>
        <button type="button" className={f.secondary} disabled={!chosen} onClick={add}>
          {t("hostform.depends_add_button")}
        </button>
      </div>
      <LoadFailed query={found} />
      {error && (
        <p id={errorId} className={s.fieldError} role="alert">
          {error}
        </p>
      )}
    </fieldset>
  );
}

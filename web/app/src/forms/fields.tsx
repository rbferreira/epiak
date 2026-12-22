// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useId, useRef, useState, type InputHTMLAttributes, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import f from "../routes/Form.module.css";
import { ChoiceRow } from "./ChoiceRow";
import s from "./Forms.module.css";

// Every field of a configuration form: its label, what it is for, an example, the control, and
// under it the API's message when the value was refused (FR-002).
interface Shell {
  label: string;
  hint?: string;
  example?: string;
  error?: string;
}

function FieldShell({ label, hint, example, error, id, children }: Shell & { id: string; children: ReactNode }) {
  const hintId = hint || example ? id + "-hint" : undefined;
  return (
    <div className={f.field}>
      <label htmlFor={id}>{label}</label>
      {children}
      {(hint || example) && (
        <p className={f.hint} id={hintId}>
          {hint} {example && <span className={s.example}>{example}</span>}
        </p>
      )}
      {error && (
        <p className={s.fieldError} id={id + "-error"} role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

function described(id: string, p: Shell) {
  const ids = [p.hint || p.example ? id + "-hint" : "", p.error ? id + "-error" : ""].filter(Boolean).join(" ");
  return { "aria-describedby": ids || undefined, "aria-invalid": p.error ? true : undefined };
}

type TextProps = Shell & Omit<InputHTMLAttributes<HTMLInputElement>, "value" | "onChange"> & {
  value: string;
  onChange: (v: string) => void;
};

export function TextField({ label, hint, example, error, value, onChange, ...input }: TextProps) {
  const id = useId();
  return (
    <FieldShell {...{ label, hint, example, error, id }}>
      <input id={id} value={value} onChange={(e) => onChange(e.target.value)} {...described(id, { label, hint, example, error })} {...input} />
    </FieldShell>
  );
}

type FileProps = Shell & {
  id?: string;
  accept?: string;
  required?: boolean;
  disabled?: boolean;
  fileName?: string | null;
  onChange: (file: File | null) => void;
};

// FileField replaces the browser's native file control (whose text follows the OS language) with
// a house secondary button and the chosen file's name, keeping the real input labelled and
// keyboard-reachable.
export function FileField({ label, hint, example, error, id: givenId, accept, required, disabled, fileName, onChange }: FileProps) {
  const autoId = useId();
  const id = givenId ?? autoId;
  const inputRef = useRef<HTMLInputElement>(null);
  const { t } = useTranslation();
  const [pickedName, setPickedName] = useState<string | null>(null);
  const shownName = fileName !== undefined ? fileName : pickedName;
  return (
    <FieldShell {...{ label, hint, example, error, id }}>
      <div className={s.fileRow}>
        <input
          id={id}
          ref={inputRef}
          type="file"
          className={s.fileInput}
          accept={accept}
          required={required}
          disabled={disabled}
          onChange={(e) => {
            const picked = e.target.files?.[0] ?? null;
            setPickedName(picked?.name ?? null);
            onChange(picked);
          }}
          {...described(id, { label, hint, example, error })}
        />
        <span
          className={s.fileButton}
          aria-hidden="true"
          aria-disabled={disabled || undefined}
          onClick={() => {
            if (!disabled) inputRef.current?.click();
          }}
        >
          {t("form.file_choose")}
        </span>
        <span className={shownName ? s.fileName : s.fileEmpty} title={shownName ?? undefined}>
          {shownName ?? t("form.file_none")}
        </span>
      </div>
    </FieldShell>
  );
}

// ClockField is a time of day in 24 hours, written HH:MM as everywhere else in Epiak. The browser's
// own time control follows the machine's locale (10:30 PM), so it is a plain field that reads what was
// typed ("930" is 09:30) when it is left.
export function ClockField({
  label,
  hint,
  example,
  error,
  value,
  onChange,
  normalize,
  required,
}: Shell & { value: string; onChange: (v: string) => void; normalize: (v: string) => string; required?: boolean }) {
  const id = useId();
  const { t } = useTranslation();
  return (
    <FieldShell {...{ label, hint, example, error, id }}>
      <input
        id={id}
        type="text"
        inputMode="numeric"
        autoComplete="off"
        placeholder={t("forms.clock_placeholder")}
        maxLength={5}
        required={required}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onBlur={() => onChange(normalize(value))}
        {...described(id, { label, hint, example, error })}
      />
    </FieldShell>
  );
}

type NumberProps = Shell & {
  value: number | null;
  onChange: (v: number | null) => void;
  unit?: string;
  min?: number;
  max?: number;
  step?: number;
};

// NumberField writes its unit beside the value and its range in the hint.
export function NumberField({ label, hint, example, error, value, onChange, unit, min, max, step }: NumberProps) {
  const id = useId();
  return (
    <FieldShell {...{ label, hint, example, error, id }}>
      <span className={s.inline}>
        <input
          id={id}
          type="number"
          inputMode="decimal"
          value={value ?? ""}
          min={min}
          max={max}
          step={step ?? "any"}
          onChange={(e) => onChange(e.target.value === "" ? null : Number(e.target.value))}
          {...described(id, { label, hint, example, error })}
        />
        {unit && <span className={s.unit}>{unit}</span>}
      </span>
    </FieldShell>
  );
}

type SelectProps = Shell & {
  value: string;
  onChange: (v: string) => void;
  options: { value: string; label: string }[];
};

export function Select({ label, hint, example, error, value, onChange, options }: SelectProps) {
  const id = useId();
  return (
    <FieldShell {...{ label, hint, example, error, id }}>
      <select id={id} value={value} onChange={(e) => onChange(e.target.value)} {...described(id, { label, hint, example, error })}>
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
    </FieldShell>
  );
}

type ToggleProps = { label: string; hint?: string; checked: boolean; onChange: (v: boolean) => void; disabled?: boolean };

// Toggle is a choice written as a row (DESIGN.md §4 Pages): delegates to ChoiceRow.
export function Toggle(props: ToggleProps) {
  return <ChoiceRow {...props} />;
}

// formatDuration writes seconds as the design system does: units small and close, 1m 30s.
export function formatDuration(s: number): string {
  if (!s) return "—";
  const parts: string[] = [];
  for (const [unit, n] of [["d", 86400], ["h", 3600], ["m", 60], ["s", 1]] as const) {
    if (s >= n) {
      parts.push(`${Math.floor(s / n)}${unit}`);
      s %= n;
    }
  }
  return parts.join(" ");
}

// parseDuration reads "90", "90s", "1m 30s", "2h" into seconds; null when it is not a duration.
export function parseDuration(text: string): number | null {
  const t = text.trim().toLowerCase();
  if (/^\d+$/.test(t)) return Number(t);
  if (!/^(\d+\s*[dhms]\s*)+$/.test(t)) return null;
  const size = { d: 86400, h: 3600, m: 60, s: 1 } as const;
  let total = 0;
  for (const m of t.matchAll(/(\d+)\s*([dhms])/g)) total += Number(m[1]) * size[m[2] as keyof typeof size];
  return total;
}

type DurationProps = Shell & { value: number; onChange: (v: number) => void };

// parseDurationInput reads what a person typed in DurationField: empty or an em dash means 0.
function parseDurationInput(text: string): number | null {
  const t = text.trim();
  if (t === "" || t === "—") return 0;
  return parseDuration(t);
}

// DurationField keeps seconds and shows them as 1m 30s; a value it cannot read is not sent.
export function DurationField({ label, hint, example, error, value, onChange }: DurationProps) {
  const id = useId();
  const { t } = useTranslation();
  const [text, setText] = useState(() => formatDuration(value));
  const [prevValue, setPrevValue] = useState(value);
  if (prevValue !== value) {
    setPrevValue(value);
    if (parseDurationInput(text) !== value) {
      setText(formatDuration(value));
    }
  }
  const ex = example ?? t("form.duration_example");
  return (
    <FieldShell {...{ label, hint, example: ex, error, id }}>
      <input
        id={id}
        value={text}
        onChange={(e) => {
          const next = e.target.value;
          setText(next);
          const v = parseDurationInput(next);
          if (v !== null) onChange(v);
        }}
        onBlur={() => {
          const v = parseDurationInput(text);
          if (v !== null && v !== value) onChange(v);
          setText(formatDuration(v ?? value));
        }}
        {...described(id, { label, hint, example: ex, error })}
      />
    </FieldShell>
  );
}

type LabelsProps = {
  label: string;
  hint?: string;
  error?: string;
  value: Record<string, string>;
  onChange: (v: Record<string, string>) => void;
  // What a pair is called, for headers and the like: catalog keys of the key, the value and "add".
  words?: { key: string; value: string; add: string };
};

let labelRowIds = 0; // row identity for React; never shown
const sameLabels = (a: Record<string, string>, b: Record<string, string>) => JSON.stringify(Object.entries(a).sort()) === JSON.stringify(Object.entries(b).sort());

// LabelsField edits key=value pairs, one row each; an empty key is dropped when saved. The rows are
// kept here, not rebuilt from the object at each keystroke: while a key is typed it may equal
// another row's for a moment, and an object would merge the two rows.
export function LabelsField({ label, hint, error, value, onChange, words }: LabelsProps) {
  const { t } = useTranslation();
  const w = words ?? { key: "form.label_key", value: "form.label_value", add: "form.add_label" };
  const fresh = (labels: Record<string, string>) => Object.entries(labels).map(([k, v]) => ({ id: labelRowIds++, k, v }));
  const [rows, setRows] = useState(() => fresh(value));
  // The form took the labels back (a conflict was reloaded, or Discard): start the rows again from them.
  // A row with no key yet is not a label: it stays out of the value, so adding one is not a change.
  const toMap = (rs: typeof rows) => Object.fromEntries(rs.filter((r) => r.k !== "").map((r) => [r.k, r.v]));
  if (!sameLabels(toMap(rows), value)) setRows(fresh(value));
  const write = (next: typeof rows) => {
    setRows(next);
    onChange(toMap(next));
  };
  const box = useRef<HTMLFieldSetElement>(null);
  const add = useRef<HTMLButtonElement>(null);
  // The button that had the focus goes with its row: the focus stays in the field.
  const keepFocus = () => (add.current && !add.current.disabled ? add.current : box.current?.querySelector("input"))?.focus();
  return (
    <fieldset ref={box} className={f.choices}>
      <legend className={f.legend}>{label}</legend>
      {hint && <p className={f.hint}>{hint}</p>}
      <div className={s.labels}>
        {rows.map((r, i) => (
          <div key={r.id} className={s.labelRow}>
            <input aria-label={t(w.key)} value={r.k} onChange={(e) => write(rows.map((x) => (x.id === r.id ? { ...x, k: e.target.value } : x)))} />
            <input aria-label={t(w.value)} value={r.v} onChange={(e) => write(rows.map((x) => (x.id === r.id ? { ...x, v: e.target.value } : x)))} />
            <button
              type="button"
              className={f.secondary}
              aria-label={r.k.trim() ? t("form.remove_row_named", { name: r.k.trim() }) : t("form.remove_row_numbered", { n: i + 1 })}
              onClick={() => {
                write(rows.filter((x) => x.id !== r.id));
                keepFocus();
              }}
            >
              {t("form.remove_row")}
            </button>
          </div>
        ))}
      </div>
      <span>
        <button ref={add} type="button" className={f.secondary} disabled={rows.some((r) => r.k === "")} onClick={() => setRows([...rows, { id: labelRowIds++, k: "", v: "" }])}>
          {t(w.add)}
        </button>
      </span>
      {error && (
        <p className={s.fieldError} role="alert">
          {error}
        </p>
      )}
    </fieldset>
  );
}

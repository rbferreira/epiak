// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useLabels } from "../api/labels";
import { Combobox } from "../components/Combobox";
import f from "../routes/Form.module.css";
import s from "./Forms.module.css";
import { keyProblem, keysIn, labelsOf, reservedForHosts, rowsOf, valuesOf, type LabelPair } from "./labels";

// The rule of a label, written out before anything is typed wrong (spec 021 FR-001).
export function LabelRule({ id }: { id: string }) {
  const { t } = useTranslation();
  return (
    <p className={f.hint} id={id}>
      {t("labels.rule")} <span className={s.example}>{t("labels.example")}</span>
    </p>
  );
}

// LabelProblem is the message for a key that breaks the rule: it says the rule again.
export function LabelProblem({ id, name, reserved }: { id: string; name: string; reserved?: readonly string[] }) {
  const { t } = useTranslation();
  const problem = keyProblem(name, reserved);
  if (!problem) return null;
  return (
    <p className={s.fieldError} id={id} role="alert">
      {t(problem === "reserved" ? "labels.err_reserved" : "labels.err_invalid", { name })}
    </p>
  );
}

interface PairProps {
  k: string;
  v: string;
  onKey: (k: string) => void;
  onValue: (v: string) => void;
  pairs: readonly LabelPair[];
  reserved?: readonly string[];
  describedBy?: string; // the rule and the problem, for the key (a value may be any text: nothing to say of it)
  valueDisabled?: boolean; // a removal needs only the key
}

// LabelPairInput is the two comboboxes of a label: the key offers the keys in use; the value, the
// values in use for the key chosen. Anything may be typed in either.
export function LabelPairInput({ k, v, onKey, onValue, pairs, reserved = reservedForHosts, describedBy, valueDisabled }: PairProps) {
  const { t } = useTranslation();
  const announce = (n: number) => t("labels.suggestions", { count: n });
  return (
    <>
      <Combobox
        label={t("labels.key")}
        value={k}
        onChange={onKey}
        options={keysIn(pairs, reserved)}
        placeholder={t("labels.key_placeholder")}
        describedBy={describedBy}
        invalid={keyProblem(k.trim(), reserved) !== null}
        announce={announce}
      />
      <Combobox
        label={t("labels.value")}
        value={v}
        onChange={onValue}
        options={valuesOf(pairs, k.trim())}
        placeholder={t("labels.value_placeholder")}
        announce={announce}
        disabled={valueDisabled}
      />
    </>
  );
}

interface Props {
  label: string;
  hint?: string;
  error?: string;
  value: Record<string, string>;
  onChange: (v: Record<string, string>) => void;
  reserved?: readonly string[]; // the keys this kind of object may not use
}

interface Row {
  id: number;
  k: string;
  v: string;
}

let rowIds = 0; // row identity for React; never shown

const same = (a: Record<string, string>, b: Record<string, string>) =>
  JSON.stringify(Object.entries(a).sort()) === JSON.stringify(Object.entries(b).sort());

// LabelsInput edits the labels of a host or a target: one row per label, each a key and a value
// that offer what is already in use and take what is new, with the rule under the field and a
// message that repeats it for a key that breaks it. Rows that are not complete are kept while a
// person types and left out of what is sent.
export function LabelsInput({ label, hint, error, value, onChange, reserved = reservedForHosts }: Props) {
  const { t } = useTranslation();
  const ruleId = useId();
  const errorId = useId();
  const add = useRef<HTMLButtonElement>(null);
  const pairs = useLabels().data?.labels ?? [];
  const fresh = (labels: Record<string, string>): Row[] => rowsOf(labels).map(([k, v]) => ({ id: rowIds++, k, v }));
  const [rows, setRows] = useState<Row[]>(() => fresh(value));
  const sent = labelsOf(rows.map((r) => [r.k, r.v]));
  // The form took the labels back (a conflict was reloaded): start the rows again from them.
  // What the form holds is compared as it would be sent: a label with an empty or padded value (the
  // API takes one) would otherwise never match and start the rows again at every render.
  if (!same(sent, labelsOf(rowsOf(value)))) setRows(fresh(value));

  const write = (r: Row[]) => {
    setRows(r);
    onChange(labelsOf(r.map((x) => [x.k, x.v])));
  };
  const edit = (id: number, part: Partial<Row>) => write(rows.map((r) => (r.id === id ? { ...r, ...part } : r)));
  return (
    <fieldset className={f.choices} aria-describedby={error ? errorId : undefined}>
      <legend className={f.legend}>{label}</legend>
      {hint && <p className={f.hint}>{hint}</p>}
      <LabelRule id={ruleId} />
      <div className={s.labels}>
        {rows.map((r, i) => {
          const problemId = `${ruleId}-p${r.id}`;
          const bad = keyProblem(r.k.trim(), reserved) !== null;
          return (
            <div key={r.id} className={s.labelBlock}>
              <div className={s.pairRow}>
                <LabelPairInput
                  k={r.k}
                  v={r.v}
                  onKey={(k) => edit(r.id, { k })}
                  onValue={(v) => edit(r.id, { v })}
                  pairs={pairs}
                  reserved={reserved}
                  describedBy={bad ? `${ruleId} ${problemId}` : ruleId}
                />
                <button
                  type="button"
                  className={f.secondary}
                  aria-label={r.k.trim() ? t("form.remove_row_named", { name: r.k.trim() }) : t("form.remove_row_numbered", { n: i + 1 })}
                  onClick={() => {
                    write(rows.filter((x) => x.id !== r.id));
                    add.current?.focus(); // the button that had the focus goes with its row
                  }}
                >
                  {t("form.remove_row")}
                </button>
              </div>
              <LabelProblem id={problemId} name={r.k.trim()} reserved={reserved} />
            </div>
          );
        })}
      </div>
      <span>
        <button ref={add} type="button" className={f.secondary} onClick={() => setRows([...rows, { id: rowIds++, k: "", v: "" }])}>
          {t("form.add_label")}
        </button>
      </span>
      {error && (
        <p id={errorId} className={s.fieldError} role="alert">
          {error}
        </p>
      )}
    </fieldset>
  );
}

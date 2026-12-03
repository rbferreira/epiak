// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useId, type ReactNode } from "react";
import sw from "../components/Switch.module.css";
import s from "./ChoiceRow.module.css";

export interface ChoiceRowProps {
  label: string;
  hint?: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
}

// ChoiceRow is a boolean setting written as a row (DESIGN.md §4): what it is in 14 px 600, an
// optional sentence under it in --muted at most 72 characters wide, and the sliding switch at the
// right, with no bordered box inside the panel.
export function ChoiceRow({ label, hint, checked, onChange, disabled }: ChoiceRowProps) {
  const id = useId();
  const hintId = hint ? id + "-hint" : undefined;
  return (
    <div className={s.row} data-choice-row="">
      <div className={s.text}>
        <label htmlFor={id} className={s.label}>
          {label}
        </label>
        {hint && (
          <span id={hintId} className={s.hint}>
            {hint}
          </span>
        )}
      </div>
      <input
        id={id}
        type="checkbox"
        className={sw.switch}
        checked={checked}
        disabled={disabled}
        aria-describedby={hintId}
        onChange={(e) => onChange(e.target.checked)}
      />
    </div>
  );
}

// ChoiceRows groups adjacent ChoiceRow items inside a panel so each is separated by a 1 px --line
// rule with no outer card border.
export function ChoiceRows({ children }: { children: ReactNode }) {
  return <div className={s.group}>{children}</div>;
}

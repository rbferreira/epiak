// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useId, useState, type KeyboardEvent } from "react";
import { filterOptions } from "../forms/labels";
import s from "./Combobox.module.css";

interface Props {
  label: string; // the accessible name; the field has no visible label of its own
  value: string;
  onChange: (value: string) => void;
  options: readonly string[]; // offered when they match what is typed; anything else may be typed
  describedBy?: string;
  invalid?: boolean;
  placeholder?: string;
  // Said to a screen reader when the list opens or changes: "3 suggestions".
  announce: (count: number) => string;
  disabled?: boolean;
}

// Combobox is a text field that offers a list and accepts what is not in it (ARIA 1.2, editable
// combobox with list autocomplete). Down and Up move through the list, Enter takes the highlighted
// option, Escape closes it, Tab leaves with what was typed. The option highlighted is announced
// through aria-activedescendant; focus never leaves the field.
export function Combobox({ label, value, onChange, options, describedBy, invalid, placeholder, announce, disabled }: Props) {
  const id = useId();
  const listId = id + "-list";
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);
  const shown = filterOptions(options, value);
  const expanded = open && shown.length > 0;
  const optionId = (i: number) => `${id}-o${i}`;

  const choose = (v: string) => {
    onChange(v);
    setOpen(false);
    setActive(-1);
  };

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    switch (e.key) {
      case "ArrowDown":
      case "ArrowUp": {
        if (shown.length === 0) return;
        e.preventDefault();
        if (!expanded) {
          setOpen(true);
          setActive(e.key === "ArrowDown" ? 0 : shown.length - 1);
          return;
        }
        const step = e.key === "ArrowDown" ? 1 : -1;
        setActive((a) => (a < 0 ? (step === 1 ? 0 : shown.length - 1) : (a + step + shown.length) % shown.length));
        return;
      }
      case "Enter": {
        const pick = shown[active];
        if (expanded && pick !== undefined) {
          e.preventDefault(); // takes the option; it does not submit the form
          choose(pick);
        }
        return;
      }
      case "Escape":
        if (expanded) {
          e.preventDefault();
          e.stopPropagation(); // closes the list, not the dialog around it
          setOpen(false);
          setActive(-1);
        }
        return;
    }
  };

  return (
    <div className={s.box}>
      <input
        role="combobox"
        aria-label={label}
        aria-expanded={expanded}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={expanded && active >= 0 ? optionId(active) : undefined}
        aria-describedby={describedBy}
        aria-invalid={invalid ? true : undefined}
        autoComplete="off"
        spellCheck={false}
        value={value}
        placeholder={placeholder}
        disabled={disabled}
        onChange={(e) => {
          onChange(e.target.value);
          setOpen(true);
          setActive(-1);
        }}
        onFocus={() => setOpen(true)}
        onClick={() => setOpen(true)}
        onBlur={() => {
          setOpen(false);
          setActive(-1);
        }}
        onKeyDown={onKeyDown}
      />
      <ul id={listId} role="listbox" aria-label={label} className={s.list} data-float hidden={!expanded}>
        {shown.map((o, i) => (
          <li
            key={o}
            id={optionId(i)}
            role="option"
            aria-selected={i === active}
            data-active={i === active ? "" : undefined}
            // mousedown, not click: the field's blur would close the list before a click lands.
            onMouseDown={(e) => {
              e.preventDefault();
              choose(o);
            }}
          >
            {o}
          </li>
        ))}
      </ul>
      <span className="visually-hidden" role="status">
        {expanded ? announce(shown.length) : ""}
      </span>
    </div>
  );
}

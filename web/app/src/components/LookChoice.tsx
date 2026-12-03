// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useRef, type KeyboardEvent } from "react";
import { useTranslation } from "react-i18next";
import { LOOKS, type Look } from "../theme/theme";
import { nextValue } from "./Segmented";
import s from "./LookChoice.module.css";

const KEY: Record<Look, string> = { instrument: "instrument", "glass-a": "glass_a", "glass-b": "glass_b" };

// LookChoice is the choice of a look (spec 108, US1): three options, each with a small live
// sample drawn with that look's own tokens (its data-look scopes them), its name and one sentence.
// A radio group: the arrow keys move the choice, only the chosen option is in the Tab order.
export function LookChoice({ value, onChange, label }: { value: Look; onChange: (v: Look) => void; label: string }) {
  const { t } = useTranslation();
  const refs = useRef<Partial<Record<Look, HTMLButtonElement | null>>>({});
  const onKeyDown = (e: KeyboardEvent) => {
    const next = nextValue(LOOKS, value, e.key);
    if (!next) return;
    e.preventDefault();
    onChange(next);
    refs.current[next]?.focus();
  };
  return (
    <div role="radiogroup" aria-label={label} className={s.choices} onKeyDown={onKeyDown}>
      {LOOKS.map((look) => {
        const on = look === value;
        return (
          <button
            key={look}
            ref={(el) => {
              refs.current[look] = el;
            }}
            type="button"
            role="radio"
            aria-checked={on}
            tabIndex={on ? 0 : -1}
            className={s.choice}
            onClick={() => onChange(look)}
          >
            <span className={s.sample} data-look={look} aria-hidden="true">
              <span className={s.sampleBar} />
              <span className={s.samplePanel}>
                <span className={s.sampleMark} />
                <span className={s.sampleLine} />
                <span className={s.sampleLine} />
              </span>
            </span>
            <strong className={s.name}>{t("appearance.look_" + KEY[look])}</strong>
            <span className={s.about}>{t("appearance.look_" + KEY[look] + "_about")}</span>
          </button>
        );
      })}
    </div>
  );
}

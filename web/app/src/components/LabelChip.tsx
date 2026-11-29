// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useLabelColor } from "../api/labels";
import { hexStyle } from "../forms/labels";
import s from "./LabelChip.module.css";

// LabelChip is a label as a small tag (DESIGN.md §4, "Label tags"): the value, with the key on
// hover, or beside it when withKey is set. An administrator's colour is a small square before the
// value, never the text and never a fill. The colour only groups: the words (key and value) carry
// the meaning, so nothing is lost without it.
export function LabelChip({ name, value, withKey, color: shown }: { name: string; value: string; withKey?: boolean; color?: string }) {
  const saved = useLabelColor(name, value);
  const color = shown ?? saved; // a colour given is shown instead: the preview of one not yet saved
  return (
    <span className={s.chip} data-color={color || undefined} style={hexStyle(color)} title={`${name}: ${value}`}>
      <span>
        {withKey && <span className={s.key}>{name}=</span>}
        {value}
      </span>
    </span>
  );
}


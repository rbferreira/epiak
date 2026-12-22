// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// A plain meter (DESIGN.md §4, the table's metric bar): a 4 px bar, with a tick at the limit when
// it has a real one. Gray while the value is within it; the medium color only when it is past it,
// together with the value.
import s from "./Meter.module.css";

export function Meter({
  fill,
  tick,
  over = false,
  label,
  valueText,
  markTitle,
}: {
  fill: number; // 0 to 100
  tick?: number; // 0 to 100
  over?: boolean;
  label: string;
  valueText: string;
  markTitle?: string; // what the mark on the bar means
}) {
  return (
    <div className={s.meter} role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(fill)} aria-valuetext={valueText} data-over={over ? "true" : "false"}>
      <span className={s.fill} style={{ width: `${fill}%` }} />
      {tick !== undefined && <span className={s.tick} style={{ left: `${tick}%` }} title={markTitle} />}
    </div>
  );
}

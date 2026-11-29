// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The ring gauge of DESIGN.md §4: 48 ticks, gray up to the value, a darker tick at the limit, and
// the medium color only when the value is past its limit.
import type { ReactNode } from "react";
import s from "./Gauge.module.css";

const TICKS = 48;

export function Gauge({
  value,
  limit,
  hot = false,
  center,
  label,
  children,
}: {
  value: number; // 0 to 100
  limit?: number;
  hot?: boolean;
  center: ReactNode;
  label: string;
  children?: ReactNode;
}) {
  const ticks = [];
  for (let i = 0; i < TICKS; i++) {
    const a = (i / TICKS) * 2 * Math.PI - Math.PI / 2;
    const on = i / TICKS < value / 100;
    ticks.push(
      <line
        key={i}
        x1={50 + Math.cos(a) * 38}
        y1={50 + Math.sin(a) * 38}
        x2={50 + Math.cos(a) * 48}
        y2={50 + Math.sin(a) * 48}
        className={on ? (hot ? s.hot : s.on) : s.off}
      />,
    );
  }
  let mark = null;
  if (limit !== undefined) {
    const a = (limit / 100) * 2 * Math.PI - Math.PI / 2;
    mark = <line x1={50 + Math.cos(a) * 33} y1={50 + Math.sin(a) * 33} x2={50 + Math.cos(a) * 50} y2={50 + Math.sin(a) * 50} className={s.limit} />;
  }
  return (
    <div className={hot ? `${s.gauge} ${s.isHot}` : s.gauge}>
      <div className={s.ring}>
        <svg viewBox="0 0 100 100" aria-hidden="true">
          {ticks}
          {mark}
        </svg>
        <span className={s.center}>
          <span>{center}</span>
        </span>
      </div>
      <div className={s.info}>
        <span className={s.label}>{label}</span>
        {children}
      </div>
    </div>
  );
}

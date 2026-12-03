// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import s from "./Empty.module.css";

export interface EmptyProps {
  children: ReactNode;
  action?: ReactNode;
  /** Set when already rendered inside a panel so no second bordered box is drawn. */
  inPanel?: boolean;
  className?: string;
}

// Empty is the one empty state for lists and panels (DESIGN.md §5): a centred muted sentence with
// an optional action under it.
export function Empty({ children, action, inPanel = false, className }: EmptyProps) {
  const cls = [s.empty, inPanel && s.inPanel, className].filter(Boolean).join(" ");
  return (
    <div className={cls} data-empty={inPanel ? "in-panel" : "panel"}>
      <p className={s.text}>{children}</p>
      {action && <div className={s.action}>{action}</div>}
    </div>
  );
}

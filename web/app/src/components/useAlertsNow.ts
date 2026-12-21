// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useEffect, useState } from "react";
import { nextLeave } from "../routes/overview-data";

type Seeable = Parameters<typeof nextLeave>[0][number];

// useAlertsNow returns the present time (ms) for deciding which alerts are still active (spec 117),
// and draws the screen again when the next seen info incident is due to leave: one timer for the
// earliest of those marks, none when nothing waits, cleared when the list changes or the screen goes.
// useNow's 30 s tick would do for a label, not for a row that must leave on its minute.
export function useAlertsNow(incidents: Seeable[]): number {
  const [, redraw] = useState(0);
  const now = Date.now();
  const next = nextLeave(incidents, now);
  useEffect(() => {
    if (next === null) return;
    const id = setTimeout(() => redraw((n) => n + 1), Math.max(next - Date.now(), 0) + 50);
    return () => clearTimeout(id);
  }, [next]);
  return now;
}

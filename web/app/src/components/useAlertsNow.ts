// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useEffect, useState } from "react";
import { serverNow } from "../api/clock";
import { nextLeave } from "../routes/overview-data";

type Seeable = Parameters<typeof nextLeave>[0][number];

// useAlertsNow returns the present time (ms) for deciding which alerts are still active (spec 117),
// and draws the screen again when the next seen info incident is due to leave: one timer for the
// earliest of those marks, none when nothing waits, cleared when the list changes or the screen goes.
// useNow's 30 s tick would do for a label, not for a row that must leave on its minute.
export function useAlertsNow(incidents: Seeable[]): number {
  const [drawn, redraw] = useState(0);
  const now = serverNow(); // the acknowledgment's time is the server's: so is the present
  const next = nextLeave(incidents, now);
  useEffect(() => {
    if (next === null) return;
    const id = setTimeout(() => redraw((n) => n + 1), Math.max(next - serverNow(), 0) + 50);
    return () => clearTimeout(id);
    // After each timer the effect runs again: a timer that fired a moment early (the server's clock
    // is known to the second) finds the row still due and waits for it once more, instead of never.
  }, [next, drawn]);
  return now;
}

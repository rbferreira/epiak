// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useState } from "react";

// Tick is a counter's number (spec 085): when it changes it cross-fades in, so a live count does
// not flicker; the first value just shows. Tabular figures, set by the caller's class, keep its
// width.
export function Tick({ value, className }: { value: string | number; className?: string }) {
  const [first] = useState(value);
  return (
    <span key={String(value)} className={className} data-tick={value !== first ? "" : undefined}>
      {value}
    </span>
  );
}

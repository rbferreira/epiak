// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useEffect, useState } from "react";

// useNow ticks every 30 s, so relative times ("3 min ago") age without a refetch.
export function useNow(active = true): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    const id = setInterval(() => setNow(Date.now()), 30_000);
    return () => clearInterval(id);
  }, [active]);
  return now;
}

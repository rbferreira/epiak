// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useEffect, useState } from "react";
import { serverNow } from "../api/clock";

// useNow ticks every 30 s, so relative times ("3 min ago") age without a refetch. It is the present
// by the server's clock: the times it is compared with are the server's.
export function useNow(active = true): number {
  const [now, setNow] = useState(() => serverNow());
  useEffect(() => {
    if (!active) return;
    const id = setInterval(() => setNow(serverNow()), 30_000);
    return () => clearInterval(id);
  }, [active]);
  return now;
}

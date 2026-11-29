// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The speed chart of a speed check (spec 075), as its own page and its host's page draw it.
import { quote } from "./presence";
import type { SeriesQuery } from "./query";

export interface SpeedCheck {
  name: string;
  host?: string;
  interval_s: number;
  timeout_s?: number;
}

// speedQueries holds each sample for the interval and one run's timeout: with one sample every few
// hours a plain selector's five-minute look-back would draw nothing, and a window of exactly the
// interval would leave a gap whenever a run comes late.
export function speedQueries(c: SpeedCheck): SeriesQuery[] {
  const selector = `{check=${quote(c.name)},host=${quote(c.host ?? "")}}`;
  const held = c.interval_s + (c.timeout_s ?? 0);
  return (["download", "upload"] as const).map((way) => ({
    expr: `last_over_time(epiak_check_${way}_bits_per_second${selector}[${held}s]) / 1e6`,
    label: `check.${way}_series`,
  }));
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Predictive alerts (spec 056): what the panel shows of an imminent forecast. A prediction is
// never an incident; these helpers only word it.

export interface Forecast {
  host: string;
  threshold: string;
  mountpoint: string;
  value: number;
  limit: number;
  slope_per_day: number;
  r2: number;
  crosses_at: string;
  computed_at: string;
}

// When the threshold is reached, as the words of the locale: under a day, or about N days.
export type ForecastWhen = { kind: "less_than_day" } | { kind: "days"; count: number };

const hourMs = 3_600_000;
const dayMs = 24 * hourMs;

// forecastWhen rounds the time from the computation to the crossing to what a person reads.
export function forecastWhen(f: Forecast): ForecastWhen {
  const ms = Date.parse(f.crosses_at) - Date.parse(f.computed_at);
  if (!(ms >= dayMs)) return { kind: "less_than_day" };
  return { kind: "days", count: Math.round(ms / dayMs) };
}

// forecastName is the object a forecast is about: the disk, with its mountpoint or volume when the
// rule has one ("Disk /", "Disk C:"). A bare "/" does not read as a disk.
export function forecastName(f: Forecast, disk: string): string {
  return f.mountpoint ? `${disk} ${f.mountpoint}` : disk;
}

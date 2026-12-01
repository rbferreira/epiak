// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The health score's data and the words for each point lost (spec 076). The formula is the
// server's, in internal/healthscore; the screen only shows its arithmetic.
import { format } from "../charts/query";

export type Loss = {
  kind: "down" | "availability" | "latency" | "temperature";
  points: number;
  value?: number;
  usual?: number;
  ratio?: number;
  floor?: boolean; // latency: `usual` is the 5 ms minimum, not the median
};

export type HostScore = {
  host: string;
  severity?: string;
  weight: number;
  score: number | null;
  excluded?: "maintenance" | "disabled" | "unknown";
  losses: Loss[];
  // The incidents open on the host that the score does not count (spec 096): its thresholds,
  // containers, other checks, agent, and its own while it answers. Absent from an older server.
  open?: number[];
};

export type Contributor = { host: string; score: number; weight: number; lost: number; top?: Loss };

export type HealthScore = {
  at: string;
  network: { score: number | null; scored: number; excluded: number; total_weight: number; worst: Contributor[] };
  hosts: HostScore[];
  partial: ("latency" | "temperature")[]; // what could not be read, and so was not counted
};

type T = (key: string, opts?: Record<string, unknown>) => string;

// lossText says where a loss came from: "availability 98.1% in 24 h", "latency 3× its usual",
// "temperature 84 °C". The points are written next to it by the screen.
export function lossText(t: T, l: Loss, lang = "en"): string {
  switch (l.kind) {
    case "down":
      return t("healthscore.loss_down");
    case "availability":
      return t("healthscore.loss_availability", { value: format(l.value, "percent", lang) });
    case "latency":
      return t(l.floor ? "healthscore.loss_latency_floor" : "healthscore.loss_latency", {
        ratio: new Intl.NumberFormat(lang, { maximumFractionDigits: 1 }).format(l.ratio ?? 0),
        now: format(l.value, "seconds", lang),
        usual: format(l.usual, "seconds", lang),
      });
    case "temperature":
      return t("healthscore.loss_temperature", { value: format(l.value, "celsius", lang) });
  }
}

// minus writes points taken off, with a real minus sign: "−12".
export function minus(points: number, lang = "en"): string {
  // A share under 0.1 of the network has three decimals: "−0.047", never "−0".
  return "−" + new Intl.NumberFormat(lang, { maximumFractionDigits: points < 0.1 ? 3 : 1 }).format(points);
}

// openBeside lists, each once, the incidents open on the scored hosts that their scores do not
// count (spec 096, #313): a network "at 100" with these open must say so.
export function openBeside(hosts: HostScore[]): number[] {
  const ids = new Set<number>();
  for (const h of hosts) if (h.score !== null) for (const id of h.open ?? []) ids.add(id);
  return [...ids].sort((a, b) => a - b);
}

// noLossesKey is what a score with no point lost says: "Nothing lost." only when nothing is open
// beside it; otherwise what was not lost, and the open incidents are named apart (spec 096).
export function noLossesKey(open: number): string {
  return open > 0 ? "healthscore.no_losses_scope" : "healthscore.no_losses";
}

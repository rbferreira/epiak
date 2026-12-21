// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The health score's data and the words for each point lost (spec 076; open incidents since spec
// 100). The formula is the server's, in internal/healthscore; the screen only shows its arithmetic.
import { format } from "../charts/query";

export type Loss = {
  kind: "down" | "availability" | "latency" | "temperature" | "incident";
  points: number;
  value?: number;
  usual?: number;
  ratio?: number;
  floor?: boolean; // latency: `usual` is the 5 ms minimum, not the median
  incident?: number; // incident: its id
  severity?: string; // incident: its severity
  title?: string; // incident: its name, as every screen writes it (spec 099)
};

export type HostScore = {
  host: string;
  severity?: string;
  weight: number;
  score: number | null;
  excluded?: "maintenance" | "restarting" | "disabled" | "unknown";
  losses: Loss[];
  open?: number[]; // the open incidents that lower the score, one "incident" loss each (spec 100)
};

export type Contributor = { host: string; score: number; weight: number; lost: number; top?: Loss };

export type HealthScore = {
  at: string;
  network: { score: number | null; scored: number; excluded: number; total_weight: number; worst: Contributor[] };
  hosts: HostScore[];
  partial: ("latency" | "temperature" | "incidents")[]; // what could not be read, and so was not counted
};

type T = (key: string, opts?: Record<string, unknown>) => string;

// lossText says where a loss came from: "availability 98.1% in 24 h", "latency 3× its usual",
// "temperature 84 °C", or the open incident's own title ("Low memory on web1"). The points are
// written next to it by the screen.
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
    case "incident":
      return l.title || t("healthscore.loss_incident");
  }
}

// lossKey tells the losses of a host apart: several may be open incidents.
export const lossKey = (l: Loss) => (l.kind === "incident" ? `incident-${l.incident}` : l.kind);

// minus writes points taken off, with a real minus sign: "−12".
export function minus(points: number, lang = "en"): string {
  // A share under 0.1 of the network has three decimals: "−0.047", never "−0".
  return "−" + new Intl.NumberFormat(lang, { maximumFractionDigits: points < 0.1 ? 3 : 1 }).format(points);
}

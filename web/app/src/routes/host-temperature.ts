// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The temperature on a host's page (spec 013): the hottest relevant sensor of the host itself or,
// for a guest with no sensors of its own, of the machine it runs on, nearest first. Sensors come
// from node_exporter's hwmon collector through the query API (ADR-0010).
import { queryInstant, type InstantSample } from "../charts/query";

// Chips that measure the processor, in the names the kernel gives them; the first reading a page
// shows is the hottest of these, else the hottest sensor of any kind.
export const cpuChips = ["coretemp", "k10temp", "k8temp", "zenpower", "x86_pkg_temp", "cpu_thermal", "cpu-thermal"];

// A reading of 0 or past 150 is a chip with no sensor behind it, not a temperature.
const valid = (v: number) => v > 0 && v < 150;

const literal = (s: string) =>
  s
    .replace(/[.*+?^${}()|[\]\\]/g, "\\$&") // for the regular expression
    .replaceAll("\\", "\\\\") // for the PromQL string that holds it
    .replaceAll('"', '\\"');

// temperatureQuery is the hottest valid sensor of each chip kind, for the named hosts.
export function temperatureQuery(hosts: string[]): string {
  const re = hosts.map(literal).join("|");
  return `max by (host, chip_name) ((node_hwmon_temp_celsius{host=~"${re}"} > 0 < 150) * on (host, chip) group_left (chip_name) node_hwmon_chip_names{host=~"${re}"})`;
}

export interface Reading {
  host: string; // the machine the sensor is on
  chip: string; // the kind of chip: coretemp, nvme…
  value: number; // °C
}

// pickReading takes the chain (the host itself, then what it runs on, nearest first) and the
// samples, and returns the reading of the first machine that has sensors: its CPU's when it
// reports one, else its hottest. Nothing when no machine in the chain has any.
export function pickReading(chain: string[], samples: InstantSample[]): Reading | undefined {
  for (const host of chain) {
    const mine = samples.filter((s) => s.metric.host === host && valid(s.value));
    if (mine.length === 0) continue;
    const hottest = (xs: InstantSample[]) => xs.reduce((a, b) => (b.value > a.value ? b : a));
    const cpu = mine.filter((s) => cpuChips.includes(s.metric.chip_name ?? ""));
    const top = hottest(cpu.length > 0 ? cpu : mine);
    return { host, chip: top.metric.chip_name ?? "", value: top.value };
  }
  return undefined;
}

export async function fetchTemperature(chain: string[], signal?: AbortSignal): Promise<Reading | undefined> {
  return pickReading(chain, await queryInstant(temperatureQuery(chain), signal));
}

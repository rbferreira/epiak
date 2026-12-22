// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { get } from "../api/client";
import { BEATS, beatStates, tally, toBeats, type Beats } from "../routes/heartbeatModel";
import { shortTime, useTimeZone } from "./Time";
import s from "./Heartbeat.module.css";

// useHeartbeats reads the last results of the checks in one request, once for a whole list: of
// those named, or of all of them. Every minute, as the checks run.
export function useHeartbeats(ids?: number[]) {
  const key = ids ? [...ids].sort((a, b) => a - b).join(",") : "all";
  return useQuery({
    queryKey: ["heartbeats", key],
    queryFn: ({ signal }) => get<Record<string, Beats>>(ids ? `/checks/heartbeats?ids=${key}` : "/checks/heartbeats", { signal }),
    enabled: !ids || ids.length > 0,
    refetchInterval: 60_000,
    staleTime: 30_000,
    retry: 0,
  });
}

// Heartbeat is the strip of a check's last results: one bar each, the newest at the right. It is one
// image with a label that sums it up, and each bar says its time and what it was.
export function Heartbeat({ beats, name }: { beats: Beats | undefined; name?: string }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const bars = useMemo(() => toBeats(beats, BEATS, false), [beats]);
  const count = tally(bars);
  const seen = bars.length;
  const parts = beatStates.filter((x) => x !== "unknown" && count[x] > 0).map((x) => t("beats.part_" + x, { n: count[x] }));
  // The list and the milliseconds are written as the language writes them; the colon is the catalog's.
  const list = new Intl.ListFormat(i18n.language, { style: "short", type: "unit" });
  const ms = new Intl.NumberFormat(i18n.language, { style: "unit", unit: "millisecond" });
  const head = t("beats.label", { name: name ?? "", n: seen });
  const label = seen === 0 ? t("beats.none", { name: name ?? "" }) : parts.length === 0 ? head : t("beats.summary", { label: head, parts: list.format(parts) });
  return (
    <span className={s.strip} role="img" aria-label={label} data-empty={seen === 0 ? "" : undefined}>
      {seen === 0 && <span className={s.none} aria-hidden="true">—</span>}
      {bars.map((b, i) => (
        <i
          key={i}
          className={s.bar}
          data-state={b.state}
          title={
            b.at === null
              ? t("beats.state_unknown")
              : [shortTime(new Date(b.at * 1000).toISOString(), i18n.language, tz), t("beats.state_" + b.state), b.ms !== null ? ms.format(b.ms) : ""]
                  .filter(Boolean)
                  .join(" · ")
          }
        />
      ))}
    </span>
  );
}

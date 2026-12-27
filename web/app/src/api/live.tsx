// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Live updates through GET /events (research R4). Events only say that something changed: the
// screens refetch what they show, so a reconnect needs no replay.
import { useQueryClient } from "@tanstack/react-query";
import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { PREFIX } from "./client";

export type LiveStatus = "connecting" | "live" | "offline";

const LiveContext = createContext<LiveStatus>("connecting");

// useLive is the state of the stream, for the "not live" notice and the polling pace (FR-008).
export function useLive(): LiveStatus {
  return useContext(LiveContext);
}

// refetchEvery is how often a screen refreshes on its own: rarely while live (changes that only
// time makes, such as a maintenance window starting), every 30 s when not (FR-008).
export function refetchEvery(status: LiveStatus): number {
  return status === "live" ? 60_000 : 30_000;
}

interface Props {
  children: ReactNode;
  // onBye is told why the server closed the stream: a session that ended, a revoked panel.
  onBye?: (reason: string) => void;
}

function byeReason(data: string): string {
  try {
    return String(JSON.parse(data).reason ?? "");
  } catch {
    return "";
  }
}

// planEventId reads the numeric plan id from a live "plan" event's JSON payload.
export function planEventId(data: string): number | null {
  try {
    const id = Number((JSON.parse(data) as { id?: unknown } | null)?.id);
    return Number.isInteger(id) && id > 0 ? id : null;
  } catch {
    return null;
  }
}

// What a (re)connect refetches: whatever may have changed while the stream was away.
export const reconnectKeys: (string | number)[][] = [
  ["overview"], ["incidents"], ["incident"], ["timeline"], ["knowledge"], ["plan"], ["agent-notes"], ["agent-nights"], ["agent-proposals"],
  ["host"], ["check"], ["settling"], ["outages"], ["labels"],
];

// batchKeys collects the query keys of changes that come close together and hands all of them to
// flush once, after delay ms of quiet, or after maxWait ms from the first change if there is never
// a quiet moment (a flapping fleet). A later change must not drop an earlier one's keys.
export function batchKeys(flush: (keys: (string | number)[][]) => void, delay: number, maxWait = 1_000) {
  const pending = new Map<string, (string | number)[]>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let cap: ReturnType<typeof setTimeout> | undefined;
  const cancel = () => {
    clearTimeout(timer);
    clearTimeout(cap);
    cap = undefined;
    pending.clear();
  };
  const fire = () => {
    const out = [...pending.values()];
    cancel();
    flush(out);
  };
  return {
    add(keys: (string | number)[][]) {
      for (const k of keys) pending.set(JSON.stringify(k), k);
      clearTimeout(timer);
      timer = setTimeout(fire, delay);
      cap ??= setTimeout(fire, maxWait);
    },
    cancel,
  };
}

export function LiveProvider({ children, onBye }: Props) {
  const qc = useQueryClient();
  const [status, setStatus] = useState<LiveStatus>("connecting");

  useEffect(() => {
    let source: EventSource | null = null;
    let retry: ReturnType<typeof setTimeout> | undefined;
    let stopped = false;

    // A burst of changes (a node and its guests) refetches once.
    const batch = batchKeys((keys) => {
      for (const queryKey of keys) void qc.invalidateQueries({ queryKey });
    }, 300);
    const changed = batch.add;

    const open = () => {
      if (stopped) return;
      source = new EventSource(PREFIX + "/events", { withCredentials: true });
      source.onopen = () => {
        setStatus("live");
        changed(reconnectKeys); // what changed while away
      };
      source.onerror = () => {
        setStatus("offline");
        source?.close();
        clearTimeout(retry);
        retry = setTimeout(open, 5_000);
      };
      // A machine that leaves or comes back is a change of state: its window (GET /settling) with it.
      source.addEventListener("state", () => changed([["overview"], ["host"], ["check"], ["settling"], ["outages"]]));
      source.addEventListener("incident", () => changed([["overview"], ["incidents"], ["incident"], ["timeline"], ["host"]]));
      source.addEventListener("config", () => changed([["overview"], ["host"], ["check"]]));
      source.addEventListener("knowledge", () => changed([["knowledge"]]));
      source.addEventListener("plan", (ev) => {
        const id = planEventId((ev as MessageEvent<string>).data);
        changed([id !== null ? ["plan", id] : ["plan"], ["agent-proposals"]]);
      });
      source.addEventListener("study", () => changed([["agent-notes"], ["agent-nights"]]));
      source.addEventListener("bye", (ev) => {
        const reason = byeReason((ev as MessageEvent<string>).data);
        source?.close();
        setStatus("offline");
        if (reason === "slow" || reason === "shutdown") {
          clearTimeout(retry);
          retry = setTimeout(open, reason === "slow" ? 1_000 : 5_000);
        } else {
          onBye?.(reason);
        }
      });
    };
    open();
    return () => {
      stopped = true;
      clearTimeout(retry);
      batch.cancel();
      source?.close();
    };
  }, [qc, onBye]);

  return <LiveContext.Provider value={status}>{children}</LiveContext.Provider>;
}

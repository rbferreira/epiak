// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { restartCounterKey, restartKindOf, restartStateKey, restartingLine, settlingWords, stateKeyOf } from "./settlingModel";

describe("settlingWords", () => {
  const v = { settling: true, since: "2026-12-02T16:06:00Z", until: "2026-12-02T16:16:00Z", out: 4 };
  const now = Date.parse("2026-12-02T16:11:00Z");

  it("says when Epiak came back, until when it waits, and how many things are out", () => {
    expect(settlingWords(v, now, "pt-BR", "UTC")).toEqual({ since: "16:06", until: "16:16", count: 4 });
  });

  it("says nothing when not settling, or once the wait is over", () => {
    expect(settlingWords({ settling: false, out: 0 }, now, "en", "UTC")).toBeNull();
    expect(settlingWords(undefined, now, "en", "UTC")).toBeNull();
    expect(settlingWords(v, Date.parse("2026-12-02T16:16:00Z"), "en", "UTC")).toBeNull();
  });
});

describe("restartingLine", () => {
  const now = Date.parse("2026-12-02T10:25:00Z");
  const win = (host: string, kind: string, since: string, until: string) => ({ host, kind, since, until });
  const reboot = win("pve1", "reboot", "2026-12-02T10:21:00Z", "2026-12-02T10:31:00Z");
  const said = (restarting: ReturnType<typeof win>[]) => ({ settling: false, out: 0, restarting });

  it("says one machine that restarts, since when, and until when Epiak waits", () => {
    expect(restartingLine(said([reboot]), now, "en", "UTC")).toEqual({ key: "restarting.one", params: { host: "pve1", since: "10:21", until: "10:31" } });
  });

  it("says a machine turned off by a command in its own words", () => {
    for (const kind of ["poweroff", "halt", "unknown"]) {
      const w = win("pve1", kind, "2026-12-02T10:21:00Z", "2026-12-02T10:24:30Z");
      expect(restartingLine(said([w]), Date.parse("2026-12-02T10:22:00Z"), "pt-BR", "UTC")?.key).toBe("restarting.one_off");
    }
    expect(restartingLine(said([{ ...reboot, kind: "kexec" }]), now, "en", "UTC")?.key).toBe("restarting.one");
  });

  it("says several machines in one line, until the earliest end: the one time true for all of them", () => {
    const v = said([reboot, win("web1", "reboot", "2026-12-02T10:22:00Z", "2026-12-02T10:30:00Z"), win("db1", "kexec", "2026-12-02T10:23:00Z", "2026-12-02T10:33:00Z")]);
    expect(restartingLine(v, now, "en", "UTC")).toEqual({ key: "restarting.several", params: { n: 3, hosts: "pve1, web1 and db1", until: "10:30" } });
    expect(restartingLine(v, now, "pt-BR", "UTC")?.params.hosts).toBe("pve1, web1 e db1");
  });

  it("does not call machines that were turned off restarting", () => {
    const v = said([reboot, win("db1", "poweroff", "2026-12-02T10:23:00Z", "2026-12-02T10:26:00Z")]);
    expect(restartingLine(v, now, "en", "UTC")).toEqual({ key: "restarting.several_off", params: { n: 2, hosts: "pve1 and db1", until: "10:26" } });
  });

  it("leaves out a window past its end, and says nothing when there is none", () => {
    const ended = win("web1", "reboot", "2026-12-02T10:11:00Z", "2026-12-02T10:21:00Z");
    expect(restartingLine(said([ended, reboot]), now, "en", "UTC")?.key).toBe("restarting.one");
    expect(restartingLine(said([ended]), now, "en", "UTC")).toBeNull();
    expect(restartingLine({ settling: false, out: 0 }, now, "en", "UTC")).toBeNull();
    expect(restartingLine(undefined, now, "en", "UTC")).toBeNull();
  });
});

describe("the state of a restart", () => {
  it("names how the machine left, and says Restarting where the kind is not known", () => {
    expect(restartStateKey("reboot")).toBe("state.restarting");
    expect(restartStateKey("kexec")).toBe("state.restarting");
    expect(restartStateKey()).toBe("state.restarting");
    for (const k of ["poweroff", "halt", "unknown"]) expect(restartStateKey(k)).toBe("state.shut_down");
  });

  it("finds the kind of the window that covers a host", () => {
    const v = { settling: false, out: 0, restarting: [{ host: "pve1", kind: "poweroff", since: "a", until: "b" }] };
    expect(restartKindOf(v, "pve1")).toBe("poweroff");
    expect(restartKindOf(v, "web1")).toBeUndefined();
    expect(restartKindOf(undefined, "pve1")).toBeUndefined();
    expect(restartKindOf(v, undefined)).toBeUndefined();
  });
});

describe("the state of a row that is restarting", () => {
  it("is worded by the kind the row carries, and only a restarting state is", () => {
    expect(stateKeyOf("restarting", "poweroff")).toBe("state.shut_down");
    expect(stateKeyOf("restarting", "reboot")).toBe("state.restarting");
    expect(stateKeyOf("restarting")).toBe("state.restarting");
    expect(stateKeyOf("down", "poweroff")).toBe("state.down");
  });

  it("names the one counter by what is in it", () => {
    expect(restartCounterKey(["reboot", undefined])).toBe("counters.restarting");
    expect(restartCounterKey(["poweroff", "halt"])).toBe("counters.shut_down");
    expect(restartCounterKey(["reboot", "poweroff"])).toBe("counters.restarting_or_shut_down");
  });
});

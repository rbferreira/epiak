// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { checkupCount, linesToList, problem, same, validLabel, validTime, type HealthReportSettings } from "./healthreportModel";

const base: HealthReportSettings = {
  report: { enabled: false, period: "weekly", time: "08:00", weekday: 1, month_day: 1, channel: "", exclude_hosts: [], exclude_labels: [], include_checkup: true },
  checkup: { enabled: false, time: "08:00", channel: "" },
  version: 1,
};

describe("lists", () => {
  it("reads one entry per line, without blanks or repeats", () => {
    expect(linesToList(" lab \n\nlab\ndev\n")).toEqual(["lab", "dev"]);
  });
});

describe("validation", () => {
  it("accepts HH:MM only", () => {
    expect(validTime("07:30")).toBe(true);
    expect(validTime("7:30")).toBe(false);
    expect(validTime("24:00")).toBe(false);
  });
  it("needs a key in a label", () => {
    expect(validLabel("env=test")).toBe(true);
    expect(validLabel("env")).toBe(false);
    expect(validLabel("=x")).toBe(false);
  });
  it("names the first problem", () => {
    expect(problem(base)).toBeNull();
    expect(problem({ ...base, report: { ...base.report, time: "8" } })).toBe("report.time");
    expect(problem({ ...base, checkup: { ...base.checkup, time: "99:00" } })).toBe("checkup.time");
    expect(problem({ ...base, report: { ...base.report, month_day: 29 } })).toBe("report.month_day");
    expect(problem({ ...base, report: { ...base.report, month_day: null } })).toBe("report.month_day");
    expect(problem({ ...base, report: { ...base.report, exclude_labels: ["nokey"] } })).toBe("report.exclude_labels");
  });
  it("tells a change from the same settings", () => {
    expect(same(base, { ...base, version: 2 })).toBe(true);
    expect(same(base, { ...base, checkup: { ...base.checkup, enabled: true } })).toBe(false);
  });
});

describe("checkupCount", () => {
  it("adds every list", () => {
    expect(checkupCount(undefined)).toBe(0);
    expect(checkupCount({ disks: [{ host: "a", mount: "/", percent: 91 }], agents: [{ host: "a", version: "1" }] })).toBe(2);
  });
});

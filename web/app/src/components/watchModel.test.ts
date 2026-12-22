// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { body, formatValue, formErrors, formFor, formTarget, progress, timelineWhat, unitLabel, what, type Condition, type Watch } from "./watchModel";

const t = (key: string, o: Record<string, unknown> = {}) => key + " " + JSON.stringify(o);

const disk: Condition = { kind: "metric_below", target: "threshold:12/ab", target_name: "disk on nas1", value: 83, unit: "percent", minutes: 15, times: null, interval_s: null };
const web: Condition = { kind: "check_passes", target: "check:7", target_name: "web", value: null, unit: "", minutes: null, times: 30, interval_s: 30 };

function watching(c: Condition, more: Partial<Watch> = {}): Watch {
  return {
    ...c, id: 1, incident_id: 4, state: "watching", source: "rule", model: null, note: null, started_by: "ana", started_at: "2026-11-29T10:00:00Z",
    held_s: 0, passes: 0, needed_s: 900, last_data_at: null, fresh: true, ended_at: null, last_value: null, text: "", ...more,
  };
}

describe("unitLabel", () => {
  it("is the unit alone, and a ratio is shown in percent without losing a digit", () => {
    expect(unitLabel("ratio")).toBe("%");
    expect(unitLabel("percent")).toBe("%");
    expect(unitLabel("seconds")).toBe("s");
    expect(unitLabel("count")).toBe("");
    expect(unitLabel("MB/s")).toBe("MB/s");
  });
});

describe("formatValue", () => {
  it("writes the unit as the server does", () => {
    expect(formatValue(83, "percent")).toBe("83%");
    expect(formatValue(0.255, "ratio")).toBe("25.5%");
    expect(formatValue(0.25, "seconds")).toBe("250 ms");
    expect(formatValue(1.5 * 1024 ** 3, "bytes")).toBe("1.5 GiB");
    expect(formatValue(null, "percent")).toBe("");
  });
});

describe("what and progress", () => {
  it("says the condition and how far it got", () => {
    expect(what(t, disk)).toBe('watch.what_below {"name":"disk on nas1","value":"83%"}');
    expect(what(t, web)).toBe('watch.what_check {"name":"web","times":30}');
    expect(progress(watching(disk, { held_s: 9 * 60 + 40 }))).toEqual({ done: 9, of: 15, unit: "min" });
    expect(progress(watching(web, { passes: 40 }))).toEqual({ done: 30, of: 30, unit: "passes" });
  });
  it("says a watch event of the timeline from its detail", () => {
    expect(timelineWhat(t, { kind: "metric_above", name: "free", value: 10, unit: "percent", minutes: 20 })).toBe(
      'watch.for_minutes {"what":"watch.what_above {\\"name\\":\\"free\\",\\"value\\":\\"10%\\"}","minutes":20}',
    );
  });
  it("takes the server's clause, worded in the reader's language, over composing one", () => {
    const clause = "a memória livre do host web1 ficar acima de 7%";
    expect(what(t, { ...disk, clause })).toBe(clause);
    expect(timelineWhat(t, { kind: "metric_above", name: "Free memory", value: 7, unit: "percent", minutes: 15, clause })).toBe(
      `watch.for_minutes {"what":"${clause}","minutes":15}`,
    );
  });
});

describe("the form", () => {
  it("starts from the current watch of the same target, else from the rule", () => {
    expect(formFor(disk, watching(disk, { value: 80, minutes: 30, note: "cleared snapshots" }))).toEqual({
      target: disk.target, value: "80", minutes: "30", times: "", note: "cleared snapshots",
    });
    expect(formFor(web, null)).toEqual({ target: web.target, value: "", minutes: "", times: "30", note: "" });
  });
  it("refuses what the server would", () => {
    expect(formErrors({ target: disk.target, value: "x", minutes: "3", times: "", note: "" }, disk)).toEqual({
      value: "watch.form.value_error", minutes: "watch.form.minutes_error",
    });
    // 3 passes of 30 s are 90 s: under five minutes.
    expect(formErrors({ target: web.target, value: "", minutes: "", times: "3", note: "" }, web)).toEqual({ times: "watch.form.times_error" });
    expect(formErrors({ target: web.target, value: "", minutes: "", times: "10", note: "x".repeat(501) }, web)).toEqual({ note: "watch.form.note_error" });
    expect(formErrors({ target: disk.target, value: "80", minutes: "15", times: "", note: "" }, disk)).toEqual({});
  });
  it("sends only what the kind takes", () => {
    expect(body({ target: disk.target, value: "80", minutes: "15", times: "9", note: " did it " }, disk)).toEqual({
      target: disk.target, value: 80, minutes: 15, note: "did it",
    });
    expect(body({ target: web.target, value: "1", minutes: "1", times: "12", note: "" }, web)).toEqual({ target: web.target, times: 12, note: "" });
  });
});

// Review of spec 090, finding 9: a form whose target went away counts as closed.
describe("formTarget", () => {
  it("is the open form's target, and null once it went away", () => {
    const f = formFor(disk, null);
    expect(formTarget(f, [disk])).toBe(disk);
    expect(formTarget(f, [])).toBeNull();
    expect(formTarget(null, [disk])).toBeNull();
  });
});

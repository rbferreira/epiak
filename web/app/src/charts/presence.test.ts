// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { cellStarts, hours, jitterQuery, presenceHours, presenceStep, pingSelector, quote, rttQuery, stripQuery, stripWindow, summarize } from "./presence";

describe("quote", () => {
  it("writes a host name as a PromQL string, escaping quotes and backslashes", () => {
    expect(quote("ops-dashboard")).toBe('"ops-dashboard"');
    expect(quote('a"b\\c')).toBe('"a\\"b\\\\c"');
  });
});

describe("queries", () => {
  it("selects the host's ping checks only", () => {
    expect(pingSelector("nas")).toBe('{host="nas",type="ping"}');
  });

  it("reads the share of answered probes per hour, over the hour's window", () => {
    expect(stripQuery("nas")).toEqual([{ expr: 'avg(avg_over_time(epiak_check_up{host="nas",type="ping"}[$window]))' }]);
  });

  it("draws round-trip time from answered probes only", () => {
    const [q] = rttQuery("nas");
    expect(q?.expr).toContain("epiak_check_latency_seconds{host=\"nas\",type=\"ping\"}");
    expect(q?.expr).toContain("and on(check, host, type)");
    expect(q?.expr).toContain("epiak_check_up{host=\"nas\",type=\"ping\"} == 1");
    expect(q?.label).toBe("presence.series.rtt");
  });

  it("draws jitter as the standard deviation over the window", () => {
    expect(jitterQuery("nas")).toEqual([
      { expr: 'stddev_over_time(epiak_check_latency_seconds{host="nas",type="ping"}[$window])', label: "presence.series.jitter" },
    ]);
  });
});

describe("stripWindow", () => {
  it("reads each hour at its end, the last one being the current hour, over 168 hours", () => {
    const now = 1_800_000_000 + 1234; // not on the hour
    const { start, end } = stripWindow(now);
    expect(end % presenceStep).toBe(0);
    expect(end).toBeGreaterThan(now);
    expect(end - presenceStep).toBeLessThanOrEqual(now);
    expect((end - start) / presenceStep + 1).toBe(presenceHours);
    expect(presenceHours).toBe(168);
  });

  it("labels each cell with the start of the hour it covers", () => {
    const { start, end } = stripWindow(1_800_000_000 + 1234);
    const cells = cellStarts([start, end]);
    expect(cells[1]).toBe(Math.floor((1_800_000_000 + 1234) / presenceStep) * presenceStep);
    expect(cells[0]).toBe(start - presenceStep);
  });
});

describe("hours", () => {
  const x = [0, 3600, 7200, 10800, 14400, 18000, 21600];
  const states = (values: (number | null)[]) => hours(x, values).map((h) => h.state);

  it("is online at half an answer or more, gone below it, and no data when there is no value", () => {
    expect(states([1, 0.5, 0.49, 0, null, Number.NaN, 0.9])).toEqual(["online", "online", "gone", "gone", "none", "none", "online"]);
  });

  it("marks an online hour that follows a gone one as a return", () => {
    const got = hours(x, [1, 0, 0, 1, 1, 0, 1]).map((h) => h.returned);
    expect(got).toEqual([false, false, false, true, false, false, true]);
  });

  it("counts a return across a gap of no data, since the last known hour was gone", () => {
    const got = hours(x, [0, null, null, 1, 1, 1, 1]).map((h) => h.returned);
    expect(got).toEqual([false, false, false, true, false, false, false]);
  });

  it("does not count the first online hour of a strip with nothing before it as a return", () => {
    expect(hours(x, [null, 1, 1, 1, 1, 1, 1])[1]?.returned).toBe(false);
  });
});

describe("summarize", () => {
  it("counts online, gone, no-data hours and returns", () => {
    const hs = hours([0, 3600, 7200, 10800, 14400], [1, 0, null, 1, 0.2]);
    expect(summarize(hs)).toEqual({ online: 2, gone: 2, none: 1, returns: 1 });
  });
});

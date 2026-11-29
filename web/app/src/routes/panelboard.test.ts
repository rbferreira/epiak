// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { asInput } from "./MyCharts";
import { readings } from "./PanelBoard";

const name = (k: string) => "<" + k + ">";

describe("readings", () => {
  it("names a series by its catalog label, else by what tells the series apart", () => {
    const out = readings(
      [
        { label: "chart.series.used", samples: [{ metric: {}, value: 0.4 }] },
        {
          samples: [
            { metric: { mountpoint: "/" }, value: 51 },
            { metric: { mountpoint: "/data" }, value: 80 },
          ],
        },
      ],
      name,
    );
    expect(out).toEqual([
      { label: "<chart.series.used>", value: 0.4 },
      { label: "/", value: 51 },
      { label: "/data", value: 80 },
    ]);
  });

  it("shows at most four, in order", () => {
    const samples = [1, 2, 3, 4, 5, 6].map((v) => ({ metric: { cpu: String(v) }, value: v }));
    expect(readings([{ samples }], name).map((r) => r.value)).toEqual([1, 2, 3, 4]);
  });

  it("is empty when nothing answered", () => {
    expect(readings([{ samples: [] }], name)).toEqual([]);
  });
});

describe("asInput", () => {
  it("keeps a definition and drops the user's bookkeeping", () => {
    expect(asInput({ id: 3, version: 2, title: "CPU", kind: "host", host: "web1", chart: "cpu", period: "6h" })).toEqual({
      title: "CPU",
      kind: "host",
      host: "web1",
      chart: "cpu",
      period: "6h",
    });
    expect(asInput({ id: 4, version: 1, title: "load", kind: "query", expr: "node_load1", period: "1h" })).toEqual({
      title: "load",
      kind: "query",
      expr: "node_load1",
      unit: "none",
      period: "1h",
    });
  });
  it("is null for an incomplete one", () => {
    expect(asInput({ id: 5, version: 1, title: "x", kind: "host", period: "1h" })).toBeNull();
  });
});

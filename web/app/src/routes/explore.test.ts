// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { context } from "./Explore";
import { moved } from "./MyCharts";

describe("context", () => {
  it("suggests metric names at the start", () => {
    expect(context("node_lo")).toMatchObject({ kind: "metric", prefix: "node_lo" });
    expect(context("rate(node_cpu")).toMatchObject({ kind: "metric", prefix: "node_cpu" });
  });
  it("suggests label names inside braces", () => {
    expect(context("node_load1{ho")).toMatchObject({ kind: "label", prefix: "ho", metric: "node_load1" });
    expect(context('node_load1{host="a",')).toMatchObject({ kind: "label", prefix: "" });
  });
  it("suggests label values after the operator", () => {
    expect(context('node_load1{host="we')).toMatchObject({ kind: "value", prefix: "we", label: "host", metric: "node_load1" });
    expect(context('up{job=~"no')).toMatchObject({ kind: "value", prefix: "no", label: "job" });
  });
});

describe("moved", () => {
  it("moves one id to a new place", () => {
    expect(moved([1, 2, 3, 4], 3, 0)).toEqual([4, 1, 2, 3]);
    expect(moved([1, 2, 3], 0, 2)).toEqual([2, 3, 1]);
  });
});

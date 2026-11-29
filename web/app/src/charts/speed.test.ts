// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { speedQueries } from "./speed";

describe("speedQueries", () => {
  it("draws download and upload in Mbit/s, held for the interval and one timeout", () => {
    expect(speedQueries({ name: "isp1", host: "internet", interval_s: 21600, timeout_s: 40 })).toEqual([
      { expr: 'last_over_time(epiak_check_download_bits_per_second{check="isp1",host="internet"}[21640s]) / 1e6', label: "check.download_series" },
      { expr: 'last_over_time(epiak_check_upload_bits_per_second{check="isp1",host="internet"}[21640s]) / 1e6', label: "check.upload_series" },
    ]);
  });

  it("selects a check with no host, and escapes its name", () => {
    expect(speedQueries({ name: 'a"b\\c', interval_s: 600 })[0]?.expr).toContain('{check="a\\"b\\\\c",host=""}[600s]');
  });
});

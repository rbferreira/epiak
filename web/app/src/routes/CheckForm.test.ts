// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { checkTypes, defaultsFor, switchType, toDraft } from "./CheckForm";

describe("check form", () => {
  it("fills in the API's defaults for each type", () => {
    const http = defaultsFor("http", "web1");
    expect(http.params).toMatchObject({ method: "GET", expected_status: "200-299", content_match: "contains", follow_redirects: true });
    expect(http).toMatchObject({ host: "web1", interval_s: 30, timeout_s: 10, confirm_s: 60, recover_s: 0, severity: "high", enabled: true });
    expect(defaultsFor("tls").params).toEqual({ port: 443, notice_days: 30, alert_days: 7 });
    expect(defaultsFor("dns").params.record_type).toBe("A");
    expect(checkTypes).toEqual(["ping", "tcp", "dns", "http", "tls", "speed"]);
  });

  it("gives a speed check its own server, threshold and timing (spec 075)", () => {
    const d = defaultsFor("speed");
    expect(d.params).toEqual({ url: "https://speed.cloudflare.com", min_percent: 70 });
    expect(d).toMatchObject({ interval_s: 21600, timeout_s: 40 });
  });

  it("moves timing to the new type's defaults only when it was not changed", () => {
    expect(switchType(defaultsFor("ping"), "speed")).toMatchObject({ type: "speed", interval_s: 21600, timeout_s: 40 });
    expect(switchType(defaultsFor("speed"), "ping")).toMatchObject({ interval_s: 30, timeout_s: 10 });
    const chosen = { ...defaultsFor("ping"), interval_s: 900, timeout_s: 20 };
    expect(switchType(chosen, "speed")).toMatchObject({ interval_s: 900, timeout_s: 20 });
  });

  it("keeps a chosen name and the timing when the type changes, and takes the new type's fields", () => {
    const d = { ...defaultsFor("ping", "web1"), name: "gateway", interval_s: 60 };
    const tcp = switchType(d, "tcp");
    expect(tcp).toMatchObject({ type: "tcp", name: "gateway", interval_s: 60, params: { port: 443 } });
    expect(switchType(defaultsFor("ping"), "dns").name).toBe("dns"); // a default name follows the type
  });

  it("keeps only what the form edits from the API's answer", () => {
    const api = { ...defaultsFor("http", "web1"), id: 7, version: 3, state: "up", latency_ms: 12, last_error: "" };
    const d = toDraft(api);
    expect(d).not.toHaveProperty("state");
    expect(d).toMatchObject({ id: 7, version: 3, type: "http" });
  });
});

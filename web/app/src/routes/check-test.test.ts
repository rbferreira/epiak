// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { canTest, checkBody, foundLine, foundText, shownTest, testBody, testLine, testScope, type TestOutcome, type TestResult } from "./check-test";
import { defaultsFor, type CheckDraft } from "./CheckForm";

const site = (): CheckDraft => ({
  ...defaultsFor("http", "web1"),
  name: " site ",
  params: { url: "https://web1.example.com/health", json_path: "status", json_op: "exists", json_value: "left over" },
});

const up: TestResult = { state: "up", latency_ms: 42.4, reason: null, detail: { json_found: "ok" } };
const down: TestResult = {
  state: "down",
  latency_ms: 3,
  reason: { code: "http_json_equals", params: ["status", "ok", "degraded"] },
  detail: { reason_text: "status is degraded, expected ok", json_found: "degraded" },
};

describe("the body of a test", () => {
  it("sends the form as saving sends it, cleaned as saving cleans it", () => {
    const d = site();
    // Against a fixed expectation, not against the function it calls: a field dropped from the
    // save's body must fail here.
    expect(testBody(d)).toEqual({
      name: "site",
      type: "http",
      host: "web1",
      params: { url: "https://web1.example.com/health", json_path: "status", json_op: "exists" },
      interval_s: 30,
      timeout_s: 10,
      confirm_s: 60,
      recover_s: 0,
      severity: "high",
      flapping: true,
      micro_outages: true,
      reminders: true,
      enabled: true,
      depends_on: [],
      vantages: ["server"], // spec 092: where it runs from, as saving sends it
      vantage_rule: "all",
    });
    expect(testBody(d)).toEqual(checkBody(d, true));
    expect(testBody(d)).toMatchObject({ name: "site", type: "http", host: "web1", interval_s: 30, timeout_s: 10 });
    expect((testBody(d).params as Record<string, unknown>).json_value).toBeUndefined(); // exists takes no value
    expect(testBody(d).id).toBeUndefined();
    expect(testBody(d).secret).toBeUndefined();
  });

  it("names the check being edited, and leaves its host to the server", () => {
    const d = { ...site(), id: 7, version: 3, has_secret: true };
    expect(testBody(d)).toMatchObject({ id: 7, name: "site" });
    expect(testBody(d).host).toBeUndefined();
    expect(testBody({ ...d, secret: "tok" }).secret).toBe("tok");
  });
});

describe("when Test may be pressed", () => {
  it("needs a name and no refused field", () => {
    expect(canTest(site(), {})).toBe(true);
    expect(canTest({ ...site(), name: "  " }, {})).toBe(false);
    expect(canTest(site(), { "params.url": "not a URL" })).toBe(false);
  });

  it("refuses a JSON expectation the editor already marks", () => {
    const d = site();
    expect(canTest({ ...d, params: { ...d.params, json_path: "a..b" } }, {})).toBe(false);
    expect(canTest({ ...d, params: { ...d.params, json_op: "greater_than", json_value: "many" } }, {})).toBe(false);
    expect(canTest({ ...defaultsFor("ping", "web1"), params: { address: "192.0.2.10" } }, {})).toBe(true);
  });
});

describe("the result line", () => {
  it("says up with the milliseconds rounded", () => {
    expect(testLine(up)).toEqual({ key: "checkform.test_up", params: { ms: 42 } });
  });

  it("says down with the reason in the words the server sent", () => {
    expect(testLine(down)).toEqual({ key: "checkform.test_down", params: { reason: "status is degraded, expected ok" } });
    expect(testLine({ ...down, detail: {} })).toEqual({ key: "checkform.test_down", params: { reason: "http_json_equals" } });
  });
});

describe("the result belongs to the form that was tested", () => {
  it("clears when a field changes", () => {
    const d = site();
    const o: TestOutcome = { draft: JSON.stringify(d), result: up };
    expect(shownTest(o, d)).toBe(o);
    expect(shownTest(o, { ...d, name: "other" })).toBeNull();
    expect(shownTest(o, { ...d, params: { ...d.params, url: "https://other.example.com/" } })).toBeNull();
    expect(shownTest(null, d)).toBeNull();
  });
});

describe("the value found", () => {
  const found = (v: string | undefined): TestResult => ({ ...up, detail: v === undefined ? {} : { json_found: v } });

  it("says nothing when the path found nothing, and says an empty text is a value", () => {
    expect(foundLine(found(undefined))).toBeNull();
    expect(foundLine(found(""))).toEqual({ key: "checkform.test_found_empty", params: {} });
    expect(foundLine(found("degraded"))).toEqual({ key: "checkform.test_found", params: { value: "degraded" } });
  });

  it("cuts at 100 characters, counting characters and not code units", () => {
    expect(foundText("a".repeat(100))).toBe("a".repeat(100));
    expect(foundText("a".repeat(100) + "…")).toBe("a".repeat(100) + "…"); // what the server sends
    expect(foundText("a".repeat(500))).toBe("a".repeat(100) + "…");
    expect(Array.from(foundText("😀".repeat(300)))).toHaveLength(101);
  });

  it("writes out what cannot be seen, and leaves markup alone for React to escape", () => {
    expect(foundText("a\nb\tc\r")).toBe("a\\nb\\tc\\r");
    const BS = String.fromCharCode(92);
    expect(foundText(String.fromCharCode(0x78, 0, 0x79, 0x202e, 0x7a, 0x200b))).toBe("x" + BS + "u0000y" + BS + "u202ez" + BS + "u200b");
    expect(foundText("<img src=x onerror=alert(1)>")).toBe("<img src=x onerror=alert(1)>");
  });

  it("is never tested for a speed check", () => {
    expect(canTest({ ...defaultsFor("speed", "web1"), name: "speed" }, {})).toBe(false);
  });
});

describe("a late answer", () => {
  it("is not shown for a form that changed while the test ran", () => {
    const d = site();
    const o: TestOutcome = { draft: JSON.stringify(d), result: up }; // the answer that arrives late
    const edited = { ...d, params: { ...d.params, url: "https://web1.example.com/other" } };
    expect(shownTest(o, edited)).toBeNull();
    expect(shownTest({ draft: JSON.stringify(d), error: "no" }, edited)).toBeNull();
    expect(shownTest(o, d)).toBe(o); // changed back: it is the form that was tested again
  });
});

describe("what a test runs from (spec 092)", () => {
  it("says nothing for a check that runs from the server alone", () => {
    expect(testScope(site())).toBeNull();
  });
  it("says the test is the server's when agents run the check too", () => {
    expect(testScope({ ...site(), vantages: ["server", "agent:edge"] })).toBe("checkform.test_scope_server_too");
  });
  it("warns when the check does not run from the server at all", () => {
    expect(testScope({ ...site(), vantages: ["agent:edge"] })).toBe("checkform.test_scope_server_not");
  });
});

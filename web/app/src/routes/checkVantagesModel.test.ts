// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import {
  beatsOf,
  latencyQuery,
  combinedOf,
  needs,
  policyWords,
  problemsOf,
  rowsFor,
  scopeProblem,
  seriesFor,
  serverOnly,
  setVantage,
  sortAgents,
  stripQuery,
  stripWindow,
  targetOf,
  type ProbePolicy,
  type VantageAgent,
  type VantageDraft,
  type VantageStatus,
} from "./checkVantagesModel";

const policy: ProbePolicy = {
  state: "on",
  path: "/etc/epiak/vantage.yaml",
  targets: ["192.0.2.0/24", "db.example.test"],
  ports: [80, 443, 5432],
  kinds: ["ping", "tcp", "http"],
  allow: {},
  runs_per_minute: 30,
};
const edge: VantageAgent = { host: "edge", connected: true, eligible: true, policy };
const tcp = (address: string, port = 5432): VantageDraft => ({ type: "tcp", params: { address, port } });

describe("choosing the places", () => {
  it("keeps the server first and the agents by name, so an unchanged form is not dirty", () => {
    expect(setVantage(["server"], "agent:web1", true)).toEqual(["server", "agent:web1"]);
    expect(setVantage(["server", "agent:web1"], "agent:db1", true)).toEqual(["server", "agent:db1", "agent:web1"]);
    expect(setVantage(["server", "agent:web1"], "server", false)).toEqual(["agent:web1"]);
    expect(setVantage(["agent:web1"], "server", true)).toEqual(["server", "agent:web1"]);
  });

  it("reads a check with no other place as the server alone", () => {
    expect(serverOnly(undefined)).toBe(true);
    expect(serverOnly(["server"])).toBe(true);
    expect(serverOnly(["server", "agent:edge"])).toBe(false);
    expect(serverOnly(["agent:edge"])).toBe(false);
  });

  it("lists the agents that can be chosen first", () => {
    const off: VantageAgent = { host: "a-off", connected: true, eligible: false, reason: "off" };
    expect(sortAgents([off, { ...edge, host: "z" }, edge]).map((a) => a.host)).toEqual(["edge", "z", "a-off"]);
  });
});

describe("what a check needs of an agent", () => {
  it("needs nothing for a plain check", () => {
    expect(needs({ type: "http", params: { url: "https://example.test/", method: "GET" } })).toEqual({ secret: false, request: false, content: false });
    expect(needs(tcp("192.0.2.10"))).toEqual({ secret: false, request: false, content: false });
  });
  it("notices a secret, a request and a content expectation", () => {
    const d: VantageDraft = { type: "http", params: { url: "https://example.test/", method: "POST", auth_kind: "bearer", expected_content: "ok" } };
    expect(needs(d)).toEqual({ secret: true, request: true, content: true });
    expect(needs({ type: "http", params: { method: "GET", headers: { "X-Key": "1" } } }).request).toBe(true);
    expect(needs({ type: "http", params: { method: "HEAD" } }).request).toBe(false);
  });
});

describe("the target", () => {
  it("is read from the type's own fields", () => {
    expect(targetOf(tcp("192.0.2.10", 5432))).toEqual({ host: "192.0.2.10", port: 5432 });
    expect(targetOf({ type: "ping", params: { address: "192.0.2.10" } })).toEqual({ host: "192.0.2.10", port: 0 });
    expect(targetOf({ type: "http", params: { url: "https://example.test/health" } })).toEqual({ host: "example.test", port: 443 });
    expect(targetOf({ type: "http", params: { url: "http://example.test:8080/" } })).toEqual({ host: "example.test", port: 8080 });
    expect(targetOf({ type: "dns", params: { server: "192.0.2.53" } })).toEqual({ host: "192.0.2.53", port: 53 });
    expect(targetOf({ type: "dns", params: { server: "192.0.2.53:5353" } })).toEqual({ host: "192.0.2.53", port: 5353 });
    expect(targetOf({ type: "dns", params: { server: "[2001:db8::53]:53" } })).toEqual({ host: "2001:db8::53", port: 53 });
  });
  it("is unknown when the form cannot tell", () => {
    expect(targetOf({ type: "ping", params: {} }).host).toBe("");
    expect(targetOf({ type: "dns", params: {} }).host).toBe("");
    expect(targetOf({ type: "http", params: { url: "https://" } }).host).toBe("");
  });
});

describe("scope", () => {
  it("accepts an address in a listed range and refuses one outside", () => {
    expect(scopeProblem(policy, "192.0.2.10", 5432)).toBeNull();
    expect(scopeProblem(policy, "198.51.100.7", 5432)).toBe("vantage_outside_scope");
  });
  it("refuses a port that is not listed, and accepts any port when none is", () => {
    expect(scopeProblem(policy, "192.0.2.10", 22)).toBe("vantage_port_not_allowed");
    expect(scopeProblem({ ...policy, ports: [] }, "192.0.2.10", 22)).toBeNull();
    expect(scopeProblem(policy, "192.0.2.10", 0)).toBeNull(); // ping has no port
  });
  it("takes a name that is listed, and warns about one that is not", () => {
    expect(scopeProblem(policy, "DB.example.test", 5432)).toBeNull();
    expect(scopeProblem(policy, "other.example.test", 443)).toBe("vantage_name_unlisted");
    expect(scopeProblem({ ...policy, targets: ["db.example.test"] }, "other.example.test", 443)).toBe("vantage_outside_scope");
  });
  it("never reaches its own addresses unless the file says so", () => {
    const wide = { ...policy, targets: ["0.0.0.0/0"], ports: [] };
    expect(scopeProblem(wide, "127.0.0.1", 80)).toBe("vantage_outside_scope");
    expect(scopeProblem({ ...wide, allow: { loopback: true } }, "127.0.0.1", 80)).toBeNull();
    expect(scopeProblem(wide, "169.254.169.254", 80)).toBe("vantage_outside_scope");
    expect(scopeProblem({ ...wide, allow: { link_local: true } }, "169.254.169.254", 80)).toBe("vantage_outside_scope");
    expect(scopeProblem({ ...wide, allow: { link_local: true, metadata: true } }, "169.254.169.254", 80)).toBeNull();
    expect(scopeProblem(wide, "0.0.0.0", 80)).toBe("vantage_outside_scope");
  });
  it("leaves IPv6 to the server", () => {
    expect(scopeProblem(policy, "2001:db8::1", 443)).toBeNull();
  });
});

describe("problems of a chosen agent", () => {
  it("has none when the check fits", () => {
    expect(problemsOf(edge, tcp("192.0.2.10"))).toEqual([]);
  });
  it("blocks an agent that allows nothing, with its reason", () => {
    expect(problemsOf({ host: "x", connected: true, eligible: false, reason: "ignored" }, tcp("192.0.2.10"))).toEqual([{ code: "ignored", blocks: true }]);
    expect(problemsOf({ host: "x", connected: false, eligible: false, reason: "agent_too_old" }, tcp("192.0.2.10"))).toEqual([{ code: "agent_too_old", blocks: true }]);
    expect(problemsOf(undefined, tcp("192.0.2.10"))).toEqual([{ code: "off", blocks: true }]);
  });
  it("blocks a kind, a secret, a request and a content check the file does not allow", () => {
    expect(problemsOf(edge, { type: "dns", params: { server: "192.0.2.53" } }).map((p) => p.code)).toContain("kind");
    const http: VantageDraft = {
      type: "http",
      params: { url: "https://db.example.test/", method: "POST", auth_kind: "basic", expected_content: "ok" },
    };
    const codes = problemsOf(edge, http).filter((p) => p.blocks).map((p) => p.code);
    expect(codes).toEqual(["secret", "request", "content"]);
    const allowed = { ...edge, policy: { ...policy, allow: { secrets: true, requests: true, content: true } } };
    expect(problemsOf(allowed, http)).toEqual([]);
  });
  it("only warns when the target is outside the scope: a name resolves on the agent", () => {
    expect(problemsOf(edge, tcp("198.51.100.7"))).toEqual([{ code: "vantage_outside_scope", blocks: false }]);
    expect(problemsOf(edge, tcp("192.0.2.10", 22))).toEqual([{ code: "vantage_port_not_allowed", blocks: false }]);
  });
  it("uses the server's warnings when the form cannot read the target (the host's own address)", () => {
    const w = [{ vantage: "agent:edge", code: "vantage_outside_scope" as const }, { vantage: "agent:other", code: "vantage_outside_scope" as const }];
    expect(problemsOf(edge, { type: "ping", params: {} }, w)).toEqual([{ code: "vantage_outside_scope", blocks: false }]);
    expect(problemsOf(edge, tcp("192.0.2.10"), w)).toEqual([]); // the form knows better
  });
});

describe("what a host allows, in words", () => {
  it("is null for a host that allows nothing", () => {
    expect(policyWords(undefined)).toBeNull();
    expect(policyWords({ state: "off" })).toBeNull();
    expect(policyWords({ state: "ignored", reason: "x" })).toBeNull();
  });
  it("lists kinds, targets, ports and the switches", () => {
    expect(policyWords(policy)).toMatchObject({
      kinds: ["ping", "tcp", "http"],
      targets: ["192.0.2.0/24", "db.example.test"],
      ports: [80, 443, 5432],
      secrets: false,
      requests: false,
      content: false,
      loopback: false,
      runsPerMinute: 30,
    });
    expect(policyWords({ ...policy, allow: { metadata: true, secrets: true } })).toMatchObject({ loopback: true, secrets: true });
  });
});

describe("the rule, in numbers", () => {
  const st = (vantage: string, state: VantageStatus["state"]): VantageStatus => ({ vantage, state, last_result_at: null, latency_ms: null, last_error: "" });
  it("counts the failing of those that know, and the unknown apart", () => {
    expect(combinedOf("all", [st("server", "down"), st("agent:a", "up"), st("agent:b", "unknown")])).toEqual({ rule: "all", down: 1, known: 2, unknown: 1 });
    expect(combinedOf("any", [st("server", "up")])).toEqual({ rule: "any", down: 0, known: 1, unknown: 0 });
    expect(combinedOf(undefined, [])).toEqual({ rule: "all", down: 0, known: 0, unknown: 0 });
  });
  it("lists every vantage of the check, the server first, one that has not run yet as unknown", () => {
    const rows = rowsFor(["server", "agent:b", "agent:a"], [st("agent:a", "down")]);
    expect(rows.map((r) => [r.vantage, r.state])).toEqual([["server", "unknown"], ["agent:a", "down"], ["agent:b", "unknown"]]);
    expect(rowsFor(undefined, [st("server", "up")]).map((r) => r.vantage)).toEqual(["server"]);
  });
});

describe("the strip", () => {
  it("evaluates a stretch for each bar of a check's strip, ending after now", () => {
    const w = stripWindow(1_000_000, 86400);
    expect(w.step).toBe(2880);
    expect((w.end - w.start) / w.step).toBe(29);
    expect(w.end).toBeGreaterThan(1_000_000);
    expect(stripWindow(1_000_000, 3600).step).toBe(120); // never finer than a minute
  });
  it("asks for every vantage of the check in one query, named by the series", () => {
    const expr = stripQuery('web "1"', "edge")[0]?.expr ?? "";
    expect(expr).toContain('epiak_check_vantage_up{check="web \\"1\\"",host="edge"}');
    expect(expr).toContain("sum by (host)");
  });
  it("reads a stretch that passed every run as up, one with a failure as down, and draws none for no run", () => {
    expect(beatsOf([10, 20, 30, 40], [1, 0.5, 0, null], [0.012, null, 0.5, null])).toEqual({ at: [10, 20, 30], state: "udd", ms: [12, 0, 500] });
    expect(beatsOf([10], undefined, undefined)).toEqual({ at: [], state: "", ms: [] });
  });
  it("asks for the response time of every vantage in one query", () => {
    expect(latencyQuery("web", "edge")[0]?.expr).toContain('epiak_check_vantage_latency_seconds{check="web",host="edge"}');
  });
  it("finds the series of a vantage, the server's by its own name", () => {
    const series = [{ label: "server", values: [1] }, { label: "edge", values: [0] }];
    expect(seriesFor(series, "server")).toEqual([1]);
    expect(seriesFor(series, "agent:edge")).toEqual([0]);
    expect(seriesFor(series, "agent:none")).toBeUndefined();
  });
});

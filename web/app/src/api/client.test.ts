// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import i18next from "i18next";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { pickLanguage } from "../i18n";
import { ApiError, get, onReauthRequired, onUnauthorized, post, safeNext } from "./client";
import { queryInstant } from "../charts/query";

describe("safeNext", () => {
  it("keeps a path of this site", () => {
    expect(safeNext("/incidents/42")).toBe("/incidents/42");
    expect(safeNext("/hosts/web1?period=7d#cpu")).toBe("/hosts/web1?period=7d#cpu");
  });
  it("refuses anything that could leave the site", () => {
    for (const bad of ["//evil.example/x", "https://evil.example", "/\\evil.example", "javascript:alert(1)", "", null, undefined]) {
      expect(safeNext(bad)).toBe("/");
    }
  });
});

describe("pickLanguage", () => {
  it("prefers the user's language", () => {
    expect(pickLanguage("pt-BR", ["en-US"])).toBe("pt-BR");
  });
  it("falls back to the browser's, by prefix", () => {
    expect(pickLanguage(undefined, ["pt-PT", "en"])).toBe("pt-BR");
    expect(pickLanguage(undefined, ["en-GB"])).toBe("en");
  });
  it("uses English for any other language", () => {
    expect(pickLanguage(undefined, ["de-DE", "fr"])).toBe("en");
  });
});

describe("re-authentication (spec 089)", () => {
  afterEach(() => {
    onReauthRequired(null);
    vi.unstubAllGlobals();
  });
  const answers = (...list: [number, unknown][]) => {
    const calls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init: RequestInit) => {
        calls.push(`${init.method} ${url} ${init.body ?? ""}`);
        const [status, body] = list.shift() ?? [500, {}];
        return new Response(JSON.stringify(body), { status });
      }),
    );
    return calls;
  };
  it("asks, then sends the same request again once the window is open", async () => {
    const calls = answers([403, { code: "reauth_required", message: "Confirm" }], [201, { id: 1 }]);
    const ask = vi.fn(async () => true);
    onReauthRequired(ask);
    await expect(post("/tokens", { name: "ci" })).resolves.toEqual({ id: 1 });
    expect(ask).toHaveBeenCalledTimes(1);
    expect(calls).toEqual(['POST /api/v1/tokens {"name":"ci"}', 'POST /api/v1/tokens {"name":"ci"}']);
  });
  it("leaves the action undone when the person cancels, and never loops", async () => {
    answers([403, { code: "reauth_required", message: "Confirm" }]);
    onReauthRequired(async () => false);
    await expect(post("/tokens", {})).rejects.toBeInstanceOf(ApiError);
    const calls = answers([403, { code: "reauth_required" }], [403, { code: "reauth_required" }]);
    onReauthRequired(async () => true);
    await expect(post("/tokens", {})).rejects.toMatchObject({ code: "reauth_required" });
    expect(calls).toHaveLength(2);
  });
});

describe("an answer that is not the API's", () => {
  beforeAll(async () => {
    await i18next.init({
      lng: "en",
      resources: { en: { translation: { "common.server_error": "The server answered with an error ({{status}}).", "common.bad_response": "unreadable", "common.network_error": "unreachable" } } },
      keySeparator: false,
      nsSeparator: false,
      interpolation: { escapeValue: false },
    });
  });
  afterEach(() => {
    onUnauthorized(null);
    vi.unstubAllGlobals();
  });
  const answer = (body: string, status: number, statusText = "") => vi.stubGlobal("fetch", vi.fn(async () => new Response(body, { status, statusText })));

  it("is an error when a page answers 200, not a screen handed nothing", async () => {
    answer("<html>sign in to the wifi</html>", 200);
    await expect(get("/overview")).rejects.toMatchObject({ code: "bad_response", status: 200 });
  });
  it("never has an empty message, whatever the proxy sent", async () => {
    answer("<h1>502 Bad Gateway</h1>", 502);
    const e = await get("/overview").catch((x: unknown) => x);
    expect(e).toBeInstanceOf(ApiError);
    expect((e as ApiError).code).toBe("http_502");
    expect((e as ApiError).message).toBe("The server answered with an error (502).");
  });
  it("turns a refused connection into an ApiError, and lets an abort through", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => Promise.reject(new TypeError("Failed to fetch"))));
    await expect(get("/overview")).rejects.toMatchObject({ code: "network", status: 0 });
    vi.stubGlobal("fetch", vi.fn(async () => Promise.reject(new DOMException("aborted", "AbortError"))));
    await expect(get("/overview")).rejects.toMatchObject({ name: "AbortError" });
  });
  it("sends the chart's queries the same way, so a 401 sends the person to login", async () => {
    answer(JSON.stringify({ code: "unauthorized", message: "Sign in" }), 401);
    const seen = vi.fn();
    onUnauthorized(seen);
    await expect(queryInstant("up")).rejects.toMatchObject({ status: 401 });
    expect(seen).toHaveBeenCalledTimes(1);
  });
  it("keeps the text Prometheus gives for a query it cannot run", async () => {
    answer(JSON.stringify({ status: "error", errorType: "bad_data", error: "parse error: unexpected end of input" }), 400, "Bad Request");
    await expect(queryInstant("sum(")).rejects.toThrow("parse error: unexpected end of input");
  });
});

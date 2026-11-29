// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from "vitest";
import { pickLanguage } from "../i18n";
import { ApiError, onReauthRequired, post, safeNext } from "./client";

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

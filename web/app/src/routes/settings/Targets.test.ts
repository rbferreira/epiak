// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { blankTarget, targetBody, toTarget } from "./Targets";

describe("targets", () => {
  // The built-in target comes with an unset filter and authentication; opening it broke the screen.
  it("reads unset fields as empty", () => {
    const raw = {
      name: "epiak",
      url: "internal:selfmon",
      interval_s: 60,
      timeout_s: 60,
      labels: null,
      series_limit: null,
      filter: { mode: "", patterns: null },
      auth: { kind: "", has_secret: false },
      tls: { skip_verify: false },
      enabled: true,
      confirm_s: 0,
      version: 0,
      builtin: true,
    };
    const t = toTarget(raw);
    expect(t.filter).toEqual({ mode: "none", patterns: [] });
    expect(t.auth.kind).toBe("none");
    expect(t.labels).toEqual({});
    expect(targetBody(t, false).filter).toEqual({ mode: "none", patterns: [] });
  });

  // An empty secret is what the server reads as "keep the stored one", so an unchanged one is not sent.
  it("sends the secret only when typed", () => {
    const t = { ...blankTarget(), name: "a", url: "https://a.example.com/metrics", auth: { kind: "basic" as const, username: "u", has_secret: true }, secret: undefined };
    expect("secret" in (targetBody(t, false).auth as object)).toBe(false);
    expect((targetBody({ ...t, secret: "pw" }, false).auth as { secret: string }).secret).toBe("pw");
  });
});

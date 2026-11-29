// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { describeAgent, sortSessions, type SessionInfo } from "./sessionsModel";

describe("describeAgent", () => {
  it.each([
    ["Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", "Firefox", "Linux"],
    ["Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome", "Windows"],
    ["Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0", "Edge", "Windows"],
    ["Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15", "Safari", "macOS"],
    ["Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", "Safari", "iOS"],
    ["Mozilla/5.0 (Linux; Android 14; Pixel 7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36", "Chrome", "Android"],
    ["Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 OPR/115.0.0.0", "Opera", "Windows"],
    ["curl/8.5.0", "curl", ""],
    ["", "", ""],
  ])("%s", (ua, browser, os) => {
    expect(describeAgent(ua)).toEqual({ browser, os });
  });
});

describe("sortSessions", () => {
  const s = (id: string, seen: string, current = false): SessionInfo => ({ id, created_at: seen, last_seen_at: seen, source: "192.0.2.1", user_agent: "", second_factor: "", current });
  it("puts this session first, then the most recently used", () => {
    expect(sortSessions([s("a", "2026-11-01T00:00:00Z"), s("b", "2026-11-03T00:00:00Z"), s("me", "2026-10-01T00:00:00Z", true)]).map((x) => x.id)).toEqual(["me", "b", "a"]);
  });
});

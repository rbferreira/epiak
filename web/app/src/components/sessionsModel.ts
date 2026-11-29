// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What the session list shows of a session (spec 089, US7): the browser and the system in plain
// words from the user agent, and the order.

export interface SessionInfo {
  id: string;
  created_at: string;
  last_seen_at: string;
  source: string;
  user_agent: string;
  second_factor: "" | "totp" | "recovery";
  current: boolean;
}

// describeAgent names the browser and the system of a user agent; "" for what it cannot tell.
// The order matters: Edge and Opera say Chrome too, and Chrome says Safari.
export function describeAgent(ua: string): { browser: string; os: string } {
  const browser = /Edg(e|A|iOS)?\//.test(ua)
    ? "Edge"
    : /OPR\/|Opera/.test(ua)
      ? "Opera"
      : /Firefox\/|FxiOS\//.test(ua)
        ? "Firefox"
        : /Chrome\/|CriOS\//.test(ua)
          ? "Chrome"
          : /Safari\//.test(ua) && /Version\//.test(ua)
            ? "Safari"
            : /^curl\//.test(ua)
              ? "curl"
              : "";
  const os = /iPhone|iPad|iPod/.test(ua)
    ? "iOS"
    : /Android/.test(ua)
      ? "Android"
      : /Windows/.test(ua)
        ? "Windows"
        : /Mac OS X|Macintosh/.test(ua)
          ? "macOS"
          : /CrOS/.test(ua)
            ? "ChromeOS"
            : /Linux|X11/.test(ua)
              ? "Linux"
              : "";
  return { browser, os };
}

// sortSessions puts this session first, then the most recently used.
export function sortSessions(list: SessionInfo[]): SessionInfo[] {
  return [...list].sort((a, b) => Number(b.current) - Number(a.current) || b.last_seen_at.localeCompare(a.last_seen_at));
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Remembers the last Epiak address the person visited before opening /conversations so Epibot
// knows which screen they came from (spec 114, FR-008).
const KEY = "epiak.agent.last_page";

let kept = "";

function isTracked(pathname: string): boolean {
  if (!pathname.startsWith("/")) return false;
  if (pathname === "/conversations" || pathname.startsWith("/conversations/")) return false;
  if (pathname === "/login" || pathname === "/panel" || pathname === "/password" || pathname === "/two-factor") return false;
  if (pathname === "/status" || pathname.startsWith("/status/")) return false;
  return true;
}

export function rememberPage(pathname: string, search = ""): void {
  if (!isTracked(pathname)) return;
  const full = pathname + search;
  kept = full;
  try {
    sessionStorage.setItem(KEY, full);
  } catch {
    // storage unavailable: in-memory copy still serves this tab
  }
}

export function lastPage(): string {
  if (kept) return kept;
  try {
    return sessionStorage.getItem(KEY) ?? "";
  } catch {
    return "";
  }
}

export function clearLastPage(): void {
  kept = "";
  try {
    sessionStorage.removeItem(KEY);
  } catch {
    // ignore
  }
}

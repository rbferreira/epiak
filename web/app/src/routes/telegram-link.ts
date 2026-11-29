// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The Telegram link the profile shows (spec 061): a one-time link to the bot, valid for 15 minutes.
export interface IssuedLink {
  url: string;
  expires_at: string;
}

// linkOpen says whether an issued link can still be pressed at time now (milliseconds).
export function linkOpen(issued: IssuedLink | null, now: number): boolean {
  if (!issued) return false;
  const expires = Date.parse(issued.expires_at);
  return Number.isFinite(expires) && expires > now;
}

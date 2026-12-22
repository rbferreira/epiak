// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { ApiError, get, post, setCsrf } from "./client";

export type Role = "admin" | "operator" | "viewer";

export interface User {
  id: number;
  username: string;
  role: Role;
  language?: string;
  utc?: boolean;
  must_change_password: boolean;
  disabled: boolean;
  two_factor?: boolean; // signs in with a code after the password (spec 089)
  version: number;
}

export interface Me extends User {
  kind: "user" | "panel";
  csrf_token?: string;
  must_set_up_two_factor?: boolean; // the policy requires it, and it is not on yet
}

export interface LoginAnswer {
  user: User;
  csrf_token: string;
  backup_password_once?: string;
  must_set_up_two_factor?: boolean;
  recovery_codes_left?: number;
}

// SecondFactorRequired is the answer to a right password on an account with two-factor: no
// session yet, a pending token for the second step (spec 089).
export interface SecondFactorRequired {
  second_factor_required: true;
  pending: string;
  expires_at: string;
}

export const meKey = ["me"] as const;

// forgetSession drops what the person who is leaving saw, so the next one to sign in on this tab
// never sees it: the CSRF token and every cached answer but the caller's own.
export function forgetSession(qc: QueryClient): void {
  setCsrf("");
  qc.removeQueries({ predicate: (q) => q.queryKey[0] !== meKey[0] });
}

// useMe is the caller, or null without a session. It also restores the CSRF token after a reload.
// Only a 401 says the session is over: any other failure (the server restarting, no network) is
// an error that keeps the caller known before it, so a blip does not send anyone to the login.
export function useMe(enabled = true) {
  const qc = useQueryClient();
  return useQuery({
    queryKey: meKey,
    queryFn: async () => {
      try {
        const me = await get<Me>("/me", { quiet401: true });
        setCsrf(me.csrf_token);
        return me;
      } catch (e) {
        if (!(e instanceof ApiError && e.status === 401)) throw e;
        forgetSession(qc);
        return null;
      }
    },
    enabled,
    staleTime: 60_000,
  });
}

export async function login(username: string, password: string): Promise<LoginAnswer | SecondFactorRequired> {
  const a = await post<LoginAnswer | SecondFactorRequired>("/auth/login", { username, password }, { quiet401: true });
  if (!("second_factor_required" in a)) setCsrf(a.csrf_token);
  return a;
}

// secondFactor finishes a sign-in with a code from the app or a recovery code.
export async function secondFactor(pending: string, code: { code?: string; recovery_code?: string }): Promise<LoginAnswer> {
  const a = await post<LoginAnswer>("/auth/login/second-factor", { pending, ...code }, { quiet401: true });
  setCsrf(a.csrf_token);
  return a;
}

// reauthenticate opens the re-authentication window of this session.
export function reauthenticate(password: string, code: { code?: string; recovery_code?: string }): Promise<{ active: boolean; until?: string }> {
  return post("/auth/reauth", { password, ...code }, { quiet401: true, noReauth: true });
}

// changePassword ends every session of the user, this one included, and the answer carries the
// CSRF token of the new session the server opened for it (spec 082).
export async function changePassword(current: string, next: string, revokeTokens = false): Promise<{ backup_password_once?: string }> {
  const a = await post<{ csrf_token?: string; backup_password_once?: string }>("/auth/password", {
    current_password: current,
    new_password: next,
    revoke_tokens: revokeTokens,
  });
  if (a.csrf_token) setCsrf(a.csrf_token);
  return a;
}

export function useLogout() {
  const qc = useQueryClient();
  return async () => {
    try {
      await post("/auth/logout");
    } catch (e) {
      // A 401 says there was no session left to end. Anything else: it is still open, so stay.
      if (!(e instanceof ApiError && e.status === 401)) throw e;
    }
    forgetSession(qc);
    qc.setQueryData(meKey, null);
  };
}

// can tells whether a role may do what a route needs (FR-005): viewer < operator < admin.
export function can(user: Pick<User, "role"> | null | undefined, need: Role): boolean {
  const rank: Record<Role, number> = { viewer: 0, operator: 1, admin: 2 };
  return !!user && rank[user.role] >= rank[need];
}

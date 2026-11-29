// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The users list as a list of things (spec 089, DESIGN.md §4): who signs in with a password only,
// and whom the two-factor policy requires to have more.

export type Policy = "off" | "admins" | "everyone";
export type UserRole = "viewer" | "operator" | "admin";

export interface UserRow {
  id: number;
  username: string;
  role: UserRole;
  disabled: boolean;
  two_factor?: boolean;
}

export const userViews = ["all", "password_only", "disabled"] as const;
export type UserView = (typeof userViews)[number];

// requires reports whether the policy requires two-factor of a role.
export const requires = (p: Policy | undefined, r: UserRole) => p === "everyone" || (p === "admins" && r === "admin");

// missing: an enabled user the policy requires two-factor of, who has not set it up yet; they are
// asked to at their next sign-in.
export const missing = (u: UserRow, p: Policy | undefined) => !u.disabled && !u.two_factor && requires(p, u.role);

export function inView<T extends UserRow>(u: T, v: UserView): boolean {
  switch (v) {
    case "password_only":
      return !u.disabled && !u.two_factor;
    case "disabled":
      return u.disabled;
  }
  return true;
}

export function viewCounts(list: UserRow[]): Record<UserView, number> {
  return { all: list.length, password_only: list.filter((u) => inView(u, "password_only")).length, disabled: list.filter((u) => u.disabled).length };
}

const roleRank: Record<UserRole, number> = { admin: 0, operator: 1, viewer: 2 };

// sorted: those who need someone first (missing two-factor), then administrators, operators,
// viewers, by name.
export function sorted<T extends UserRow>(list: T[], p: Policy | undefined): T[] {
  return [...list].sort(
    (a, b) => Number(missing(b, p)) - Number(missing(a, p)) || roleRank[a.role] - roleRank[b.role] || a.username.localeCompare(b.username),
  );
}

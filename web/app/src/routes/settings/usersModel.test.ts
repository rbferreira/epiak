// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { inView, missing, sorted, viewCounts, type UserRow } from "./usersModel";

const u = (username: string, role: UserRow["role"], two_factor = false, disabled = false): UserRow => ({ id: username.length, username, role, two_factor, disabled });
const list = [u("vic", "viewer"), u("ana", "admin", true), u("bob", "admin"), u("olga", "operator", false, true)];

describe("users list", () => {
  it("counts the views", () => {
    expect(viewCounts(list)).toEqual({ all: 4, password_only: 2, disabled: 1 });
    expect(list.filter((x) => inView(x, "password_only")).map((x) => x.username)).toEqual(["vic", "bob"]);
  });
  it("marks whom the policy requires, enabled and without it", () => {
    expect(list.filter((x) => missing(x, "admins")).map((x) => x.username)).toEqual(["bob"]);
    expect(list.filter((x) => missing(x, "everyone")).map((x) => x.username)).toEqual(["vic", "bob"]);
    expect(list.filter((x) => missing(x, "off"))).toEqual([]);
  });
  it("puts who needs someone first, then by role and name", () => {
    expect(sorted(list, "admins").map((x) => x.username)).toEqual(["bob", "ana", "olga", "vic"]);
    expect(sorted(list, "off").map((x) => x.username)).toEqual(["ana", "bob", "olga", "vic"]);
  });
});

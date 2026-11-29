// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { filterOf, hasFilter, isCurrent, nameProblem, showMenu, sortedViews, type SavedView } from "./saved-views";

const view = (over: Partial<SavedView>): SavedView => ({
  id: 1,
  name: "prod",
  search: "db",
  label: "env=prod",
  version: 1,
  created_at: "2026-11-15T12:00:00Z",
  ...over,
});

describe("nameProblem", () => {
  it.each([
    ["  ", [], "empty"],
    ["x".repeat(61), [], "long"],
    ["prod", ["prod"], "taken"],
    ["prod ", ["prod"], "taken"],
    ["prod", [], null],
    ["Prod", ["prod"], null],
    ["x".repeat(60), [], null],
  ])("%j with %j is %s", (name, taken, want) => {
    expect(nameProblem(name, taken)).toBe(want);
  });

  it("lets a view keep its own name when renamed", () => {
    expect(nameProblem("prod", ["prod"], "prod")).toBeNull();
  });

  it("counts characters, not bytes", () => {
    expect(nameProblem("é".repeat(60), [])).toBeNull();
    expect(nameProblem("é".repeat(61), [])).toBe("long");
  });
});

describe("hasFilter and showMenu", () => {
  it.each([
    [{ search: "", label: "" }, 0, false],
    [{ search: "  ", label: "" }, 0, false],
    [{ search: "db", label: "" }, 0, true],
    [{ search: "", label: "env=prod" }, 0, true],
    [{ search: "", label: "" }, 2, true],
  ])("filter %j with %i views shows the menu: %s", (f, count, want) => {
    expect(showMenu(f, count)).toBe(want);
  });

  it("has a filter only when the search text is not blank or the label is set", () => {
    expect(hasFilter({ search: "  ", label: "" })).toBe(false);
    expect(hasFilter({ search: "", label: "team=ops" })).toBe(true);
  });
});

describe("sortedViews", () => {
  it("orders by name and does not change its input", () => {
    const input = [view({ id: 1, name: "b" }), view({ id: 2, name: "a" })];
    expect(sortedViews(input).map((v) => v.name)).toEqual(["a", "b"]);
    expect(input[0]?.name).toBe("b");
  });
});

describe("filterOf and isCurrent", () => {
  it("reads a view without a label as an empty label", () => {
    const v = view({ label: undefined as unknown as string, search: "db" });
    expect(filterOf(v)).toEqual({ search: "db", label: "" });
    expect(isCurrent(v, { search: "db", label: "" })).toBe(true);
    expect(isCurrent(v, { search: "db", label: "env=prod" })).toBe(false);
  });

  it("ignores spaces around the search text", () => {
    expect(isCurrent(view({ search: "db", label: "" }), { search: " db ", label: "" })).toBe(true);
  });
});

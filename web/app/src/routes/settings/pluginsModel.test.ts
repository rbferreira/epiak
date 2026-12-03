// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { menuOf, pluginCards, ready, rowAction, stateOf, type PluginLike } from "./pluginsModel";

const base: PluginLike = { active: false, disclaimer_required: false, acknowledged_unofficial: false, settings: [], hosts: [] };

describe("stateOf", () => {
  it("is off when it does not run, on when it reads, failing when its reads fail", () => {
    expect(stateOf(base)).toBe("off");
    expect(stateOf({ ...base, active: true })).toBe("on");
    expect(stateOf({ ...base, active: true, status: { health: "ok" } })).toBe("on");
    expect(stateOf({ ...base, active: true, status: { health: "down" } })).toBe("failing");
    expect(stateOf({ ...base, status: { health: "down" } })).toBe("off");
  });
});

describe("ready", () => {
  it("needs the notice acknowledged, the required settings and every host approved", () => {
    expect(ready(base)).toBe(true);
    expect(ready({ ...base, disclaimer_required: true })).toBe(false);
    expect(ready({ ...base, disclaimer_required: true, acknowledged_unofficial: true })).toBe(true);
    expect(ready({ ...base, settings: [{ required: true, has_value: false }] })).toBe(false);
    expect(ready({ ...base, settings: [{ required: false, has_value: false }, { required: true, has_value: true }] })).toBe(true);
    expect(ready({ ...base, hosts: [{ approved: true }, { approved: false }] })).toBe(false);
  });
});

describe("the row's action and its menu", () => {
  it("offers Turn on to a plugin that is off and ready, Open to the others", () => {
    expect(rowAction(base)).toBe("turn_on");
    expect(rowAction({ ...base, hosts: [{ approved: false }] })).toBe("open");
    expect(rowAction({ ...base, active: true })).toBe("open");
  });
  it("puts Turn off and Remove behind the toggle while it runs, Remove alone when it is off", () => {
    expect(menuOf({ ...base, active: true })).toEqual(["turn_off", "remove"]);
    expect(menuOf(base)).toEqual(["remove"]);
  });
});

describe("pluginCards", () => {
  it("has no card before the list arrives, and one per plugin after, each to its own row", () => {
    expect(pluginCards(undefined)).toEqual([]);
    const cards = pluginCards([
      { ...base, name: "inventory", title: "Reads an inventory", active: true },
      { ...base, name: "wifi", title: "Reads access points", active: true, status: { health: "down" } },
      { ...base, name: "spare", title: "Reads a spare" },
    ]);
    expect(cards.map((c) => [c.name, c.to, c.title, c.state])).toEqual([
      ["inventory", "/settings/plugins#plugin-inventory", "Reads an inventory", "on"],
      ["wifi", "/settings/plugins#plugin-wifi", "Reads access points", "failing"],
      ["spare", "/settings/plugins#plugin-spare", "Reads a spare", "off"],
    ]);
  });
});

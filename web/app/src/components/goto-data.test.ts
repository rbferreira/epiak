// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { href, type Overview } from "../routes/overview-data";
import { sections } from "../routes/settings/sections";
import { goToItems, matches, aliasOf, screensInPlaces, settingPath } from "./goto-data";

const overview: Overview = {
  counts: { up: 3, down: 1 },
  incidents: [
    {
      id: 7,
      root: "host:pve2",
      root_name: "pve2",
      severity: "critical",
      state: "open",
      reason: "no reply to ping",
      maintenance: false,
      impacted_count: 0,
      acknowledged_by: null,
      opened_at: "2026-10-17T03:17:00Z",
    },
  ],
  objects: [
    { key: "host:pve1", name: "pve1", kind: "host", state: "up", problems: 0 },
    { key: "host:pve2", name: "pve2", kind: "host", state: "down", problems: 0 },
    { key: "host:lab-pi", name: "lab-pi", kind: "host", state: "up", problems: 0 },
    { key: "check:4", name: "lab-pi/ssh", kind: "check", state: "up", problems: 0 },
    { key: "target:node", name: "node", kind: "target", state: "up", problems: 0 },
  ],
};
const screens = [
  { name: "Visão geral", to: "/" },
  { name: "Incidentes", to: "/incidents" },
];

describe("goToItems", () => {
  it("lists incidents, hosts and checks with a screen, then the screens", () => {
    const items = goToItems(overview, screens, href);
    expect(items.map((i) => `${i.kind}:${i.to}`)).toEqual([
      "incident:/incidents/7",
      "host:/hosts/pve1",
      "host:/hosts/pve2",
      "host:/hosts/lab-pi",
      "check:/checks/4",
      "screen:/",
      "screen:/incidents",
    ]);
  });
});

describe("matches", () => {
  const items = goToItems(overview, screens, href);

  it("keeps what contains every word, the incident first among equal starts", () => {
    expect(matches(items, "pve").map((i) => `${i.kind}:${i.name}`)).toEqual([
      "incident:pve2",
      "host:pve1",
      "host:pve2",
    ]);
  });

  it("puts names that start with the text before names that contain it", () => {
    expect(matches(items, "pi").map((i) => i.name)).toEqual(["lab-pi", "lab-pi/ssh"]);
    expect(matches(items, "lab pi")[0]?.name).toBe("lab-pi");
  });

  it("ignores accents and case", () => {
    expect(matches(items, "VISAO").map((i) => i.to)).toEqual(["/"]);
  });

  it("with no text, offers the incidents and the screens", () => {
    expect(matches(items, " ").map((i) => i.kind)).toEqual(["incident", "screen", "screen"]);
  });
});

describe("the screens of Settings", () => {
  const settings = [
    { name: "Notification channels", to: "/settings/channels", words: "telegram email webhook alertas notificacoes" },
    { name: "Backups", to: "/settings/backups", words: "restore copy" },
  ];
  const items = goToItems(overview, screens, href, settings);

  it("come last, as settings", () => {
    expect(items.slice(-2).map((i) => `${i.kind}:${i.to}`)).toEqual(["setting:/settings/channels", "setting:/settings/backups"]);
  });

  it("are found by their name or by their words, accents aside", () => {
    expect(matches(items, "telegram").map((i) => i.to)).toEqual(["/settings/channels"]);
    expect(matches(items, "notificações").map((i) => i.to)).toEqual(["/settings/channels"]);
    expect(matches(items, "backup").map((i) => i.to)).toEqual(["/settings/backups"]);
  });

  it("are left out of the list shown before anything is typed", () => {
    expect(matches(items, "").some((i) => i.kind === "setting")).toBe(false);
  });
});

describe("the names of a place", () => {
  it("shows the side bar's short name only when it differs from the full one", () => {
    expect(aliasOf("Availability", "SLA")).toBe("SLA");
    expect(aliasOf("Knowledge", "Know")).toBe("Know");
    expect(aliasOf("Hosts", "Hosts")).toBeUndefined();
    expect(aliasOf("Visão geral", "VISAO GERAL")).toBeUndefined();
  });
  it("writes where a Settings screen sits", () => {
    expect(settingPath("Settings", "Access")).toBe("Settings › Access");
    expect(settingPath("Settings")).toBe("Settings");
  });
});

describe("the screens that live inside a place (spec 107)", () => {
  const named = (admin: boolean) =>
    screensInPlaces(admin).map((x) => ({ name: x.key === "containers" ? "Containers" : "Status pages", to: x.to, detail: x.key === "containers" ? "Hosts" : "Charts", words: "docker", quiet: true }));

  it("lists Containers under Hosts for everyone and Status pages under Charts for an administrator", () => {
    expect(screensInPlaces(false).map((x) => x.to)).toEqual(["/hosts?view=containers"]);
    expect(screensInPlaces(true).map((x) => x.to)).toEqual(["/hosts?view=containers", "/charts/status-pages"]);
  });

  it("finds them by name, saying where they are, and keeps them out of an empty field's list", () => {
    const items = goToItems(overview, [...screens, ...named(true)], href);
    const status = matches(items, "status pages")[0];
    expect([status?.kind, status?.to, status?.detail]).toEqual(["screen", "/charts/status-pages", "Charts"]);
    expect(matches(items, "contain")[0]?.to).toBe("/hosts?view=containers");
    expect(matches(items, " ").map((i) => i.to)).not.toContain("/charts/status-pages");
  });

  it("no longer lists Status pages as a screen of Settings", () => {
    expect(sections.map((x) => x.to)).not.toContain("/settings/status-pages");
  });
});

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The sections of the Settings area, in the order of spec 006's stories. A section is listed
// here when its screen exists; admin sections are hidden from everyone else (the API refuses
// them anyway).
export interface Section {
  to: string;
  key: string; // settings.area.<key>.title and .explain in the catalogs
  admin?: boolean;
  operator?: boolean; // operators and administrators
  group?: Group; // the heading it sits under in the index; none: at the top, before the groups
}

// The index groups its sections under small headings (settings.group.<id> in the catalogs). A new
// section joins a group by naming it; the URLs do not change.
export const groups = ["alerts", "access", "system", "advanced"] as const;
export type Group = (typeof groups)[number];

// grouped lays the sections shown out for the index: those with no group first, then each group
// that has something to show, in the order of `groups`.
export function grouped<T extends Section>(shown: T[]): { group: Group | null; items: T[] }[] {
  const out: { group: Group | null; items: T[] }[] = [{ group: null, items: shown.filter((x) => !x.group) }];
  for (const g of groups) out.push({ group: g, items: shown.filter((x) => x.group === g) });
  return out.filter((x) => x.items.length > 0);
}

export const sections: Section[] = [
  { to: "/settings/me", key: "me" },
  { to: "/settings/channels", key: "channels", admin: true, group: "alerts" },
  { to: "/settings/routing", key: "routing", admin: true, group: "alerts" },
  { to: "/settings/thresholds", key: "thresholds", admin: true, group: "alerts" },
  { to: "/settings/maintenance", key: "maintenance", operator: true, group: "alerts" },
  { to: "/settings/users", key: "users", admin: true, group: "access" },
  { to: "/settings/tokens", key: "tokens", group: "access" },
  { to: "/settings/server", key: "server", admin: true, group: "system" },
  { to: "/settings/tls", key: "tls", admin: true, group: "access" },
  { to: "/settings/backups", key: "backups", admin: true, group: "system" },
  { to: "/settings/config", key: "config", admin: true, group: "system" },
  { to: "/settings/clusters", key: "clusters", admin: true, group: "system" },
  { to: "/settings/coolify", key: "coolify", admin: true, group: "system" },
  { to: "/settings/plugins", key: "plugins", admin: true, group: "system" },
  { to: "/settings/targets", key: "targets", admin: true, group: "system" },
  { to: "/settings/labels", key: "labels", admin: true, group: "system" },
  { to: "/settings/discovery", key: "discovery", admin: true, group: "system" },
  { to: "/settings/status-pages", key: "statuspages", admin: true, group: "access" },
  { to: "/settings/agents", key: "agents", admin: true, group: "system" },
  { to: "/settings/ai", key: "ai", admin: true, group: "system" },
  { to: "/settings/health-report", key: "health_report", admin: true, group: "alerts" },
  { to: "/settings/audit", key: "audit", admin: true, group: "access" },
  { to: "/settings/inside", key: "inside", admin: true, group: "system" },
  { to: "/settings/yaml", key: "yaml", admin: true, group: "advanced" },
];

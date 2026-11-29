// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Pure logic of the host matches (spec 069): which of the server's suggestions and links a screen shows.

export interface Reason {
  kind: string;
  value: string;
}

export interface Suggestion {
  host: string; // the host that keeps going
  with: string; // the host made for the plugin's object, which would join it
  plugin: string;
  object: string;
  reasons: Reason[];
}

export interface Link {
  id: number;
  host: string;
  plugin: string;
  object: string;
  absorbed: string;
  auto: boolean;
  reasons: Reason[];
  at: string;
}

export interface Matches {
  suggestions: Suggestion[];
  links: Link[];
}

// relevant keeps what concerns `host` (as the host that keeps going or the one that would join it);
// without a host it keeps every suggestion and no link: the Hosts screen decides, the host page
// undoes.
export function relevant(m: Matches | undefined, host?: string): Matches {
  if (!m) return { suggestions: [], links: [] };
  if (!host) return { suggestions: m.suggestions, links: [] };
  return {
    suggestions: m.suggestions.filter((g) => g.host === host || g.with === host),
    links: m.links.filter((l) => l.host === host),
  };
}

// reasonKey is the catalog key of a reason's kind; a kind of a plugin's own (proxmox.vmid) is its name.
export function reasonKey(kind: string): string {
  switch (kind) {
    case "machine-id":
      return "matches.reason_machine_id";
    case "mac":
    case "name":
    case "address":
      return "matches.reason_" + kind;
    default:
      return "matches.reason_other";
  }
}

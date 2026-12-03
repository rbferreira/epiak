// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The places of the side bar, in order; the go-to list offers them too.
import type { IconName } from "./Icon";

export interface Place {
  to: string;
  icon: IconName;
  label: string; // catalog key of the short name in the side bar
  title: string; // catalog key of the full name
  end?: boolean;
  admin?: boolean;
  phone?: boolean; // also in the phone's bottom bar
  go: string; // the key after "G" that goes there (spec 083)
  named?: boolean; // label and title are the text itself, not catalog keys (the agent's name)
}

export const places: Place[] = [
  { to: "/", go: "o", icon: "overview", label: "rail.overview", title: "nav.overview", end: true, phone: true },
  { to: "/incidents", go: "i", icon: "incidents", label: "rail.incidents", title: "nav.incidents", phone: true },
  { to: "/knowledge", go: "k", icon: "knowledge", label: "rail.knowledge", title: "nav.knowledge" },
  { to: "/hosts", go: "h", icon: "hosts", label: "rail.hosts", title: "nav.hosts", phone: true },
  { to: "/network-map", go: "m", icon: "map", label: "rail.map", title: "nav.map" },
  { to: "/insights", go: "n", icon: "insights", label: "rail.insights", title: "nav.insights" },
  { to: "/availability", go: "a", icon: "availability", label: "rail.availability", title: "nav.availability" },
  { to: "/charts", go: "c", icon: "charts", label: "rail.charts", title: "nav.charts" },
  { to: "/settings", go: "s", icon: "settings", label: "rail.settings", title: "nav.settings", phone: true },
];

// The agent's place (spec 109) exists only while an agent plugin is on, and it is named as the
// plugin names its agent, not by a word of the catalog: `label` and `title` are the name itself.
export function agentPlace(name: string): Place {
  return { to: "/conversations", icon: "agent", label: name, title: name, go: "", named: true };
}

// shownPlaces are the places this person's bars show: the administrators' only to them, and the
// agent's only while an agent is on, just before Settings.
export function shownPlaces(admin: boolean, agentName?: string): Place[] {
  const list = places.filter((p) => !p.admin || admin);
  if (!agentName) return list;
  const at = list.findIndex((p) => p.to === "/settings");
  list.splice(at < 0 ? list.length : at, 0, agentPlace(agentName));
  return list;
}

// placeText is a place's short name or full name: the catalog's word, or the agent's own name.
export const placeText = (p: Place, key: string, t: (k: string) => string): string => (p.named ? key : t(key));

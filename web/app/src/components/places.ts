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
}

export const places: Place[] = [
  { to: "/", go: "o", icon: "overview", label: "rail.overview", title: "nav.overview", end: true, phone: true },
  { to: "/incidents", go: "i", icon: "incidents", label: "rail.incidents", title: "nav.incidents", phone: true },
  { to: "/knowledge", go: "k", icon: "knowledge", label: "rail.knowledge", title: "nav.knowledge" },
  { to: "/hosts", go: "h", icon: "hosts", label: "rail.hosts", title: "nav.hosts", phone: true },
  { to: "/containers", go: "d", icon: "containers", label: "rail.containers", title: "nav.containers" },
  { to: "/network-map", go: "m", icon: "map", label: "rail.map", title: "nav.map" },
  { to: "/insights", go: "n", icon: "insights", label: "rail.insights", title: "nav.insights" },
  { to: "/availability", go: "a", icon: "availability", label: "rail.availability", title: "nav.availability" },
  { to: "/charts", go: "c", icon: "charts", label: "rail.charts", title: "nav.charts" },
  { to: "/settings", go: "s", icon: "settings", label: "rail.settings", title: "nav.settings", phone: true },
];

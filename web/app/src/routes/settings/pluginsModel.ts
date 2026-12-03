// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What a plugin's row says and offers (spec 107, ADR-0017). Kept apart from the screen so it is
// tested without a browser.

export interface PluginLike {
  active: boolean;
  disclaimer_required: boolean;
  acknowledged_unofficial: boolean;
  settings: { required: boolean; has_value: boolean }[];
  hosts: { approved: boolean }[];
  status?: { health: string };
}

export type PluginState = "on" | "off" | "failing";

// stateOf is the mark of the row: reading, switched off, or reading and failing.
export function stateOf(p: PluginLike): PluginState {
  if (!p.active) return "off";
  return p.status?.health === "down" ? "failing" : "on";
}

// ready says whether Turn on would be accepted now, as the server decides it: an unofficial plugin's
// notice acknowledged, every required setting given and every host it will reach approved.
export function ready(p: PluginLike): boolean {
  if (p.disclaimer_required && !p.acknowledged_unofficial) return false;
  if (p.settings.some((s) => s.required && !s.has_value)) return false;
  return p.hosts.every((h) => h.approved);
}

export interface PluginCardSource extends PluginLike {
  name: string;
  title: string;
}

export interface PluginCard {
  name: string;
  to: string; // the plugin's row on the Plugins screen
  title: string; // what it reads, in one sentence
  state: PluginState;
}

// anchorOf is the id of a plugin's row on the Plugins screen.
export const anchorOf = (name: string) => "plugin-" + name;

// pluginCards are the cards the Settings index shows after the Plugins card, one per installed
// plugin, each going to its own row. With no list yet there are none: the index shows its first
// card only and fills in when the list arrives.
export function pluginCards(plugins: readonly PluginCardSource[] | undefined): PluginCard[] {
  return (plugins ?? []).map((p) => ({ name: p.name, to: "/settings/plugins#" + anchorOf(p.name), title: p.title, state: stateOf(p) }));
}

export type RowAction = "turn_on" | "open";

// rowAction is the row's one action, the likely next step: Turn on for a plugin that is off and
// ready, Open for every other (to set it up, or to look at it).
export function rowAction(p: PluginLike): RowAction {
  return !p.active && ready(p) ? "turn_on" : "open";
}

export type MenuAction = "turn_off" | "remove";

// menuOf is what sits behind the toggle: Turn off while it reads, and always Remove.
export function menuOf(p: PluginLike): MenuAction[] {
  return p.active ? ["turn_off", "remove"] : ["remove"];
}

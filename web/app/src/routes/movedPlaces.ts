// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Where a screen used to live, and where it is now (spec 107). An old address (a bookmark, a link in
// a guide) keeps working: it goes to the new one with every parameter it had.

// containersAddress is the Containers place's address as the Hosts place keeps it: the containers
// view is one of Hosts' views (?view=containers), and the containers' own view moves to ?show=.
export function containersAddress(search: string): string {
  const old = new URLSearchParams(search);
  const next = new URLSearchParams({ view: "containers" });
  for (const [k, v] of old) {
    if (k === "view") next.set("show", v);
    else next.set(k, v);
  }
  return "/hosts?" + next.toString();
}

// statusPagesAddress is the status pages screen, now the third choice of Charts.
export function statusPagesAddress(search: string): string {
  return "/charts/status-pages" + search;
}

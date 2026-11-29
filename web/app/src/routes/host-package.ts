// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What "no package" means for a host, in words (spec 022). A package is about the metrics a host
// sends; a host with no agent whose checks are all pings has no metrics to filter, so "None" says
// less than "Ping only". With any other check and no agent it is "Checks only"; with an agent (or
// no checks at all) it stays "none": the agent sends everything.
export type NoPackage = "ping" | "checks" | "none";

export function noPackageKind(checkTypes: string[], hasAgent: boolean): NoPackage {
  if (hasAgent || checkTypes.length === 0) return "none";
  return checkTypes.every((t) => t === "ping") ? "ping" : "checks";
}

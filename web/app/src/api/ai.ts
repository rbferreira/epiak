// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { get } from "./client";

// AiStatus is which AI features are on (spec 010): buttons show only when they would work.
export interface AiStatus {
  provider: boolean;
  probable_cause: boolean;
  incident_summary: boolean;
  draft_rewrite: boolean;
  health_summary: boolean;
  promql_assist: boolean;
  mcp: boolean;
}

export function useAiStatus() {
  return useQuery({ queryKey: ["ai", "status"], queryFn: () => get<AiStatus>("/ai/status"), staleTime: 60_000 });
}

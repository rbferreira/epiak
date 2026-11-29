// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { queryInstant } from "../charts/query";
import { usageByContainer, usageQueries, type Usage } from "./containersModel";

// useContainerUsage reads every container's CPU, memory, memory limit and exits of the day with
// four instant queries, for one host or for all: the rows read their figures from this one answer,
// never from a request of their own. Not being able to read it leaves the rows without figures.
export function useContainerUsage(host?: string) {
  return useQuery({
    queryKey: ["containers", "usage", host ?? "*"],
    queryFn: async ({ signal }): Promise<Map<string, Usage>> => {
      const q = usageQueries(host);
      const [cpu, memory, limit, exits] = await Promise.all([queryInstant(q.cpu, signal), queryInstant(q.memory, signal), queryInstant(q.limit, signal), queryInstant(q.exits, signal)]);
      return usageByContainer({ cpu, memory, limit, exits });
    },
    refetchInterval: 60_000,
    staleTime: 30_000,
    retry: 0,
  });
}

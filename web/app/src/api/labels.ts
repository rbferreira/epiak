// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { get } from "./client";
import { colorOf, type LabelColor, type LabelPair } from "../forms/labels";

export interface Labels {
  palette: string[];
  labels: LabelPair[];
}

// useLabels is every key=value in use with its colour (spec 021): what the label fields offer and
// what the tags draw. One request is shared by every tag on the page.
export function useLabels() {
  return useQuery({ queryKey: ["labels"], queryFn: () => get<Labels>("/labels"), staleTime: 60_000 });
}

// useLabelColor is the colour of one pair, "" for none or while the list is loading.
export function useLabelColor(key: string, value: string): LabelColor | "" {
  return colorOf(useLabels().data?.labels, key, value);
}

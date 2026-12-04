// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { Fragment, type ReactNode } from "react";
import { useParams } from "react-router";

// PerPage gives a screen of one thing (a host, an incident) a fresh start for each: going from one
// to another would otherwise keep the first one's state, an install command included.
export function PerPage({ param, children }: { param: string; children: ReactNode }) {
  return <Fragment key={useParams()[param]}>{children}</Fragment>;
}

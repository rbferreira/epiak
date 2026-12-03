// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { Navigate, useLocation } from "react-router";

// Moved is the route of an address that has a new home: it goes there at once, with the query
// string and the fragment it was opened with, and leaves no trace in the history.
export function Moved({ to }: { to: (search: string) => string }) {
  const { search, hash } = useLocation();
  return <Navigate to={to(search) + hash} replace />;
}

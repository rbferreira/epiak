// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useNavigate } from "react-router";

// useGoBack is what a Cancel does: one step back when this page was reached from another of
// Epiak, else to the place the page belongs to (it was opened from a link or a bookmark).
export function useGoBack(fallback: string): () => void {
  const navigate = useNavigate();
  return () => {
    const st = window.history.state as { idx?: number } | null;
    if (typeof st?.idx === "number" && st.idx > 0) void navigate(-1);
    else void navigate(fallback);
  };
}

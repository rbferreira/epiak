// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 121: the kernel fault of an incident, as GET /incidents/{id} sends it: what the kernel logs
// of the flag since the host last restarted, and whether someone accepted it as known.
export interface KernelFaultView {
  host: string;
  flag: string;
  fault: string; // file:line, or the kernel's words; "" when the agent read none, or several
  release: string;
  several: boolean;
  accepted: { by: string; at: string; fault: string; release: string } | null;
}

// What the panel says: who accepted the fault; that it can be accepted; why it cannot (the kernel
// logged several faults of the kind, or the agent read none); or nothing, for an incident that
// closed some other way.
export type KernelFaultSay = "accepted" | "offer" | "several" | "unread" | null;

export function kernelFaultSay(view: KernelFaultView | null | undefined, open: boolean): KernelFaultSay {
  if (!view) return null;
  if (view.accepted) return "accepted";
  if (!open) return null;
  if (view.several) return "several";
  return view.fault && view.release ? "offer" : "unread";
}

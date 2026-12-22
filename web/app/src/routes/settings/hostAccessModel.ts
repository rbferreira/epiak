// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Settings › AI › Access to hosts (spec 104, User Story 1): what the form sends and what a host's
// row says.

export type Mode = "diagnose" | "repair_ask" | "repair_auto";
export const modes: Mode[] = ["diagnose", "repair_ask", "repair_auto"];

export interface AccessHost {
  name: string;
  host_key: string;
  host_key_type: string;
  approved_by?: string;
  approved_at?: string;
  tested_at?: string;
  test_user?: string;
  test_sudo?: boolean;
  test_system?: string;
  effective_mode: Mode;
}

export interface Access {
  id: number;
  name: string;
  user: string;
  port: number;
  mode: Mode;
  public_key: string;
  hosts: AccessHost[];
  version: number;
}

export interface TestResult {
  host: string;
  fingerprint?: string;
  key_type?: string;
  needs_approval: boolean;
  changed: boolean;
  found?: { user: string; sudo: boolean; system: string };
  mode?: Mode;
  mode_reduced?: boolean;
}

export interface Draft {
  name: string;
  user: string;
  port: string;
  mode: Mode;
  hosts: string[];
  privateKey: string;
}

export function emptyDraft(): Draft {
  return { name: "", user: "", port: "22", mode: "diagnose", hosts: [], privateKey: "" };
}

export function draftOf(a: Access): Draft {
  return { name: a.name, user: a.user, port: String(a.port), mode: a.mode, hosts: a.hosts.map((h) => h.name), privateKey: "" };
}

// validPort says whether the port text is a whole number from 1 to 65535; blank is not a port.
export const validPort = (text: string): boolean => /^\d+$/.test(text.trim()) && Number(text) >= 1 && Number(text) <= 65535;

// accessBody is the request of the form: a private key only when one was pasted.
export function accessBody(d: Draft): Record<string, unknown> {
  const body: Record<string, unknown> = {
    name: d.name.trim(),
    user: d.user.trim(),
    port: Number(d.port),
    mode: d.mode,
    hosts: d.hosts,
  };
  if (d.privateKey.trim()) body.private_key = d.privateKey.trim();
  return body;
}

// toggle adds or removes a host of the access.
export function toggle(hosts: string[], name: string): string[] {
  return hosts.includes(name) ? hosts.filter((h) => h !== name) : [...hosts, name].sort();
}

// hostState is what a host of an access still needs before the AI can use it.
export function hostState(h: AccessHost): "approve_key" | "test" | "ready" {
  if (!h.host_key) return "approve_key";
  if (!h.tested_at) return "test";
  return "ready";
}

// pasteLine is the one line to run on the host, as root, so the user accepts the key.
export function pasteLine(a: Pick<Access, "user" | "public_key">): string {
  // ~user is the user's home wherever it is (a service user's is seldom under /home).
  const home = `~${a.user}`;
  return `install -d -m 700 -o ${a.user} ${home}/.ssh && echo '${a.public_key}' >> ${home}/.ssh/authorized_keys`;
}

// needsReauth: choosing "repair by itself" asks for the password again (ADR-0020).
export function needsReauth(before: Mode | null, after: Mode): boolean {
  return after === "repair_auto" && before !== "repair_auto";
}

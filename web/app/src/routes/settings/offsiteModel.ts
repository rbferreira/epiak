// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The pure rules of Settings › Backups › Off-site copy (spec 040), kept apart from the screen so
// Vitest can check them.

export type Kind = "none" | "s3" | "sftp";
export type Auth = "password" | "key";

export interface S3 {
  endpoint: string;
  region: string;
  bucket: string;
  prefix: string;
  access_key_id: string;
  path_style: boolean;
}

export interface SFTP {
  host: string;
  port: number | null; // null while the field is empty
  username: string;
  auth: Auth;
  directory: string;
  host_key_fingerprint: string;
}

export interface Last {
  at: string;
  ok: boolean;
  file?: string;
  size_bytes: number;
  error?: string;
}

// Offsite is what GET /settings/backup-offsite answers: the secret only as set or not.
export interface Offsite {
  kind: Kind;
  s3?: S3;
  sftp?: SFTP;
  secret_set: boolean;
  last?: Last;
  version: number;
}

// Draft is the form: both blocks are kept, so switching the kind back and forth loses nothing.
// secret is undefined while it is left as saved.
export interface Draft {
  kind: Kind;
  s3: S3;
  sftp: SFTP;
  secret?: string;
  version: number;
}

// A new S3 target starts path-style: MinIO, Garage and most self-hosted services need it.
export const emptyS3: S3 = { endpoint: "", region: "", bucket: "", prefix: "", access_key_id: "", path_style: true };
export const emptySFTP: SFTP = { host: "", port: 22, username: "", auth: "password", directory: "", host_key_fingerprint: "" };

export function toDraft(v: Offsite): Draft {
  return { kind: v.kind, s3: v.s3 ?? emptyS3, sftp: v.sftp ?? emptySFTP, version: v.version };
}

// body is what the form sends: the block of the chosen kind, and the secret only when typed.
export function body(d: Draft): Record<string, unknown> {
  if (d.kind === "none") return { kind: "none" };
  const out: Record<string, unknown> = { kind: d.kind };
  if (d.kind === "s3") out.s3 = { ...d.s3, endpoint: d.s3.endpoint.trim(), bucket: d.s3.bucket.trim(), prefix: d.s3.prefix.trim(), access_key_id: d.s3.access_key_id.trim() };
  else out.sftp = { ...d.sftp, host: d.sftp.host.trim(), username: d.sftp.username.trim(), directory: d.sftp.directory.trim(), host_key_fingerprint: d.sftp.host_key_fingerprint.trim() };
  if (d.secret !== undefined && d.secret !== "") out.secret = d.secret;
  return out;
}

// hasSavedSecret: whether the secret on the server is for the kind (and, for SFTP, the way of
// signing in) the form shows. The server decides the rest, by address and account.
export function hasSavedSecret(saved: Offsite, d: Draft): boolean {
  if (!saved.secret_set || saved.kind !== d.kind) return false;
  return d.kind === "s3" || saved.sftp?.auth === d.sftp.auth;
}

// ready says whether the form can be tried or saved: a target needs its fields and a secret, and an
// SFTP target a fingerprint that was read and confirmed. Trying an SFTP target without one is
// allowed, since that is how the fingerprint is read (forTest).
export function ready(saved: Offsite, d: Draft, forTest = false): boolean {
  if (d.kind === "none") return !forTest;
  const secret = hasSavedSecret(saved, d) || (d.secret ?? "") !== "";
  if (d.kind === "s3") return d.s3.endpoint.trim() !== "" && d.s3.bucket.trim() !== "" && d.s3.access_key_id.trim() !== "" && secret;
  const s = d.sftp;
  const reading = forTest && s.host_key_fingerprint.trim() === ""; // only the host key is read: no sign-in yet
  const basics = s.host.trim() !== "" && s.username.trim() !== "" && s.directory.trim() !== "";
  return basics && Number.isInteger(s.port) && (reading || (s.host_key_fingerprint.trim() !== "" && secret));
}

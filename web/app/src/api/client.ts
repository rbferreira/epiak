// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The UI's only way to the server: the public API, like any other client (Principle III).
import i18next from "i18next";
import { noteServerDate } from "./clock";

export const PREFIX = "/api/v1";

// ApiError is an answer of the API that is not a success, with its code and translated message.
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly fields: Record<string, unknown>;
  constructor(status: number, code: string, message: string, fields: Record<string, unknown> = {}) {
    super(message);
    this.status = status;
    this.code = code;
    this.fields = fields;
  }
}

let csrf = "";
let unauthorized: (() => void) | null = null;

// setCsrf keeps the session's CSRF token in memory only (research R3).
export function setCsrf(token: string | undefined): void {
  csrf = token ?? "";
}

// onUnauthorized is called when a request finds no valid session, to send the person to login.
export function onUnauthorized(fn: (() => void) | null): void {
  unauthorized = fn;
}

// The re-authentication dialog (spec 089): when the API answers reauth_required, the dialog asks
// for the password (and a code); once it opened the window, the request is sent again, once.
let reauth: (() => Promise<boolean>) | null = null;

export function onReauthRequired(fn: (() => Promise<boolean>) | null): void {
  reauth = fn;
}

// ensureReauth opens the window before an action the API cannot answer with a retry, such as a
// download the browser fetches by itself. It resolves false when the person cancelled.
export async function ensureReauth(): Promise<boolean> {
  const st = await call<{ active: boolean }>("GET", "/auth/reauth");
  if (st.active) return true;
  return reauth ? reauth() : false;
}

export interface CallOptions {
  ifMatch?: number | string;
  signal?: AbortSignal;
  // quiet401: a 401 is an answer, not a reason to leave the screen (login, the panel's claim).
  quiet401?: boolean;
  // noReauth: a reauth_required answer is thrown, not asked about (the retry after the dialog).
  noReauth?: boolean;
  // base: where the path starts, for the Prometheus-compatible API that sits beside the Epiak one.
  base?: string;
}

// failure is the error of an answer that is not a success. The message is the server's, else the
// HTTP status text (HTTP/2 has none), else a sentence of ours: never an empty one.
function failure(res: Response, d: { code?: string; message?: string; error?: string; params?: Record<string, unknown> }): ApiError {
  const message = d.message || d.error || res.statusText || i18next.t("common.server_error", { status: res.status });
  return new ApiError(res.status, d.code ?? "http_" + res.status, message, d.params);
}

export async function call<T>(method: string, path: string, body?: unknown, opts: CallOptions = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json", "Accept-Language": i18next.language || "en" };
  let payload: BodyInit | undefined;
  if (body instanceof FormData) payload = body;
  else if (body instanceof Blob) {
    headers["Content-Type"] = body.type || "application/octet-stream";
    payload = body;
  }
  else if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    payload = JSON.stringify(body);
  }
  if (method !== "GET" && csrf) headers["X-Epiak-CSRF"] = csrf;
  if (opts.ifMatch !== undefined) headers["If-Match"] = String(opts.ifMatch);
  const sent = performance.now();
  let res: Response;
  try {
    res = await fetch((opts.base ?? PREFIX) + path, { method, headers, body: payload, credentials: "same-origin", signal: opts.signal });
  } catch (e) {
    if (e instanceof DOMException && e.name === "AbortError") throw e;
    throw new ApiError(0, "network", i18next.t("common.network_error")); // the browser's own text is English
  }
  noteServerDate(res.headers.get("Date"), Date.now(), performance.now() - sent, res.headers.has("Age"));
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  let data: unknown;
  let readable = true;
  try {
    data = text ? JSON.parse(text) : undefined;
  } catch {
    readable = false;
  }
  // A proxy's or a captive portal's page is not an answer: say so, instead of handing a screen nothing.
  if (res.ok && !readable) throw new ApiError(res.status, "bad_response", i18next.t("common.bad_response"));
  if (!res.ok) {
    // The server names an error's values "params" (contracts/rest-api.yaml, Error).
    const err = failure(res, (readable && data && typeof data === "object" ? data : {}) as Parameters<typeof failure>[1]);
    if (res.status === 401 && !opts.quiet401 && unauthorized) unauthorized();
    if (res.status === 403 && err.code === "reauth_required" && reauth && !opts.noReauth && (await reauth())) {
      return call<T>(method, path, body, { ...opts, noReauth: true });
    }
    throw err;
  }
  return data as T;
}

export const get = <T>(path: string, opts?: CallOptions) => call<T>("GET", path, undefined, opts);
export const post = <T>(path: string, body?: unknown, opts?: CallOptions) => call<T>("POST", path, body, opts);
export const patch = <T>(path: string, body: unknown, opts?: CallOptions) => call<T>("PATCH", path, body, opts);
export const put = <T>(path: string, body: unknown, opts?: CallOptions) => call<T>("PUT", path, body, opts);
export const del = <T>(path: string, opts?: CallOptions) => call<T>("DELETE", path, undefined, opts);

// getText reads a text answer (a context bundle in Markdown), with the same errors as call.
export async function getText(path: string): Promise<string> {
  const res = await fetch(PREFIX + path, { headers: { "Accept-Language": i18next.language || "en" }, credentials: "same-origin" });
  const text = await res.text();
  if (!res.ok) {
    let d: Parameters<typeof failure>[1] = {};
    try {
      d = JSON.parse(text) ?? {};
    } catch {
      // not JSON: keep the status
    }
    if (res.status === 401 && unauthorized) unauthorized();
    throw failure(res, d);
  }
  return text;
}

// upload sends a file's bytes as they are (an import), with the same errors as call.
export function upload<T>(path: string, file: Blob, type: string): Promise<T> {
  return call<T>("POST", path, new Blob([file], { type }));
}

// safeNext returns the path to go back to after a login, only when it is a path of this site
// (research R3): "/x" yes; "//evil.example", "https://…", "/\evil" no.
export function safeNext(next: string | null | undefined): string {
  if (!next || !next.startsWith("/") || next.startsWith("//") || next.startsWith("/\\")) return "/";
  try {
    const u = new URL(next, "https://epiak.invalid");
    if (u.origin !== "https://epiak.invalid") return "/";
    return u.pathname + u.search + u.hash;
  } catch {
    return "/";
  }
}

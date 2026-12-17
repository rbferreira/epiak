// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Each browser test file runs its own Epiak (EPIAK_BIN, built with the UI) on a fresh data
// directory, and seeds it through the public API, as a person or a script would (research R14).
import { request, type APIRequestContext } from "@playwright/test";
import { spawn, type ChildProcess } from "node:child_process";
import { createHmac } from "node:crypto";
import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";

export const ADMIN = "admin";
export const PASSWORD = "e2e-admin-password";

export interface Server {
  url: string;
  stop: () => Promise<void>;
  // oneTime is the administrator's one-time password of a first start, read from the log (spec 082).
  oneTime?: string;
}

function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const s = createServer();
    s.listen(0, "127.0.0.1", () => {
      const a = s.address();
      s.close(() => (a && typeof a === "object" ? resolve(a.port) : reject(new Error("no port"))));
    });
  });
}

// start runs a fresh Epiak. With firstStart there is no unattended password: the administrator
// logs in with the one-time password Epiak writes to its log, and the first-start screens show.
// Two-factor is off, as a scripted install sets it, unless twoFactor keeps the default of a new
// installation (required for administrators, spec 089); reauthWindow shortens the
// re-authentication window.
export async function start(opts: { firstStart?: boolean; twoFactor?: boolean; reauthWindow?: string } = {}): Promise<Server> {
  const bin = process.env.EPIAK_BIN;
  if (!bin) throw new Error("EPIAK_BIN must point at an Epiak binary built with the UI");
  const dir = mkdtempSync(join(tmpdir(), "epiak-e2e-"));
  const port = await freePort();
  const env = { ...process.env, EPIAK_DATA_DIR: dir, EPIAK_LISTEN: "127.0.0.1:" + port } as Record<string, string>;
  if (!opts.firstStart) env.EPIAK_ADMIN_PASSWORD = PASSWORD;
  else delete env.EPIAK_ADMIN_PASSWORD;
  if (opts.twoFactor) delete env.EPIAK_TWO_FACTOR;
  else env.EPIAK_TWO_FACTOR = "off";
  if (opts.reauthWindow) env.EPIAK_REAUTH_WINDOW = opts.reauthWindow;
  const proc: ChildProcess = spawn(bin, [], { env, stdio: ["ignore", "pipe", "ignore"] });
  let log = "";
  proc.stdout?.on("data", (chunk: Buffer) => {
    log += chunk.toString();
  });
  const url = `https://127.0.0.1:${port}`;
  const api = await request.newContext({ baseURL: url, ignoreHTTPSErrors: true });
  for (let i = 0; i < 100; i++) {
    try {
      const r = await api.get("/api/v1/me");
      if (r.status() === 401) break;
    } catch {
      // not listening yet
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  await api.dispose();
  let oneTime: string | undefined;
  for (let i = 0; opts.firstStart && !oneTime && i < 50; i++) {
    oneTime = /one-time password (\S+) and/.exec(log)?.[1];
    if (!oneTime) await new Promise((r) => setTimeout(r, 100));
  }
  if (opts.firstStart && !oneTime) throw new Error("no one-time password in the log");
  return {
    url,
    oneTime,
    // A stop waits for the background work before the database closes (#389), so the folder is
    // removed only once the process has exited; after 15 s it is killed (#411).
    stop: async () => {
      if (proc.exitCode === null && proc.signalCode === null) {
        const exited = new Promise((r) => proc.once("exit", r));
        proc.kill("SIGTERM");
        const late = setTimeout(() => proc.kill("SIGKILL"), 15_000);
        await exited;
        clearTimeout(late);
      }
      rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
    },
  };
}

// session is an API session of the administrator, for seeding.
export async function session(
  url: string,
): Promise<{ api: APIRequestContext; send: (method: string, path: string, data?: unknown, headers?: Record<string, string>) => Promise<unknown> }> {
  const api = await request.newContext({ baseURL: url, ignoreHTTPSErrors: true });
  const res = await api.post("/api/v1/auth/login", { data: { username: ADMIN, password: PASSWORD } });
  if (!res.ok()) throw new Error("login: " + res.status());
  const csrf = (await res.json()).csrf_token as string;
  const send = async (method: string, path: string, data?: unknown, headers: Record<string, string> = {}) => {
    const r = await api.fetch("/api/v1" + path, { method, data, headers: { "X-Epiak-CSRF": csrf, ...headers } });
    if (!r.ok()) throw new Error(`${method} ${path}: ${r.status()} ${await r.text()}`);
    return r.status() === 204 ? undefined : r.json();
  };
  return { api, send };
}

// withAgent installs the project's agent plugin (the Epibot module `make plugins` builds, beside
// EPIAK_BIN) and turns it on, as an administrator would, and waits until the server says an agent
// is on. A body that is a Buffer is sent as it is (the module), with the content type given.
// model is where the provider answers; by default nowhere.
export async function withAgent(url: string, model = "http://127.0.0.1:9/v1"): Promise<void> {
  const wasm = join(dirname(process.env.EPIAK_BIN ?? ""), "plugins", "epibot.wasm");
  if (!existsSync(wasm)) throw new Error(`${wasm} is missing: run "make plugins" at the tree's root before the browser tests that need an agent`);
  const { api, send } = await session(url);
  const reauth = () => send("POST", "/auth/reauth", { password: PASSWORD });
  const etagOf = async (path: string) => (await api.get("/api/v1" + path)).headers()["etag"] ?? "";
  await reauth();
  await send("POST", "/plugins", readFileSync(wasm), { "Content-Type": "application/wasm" });
  await reauth();
  await send("PATCH", "/plugins/epibot", { active: true, acknowledge_unofficial: true }, { "If-Match": await etagOf("/plugins/epibot") });
  // The agent is an AI feature: it needs a provider to be turned on.
  await send("PUT", "/ai/provider", { kind: "openai", base_url: model, model: "none-1", key: "sk-e2e" });
  const features = (await send("GET", "/ai/features")) as { feature: string; version: number }[];
  const version = features.find((f) => f.feature === "agent")?.version;
  await send("PUT", "/ai/features/agent", { enabled: true }, { "If-Match": String(version) });
  await waitFor(async () => (((await send("GET", "/agent")) as { on?: boolean }).on ? true : undefined), 20_000);
  await api.dispose();
}

// waitFor polls fn until it returns a value, for state the server reaches on its own.
// totp is the code an authenticator app shows for a base32 secret, at a time step offset from now
// (RFC 6238, SHA-1, 30 s, 6 digits): the test plays the person's phone.
export function totp(secret: string, offset = 0): string {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const ch of secret.replace(/=+$/, "").toUpperCase()) bits += alphabet.indexOf(ch).toString(2).padStart(5, "0");
  const key = Buffer.from((bits.match(/.{8}/g) ?? []).map((b) => parseInt(b, 2)));
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000) + offset));
  const sum = createHmac("sha1", key).update(msg).digest();
  const off = (sum[sum.length - 1] ?? 0) & 0x0f;
  return String((sum.readUInt32BE(off) & 0x7fffffff) % 1_000_000).padStart(6, "0");
}

export async function waitFor<T>(fn: () => Promise<T | undefined>, ms = 60_000): Promise<T> {
  const end = Date.now() + ms;
  for (;;) {
    const v = await fn();
    if (v !== undefined) return v;
    if (Date.now() > end) throw new Error("timed out");
    await new Promise((r) => setTimeout(r, 500));
  }
}

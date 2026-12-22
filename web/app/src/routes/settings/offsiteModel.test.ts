// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { body, emptyS3, emptySFTP, hasSavedSecret, ready, toDraft, type Draft, type Offsite } from "./offsiteModel";

const none: Offsite = { kind: "none", secret_set: false, version: 0 };
const savedS3: Offsite = {
  kind: "s3",
  s3: { endpoint: "https://s3.example.com", region: "", bucket: "epiak", prefix: "", access_key_id: "AKIAEXAMPLE", path_style: true },
  secret_set: true,
  version: 3,
};
const sftpDraft = (over: Partial<Draft["sftp"]> = {}, secret?: string): Draft => ({
  ...toDraft(none),
  kind: "sftp",
  sftp: { ...emptySFTP, host: "backup.example.com", username: "epiak", directory: "/srv/epiak", host_key_fingerprint: "SHA256:abc", ...over },
  secret,
});

describe("toDraft", () => {
  it("keeps both blocks, so switching the kind loses nothing", () => {
    const d = toDraft(savedS3);
    expect(d.s3.bucket).toBe("epiak");
    expect(d.sftp).toEqual(emptySFTP);
    expect(toDraft(none).s3).toEqual(emptyS3);
  });
  it("starts a new S3 target path-style", () => {
    expect(emptyS3.path_style).toBe(true);
  });
});

describe("body", () => {
  it("sends only the block of the chosen kind", () => {
    const b = body({ ...toDraft(savedS3), kind: "s3" });
    expect(Object.keys(b).sort()).toEqual(["kind", "s3"]);
    expect(body({ ...toDraft(savedS3), kind: "none" })).toEqual({ kind: "none" });
  });
  it("sends the secret only when it was typed", () => {
    expect("secret" in body(toDraft(savedS3))).toBe(false);
    expect("secret" in body({ ...toDraft(savedS3), secret: "" })).toBe(false);
    expect(body({ ...toDraft(savedS3), secret: "new" }).secret).toBe("new");
  });
  it("trims what a person pastes", () => {
    const d = toDraft(savedS3);
    d.s3.endpoint = "  https://s3.example.com ";
    expect((body(d).s3 as { endpoint: string }).endpoint).toBe("https://s3.example.com");
  });
});

describe("hasSavedSecret", () => {
  it("is for the saved kind, and for SFTP the saved way of signing in", () => {
    expect(hasSavedSecret(savedS3, toDraft(savedS3))).toBe(true);
    expect(hasSavedSecret(savedS3, { ...toDraft(savedS3), kind: "sftp" })).toBe(false);
    const sftp: Offsite = { kind: "sftp", sftp: { ...emptySFTP, auth: "password" }, secret_set: true, version: 1 };
    expect(hasSavedSecret(sftp, { ...toDraft(sftp) })).toBe(true);
    expect(hasSavedSecret(sftp, { ...toDraft(sftp), sftp: { ...emptySFTP, auth: "key" } })).toBe(false);
    expect(hasSavedSecret(none, toDraft(none))).toBe(false);
  });
});

describe("ready", () => {
  it("lets none always be saved", () => {
    expect(ready(savedS3, { ...toDraft(savedS3), kind: "none" })).toBe(true);
  });
  it("needs the secret for a new target, not for a saved one", () => {
    const d = toDraft(none);
    d.kind = "s3";
    d.s3 = { endpoint: "https://s3.example.com", region: "", bucket: "epiak", prefix: "", access_key_id: "AKIAEXAMPLE", path_style: true };
    expect(ready(none, d)).toBe(false);
    expect(ready(none, { ...d, secret: "x" })).toBe(true);
    expect(ready(savedS3, toDraft(savedS3))).toBe(true);
  });
  it("needs the fingerprint for SFTP: no trust on first use", () => {
    expect(ready(none, sftpDraft({}, "pw"))).toBe(true);
    expect(ready(none, sftpDraft({ host_key_fingerprint: "" }, "pw"))).toBe(false);
    expect(ready(none, sftpDraft({}))).toBe(false);
  });
  it("does not take an empty port for 22", () => {
    expect(ready(none, sftpDraft({ port: null }, "pw"))).toBe(false);
  });
  it("lets SFTP be tried without a fingerprint, to read it", () => {
    expect(ready(none, sftpDraft({ host_key_fingerprint: "" }), true)).toBe(true);
    expect(ready(none, sftpDraft({ host: "", host_key_fingerprint: "" }), true)).toBe(false);
    expect(ready(none, { ...toDraft(none), kind: "none" }, true)).toBe(false);
  });
});

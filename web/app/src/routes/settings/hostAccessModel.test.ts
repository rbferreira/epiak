// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { accessBody, draftOf, emptyDraft, hostState, needsReauth, pasteLine, toggle, validPort, type Access, type AccessHost } from "./hostAccessModel";

const host = (over: Partial<AccessHost>): AccessHost => ({ name: "web1", host_key: "", host_key_type: "", effective_mode: "diagnose", ...over });

describe("hostAccessModel", () => {
  it("sends the key only when one was pasted", () => {
    const d = { ...emptyDraft(), name: " web ", user: "alex", hosts: ["web1"] };
    expect(accessBody(d)).toEqual({ name: "web", user: "alex", port: 22, mode: "diagnose", hosts: ["web1"] });
    expect(accessBody({ ...d, privateKey: " -----BEGIN… ", port: "2222" })).toMatchObject({ port: 2222, private_key: "-----BEGIN…" });
  });

  it("refuses a port that is not one, instead of turning it into 22", () => {
    expect(["22", " 2222 ", "65535"].map(validPort)).toEqual([true, true, true]);
    expect(["", "22x", "0", "65536", "-1", "2.5"].map(validPort)).toEqual([false, false, false, false, false, false]);
  });

  it("keeps the hosts chosen one by one", () => {
    expect(toggle([], "web2")).toEqual(["web2"]);
    expect(toggle(["web2"], "web1")).toEqual(["web1", "web2"]);
    expect(toggle(["web1", "web2"], "web1")).toEqual(["web2"]);
  });

  it("says what a host still needs", () => {
    expect(hostState(host({}))).toBe("approve_key");
    expect(hostState(host({ host_key: "SHA256:x" }))).toBe("test");
    expect(hostState(host({ host_key: "SHA256:x", tested_at: "2026-12-03T10:00:00Z" }))).toBe("ready");
  });

  it("gives the one line to paste on the host", () => {
    expect(pasteLine({ user: "alex", public_key: "ssh-ed25519 AAAA epiak" })).toBe(
      "install -d -m 700 -o alex ~alex/.ssh && echo 'ssh-ed25519 AAAA epiak' >> ~alex/.ssh/authorized_keys",
    );
  });

  it("asks for the password again only on the way to repair by itself", () => {
    expect(needsReauth(null, "repair_auto")).toBe(true);
    expect(needsReauth("repair_ask", "repair_auto")).toBe(true);
    expect(needsReauth("repair_auto", "repair_auto")).toBe(false);
    expect(needsReauth(null, "repair_ask")).toBe(false);
  });

  it("edits an access as it is", () => {
    const a: Access = { id: 1, name: "web", user: "alex", port: 22, mode: "repair_ask", public_key: "k", hosts: [host({})], version: 3 };
    expect(draftOf(a)).toEqual({ name: "web", user: "alex", port: "22", mode: "repair_ask", hosts: ["web1"], privateKey: "" });
  });
});

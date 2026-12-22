// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { Conflict } from "./Conflict";

afterEach(cleanup);

describe("Conflict", () => {
  it("never prints a secret that was typed, whatever the field holds", () => {
    const mine = { name: "nas2", password: "hunter2", secret: "s3cr3t", privateKey: "-----BEGIN KEY-----", secrets: { token: "abc123" }, version: 1 };
    const theirs = { name: "nas3", password: "", secret: "", privateKey: "", secrets: { token: "" }, version: 2 };
    const { container } = render(<Conflict mine={mine} theirs={theirs} label={(k) => k} onReload={() => {}} onOverwrite={() => {}} />);
    const text = container.textContent ?? "";
    for (const secret of ["hunter2", "s3cr3t", "BEGIN KEY", "abc123"]) expect(text).not.toContain(secret);
    expect(text).toContain("nas2");
    expect(text).toContain("form.conflict_secret");
  });
});

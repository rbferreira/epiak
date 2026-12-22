// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { Confirm } from "./Confirm";

afterEach(cleanup);

describe("Confirm", () => {
  it("announces an error as an alert", () => {
    render(<Confirm open title="Remove user alex?" action="Remove" error="It could not be removed." onConfirm={() => {}} onCancel={() => {}} />);
    expect(screen.getByRole("alert")).toHaveTextContent("It could not be removed.");
  });

  it("describes the action by what it takes with it, so a screen reader hears it after the title", () => {
    render(<Confirm open title="Remove user alex?" consequences={["Their sessions end.", "The audit log keeps what they did."]} action="Remove" danger onConfirm={() => {}} onCancel={() => {}} />);
    const dialog = screen.getByRole("dialog", { name: "Remove user alex?" });
    expect(dialog).toHaveAccessibleDescription("Their sessions end. The audit log keeps what they did.");
  });
});

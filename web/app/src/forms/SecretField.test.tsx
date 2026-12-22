// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { SecretField } from "./SecretField";

afterEach(cleanup);

function Host({ hasSecret, removable = true, error }: { hasSecret: boolean; removable?: boolean; error?: string }) {
  const [value, setValue] = useState<string | undefined>(undefined);
  return <SecretField label="Token" hint="Kept encrypted." error={error} hasSecret={hasSecret} removable={removable} value={value} onChange={setValue} />;
}

describe("SecretField", () => {
  it("puts the focus in the input it opens, and is described by its hint and its error", () => {
    render(<Host hasSecret={false} error="Too short." />);
    fireEvent.click(screen.getByRole("button", { name: /form.secret_set_one/ }));
    const input = screen.getByLabelText("Token");
    expect(input).toHaveFocus();
    expect(input).toBeInvalid();
    expect(input).toHaveAccessibleDescription("Kept encrypted. Too short.");
  });

  it("offers Cancel as soon as the input is open, even with nothing set to remove, and hands the focus back", () => {
    render(<Host hasSecret={false} />);
    const open = screen.getByRole("button", { name: /form.secret_set_one/ });
    fireEvent.click(open);
    fireEvent.click(screen.getByRole("button", { name: /common.cancel/ }));
    expect(screen.queryByLabelText("Token")).toBeNull();
    expect(screen.getByRole("button", { name: /form.secret_set_one/ })).toHaveFocus();
  });
});

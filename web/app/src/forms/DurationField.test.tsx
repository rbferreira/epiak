// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { DurationField } from "./fields";

afterEach(cleanup);

function Harness({ initial, onSubmit }: { initial: number; onSubmit?: (v: number) => void }) {
  const [value, setValue] = useState(initial);
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        onSubmit?.(value);
      }}
    >
      <DurationField label="Interval" value={value} onChange={setValue} />
      <button type="button" onClick={() => setValue(initial)}>
        Discard
      </button>
      <button type="button" onClick={() => setValue(300)}>
        Take theirs
      </button>
      <button type="submit">Save</button>
    </form>
  );
}

describe("DurationField", () => {
  it("updates on typing so pressing Enter submits the new value without blurring first", async () => {
    const onSubmit = vi.fn();
    const user = userEvent.setup();
    render(<Harness initial={60} onSubmit={onSubmit} />);
    const input = screen.getByLabelText("Interval");
    expect(input).toHaveValue("1m");

    await user.clear(input);
    await user.type(input, "90{Enter}");

    expect(onSubmit).toHaveBeenCalledWith(90);
    expect(input).toHaveValue("90");
  });

  it("normalises typed text on blur and reverts invalid text to the current value", async () => {
    const user = userEvent.setup();
    render(<Harness initial={60} />);
    const input = screen.getByLabelText("Interval");

    await user.clear(input);
    await user.type(input, "90");
    await user.tab();
    expect(input).toHaveValue("1m 30s");

    await user.click(input);
    await user.type(input, "x");
    expect(input).toHaveValue("1m 30sx");
    await user.tab();
    expect(input).toHaveValue("1m 30s");
  });

  it("follows external value changes such as Discard and Take theirs", async () => {
    const user = userEvent.setup();
    render(<Harness initial={60} />);
    const input = screen.getByLabelText("Interval");

    await user.clear(input);
    await user.type(input, "2m");
    expect(input).toHaveValue("2m");

    await user.click(screen.getByRole("button", { name: "Discard" }));
    expect(input).toHaveValue("1m");

    await user.click(screen.getByRole("button", { name: "Take theirs" }));
    expect(input).toHaveValue("5m");
  });

  it("reads an empty field or an em dash as zero and normalises to an em dash on blur", async () => {
    const onSubmit = vi.fn();
    const user = userEvent.setup();
    render(<Harness initial={60} onSubmit={onSubmit} />);
    const input = screen.getByLabelText("Interval");

    await user.clear(input);
    await user.keyboard("{Enter}");
    expect(onSubmit).toHaveBeenCalledWith(0);

    await user.tab();
    expect(input).toHaveValue("—");

    await user.clear(input);
    await user.type(input, "2m");
    await user.clear(input);
    await user.type(input, "—{Enter}");
    expect(onSubmit).toHaveBeenLastCalledWith(0);
  });
});

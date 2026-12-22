// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { Segmented } from "./Segmented";

afterEach(cleanup);

describe("Segmented", () => {
  it("leaves a way in by keyboard when the value is none of the options", () => {
    render(
      <Segmented
        label="period"
        value="gone"
        onChange={() => undefined}
        options={[
          { value: "1h", label: "1 h" },
          { value: "1d", label: "1 d" },
        ]}
      />,
    );
    const stops = screen.getAllByRole("radio").filter((r) => r.tabIndex === 0);
    expect(stops).toHaveLength(1);
    expect(stops[0]).toHaveTextContent("1 h");
  });
});

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { BulkConfirm } from "./BulkConfirm";
import type { BulkPlan } from "./bulk-plan";

afterEach(cleanup);

describe("BulkConfirm", () => {
  it("announces an error as an alert", () => {
    const plan = { action: "disable", dry_run: true, applied: false, items: [], apply: 0, skip: 0 } as BulkPlan;
    render(<BulkConfirm plan={plan} error="It could not be applied." onConfirm={() => {}} onCancel={() => {}} />);
    expect(screen.getByRole("alert")).toHaveTextContent("It could not be applied.");
  });
});

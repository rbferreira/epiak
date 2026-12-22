// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import type { ProposalBody } from "../api/agent";
import { Turns } from "./AgentTurn";
import type { Turn } from "./agentModel";

afterEach(cleanup);

const body = (state: ProposalBody["state"]): ProposalBody => ({ host: "web1", problem: "disk", commands: [], state });
const turn = (seq: number): Turn => ({ kind: "agent", seq, startedAt: "2026-12-22T10:00:00Z", closedAt: null, steps: [], proposal: { seq, at: "2026-12-22T10:00:00Z", body: body("waiting") } });

describe("Turns", () => {
  it("says a failed decision on the card it was about, and only there", () => {
    render(<Turns turns={[turn(3), turn(6)]} name="Epibot" canRun onDecide={() => {}} deciding={{ seq: 3, pending: false, error: "no longer waiting" }} />);
    expect(screen.getAllByRole("alert")).toHaveLength(1);
    const cards = screen.getAllByRole("region");
    expect(cards[0]).toHaveTextContent("no longer waiting");
    expect(cards[1]).not.toHaveTextContent("no longer waiting");
  });
});

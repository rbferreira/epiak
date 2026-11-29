// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { canAsk, labelsText, reviewParts } from "./askPromqlModel";

describe("reviewParts", () => {
  it("takes the instructions and the user message, whatever the order", () => {
    const req = {
      model: "m",
      messages: [
        { role: "user", content: "# Question\n\nhow full?" },
        { role: "system", content: "Reply with one JSON object." },
      ],
    };
    expect(reviewParts(req)).toEqual({ system: "Reply with one JSON object.", user: "# Question\n\nhow full?" });
  });

  it("is empty when the request has no such message", () => {
    expect(reviewParts({ model: "m", messages: [] })).toEqual({ system: "", user: "" });
  });
});

describe("labelsText", () => {
  it("writes labels sorted, as PromQL writes them", () => {
    expect(labelsText({ host: "nas-01", __name__: "up", job: "node" })).toBe('{__name__="up", host="nas-01", job="node"}');
  });

  it("writes an empty set as braces", () => {
    expect(labelsText({})).toBe("{}");
  });
});

describe("canAsk", () => {
  it("shows the box only when the feature is on and the person may operate", () => {
    expect(canAsk(true, true)).toBe(true);
    expect(canAsk(true, false)).toBe(false);
    expect(canAsk(false, true)).toBe(false);
    expect(canAsk(undefined, true)).toBe(false);
  });
});

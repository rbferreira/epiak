// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { emptyMore, moreBody, moreFrom } from "./ChannelKinds";

describe("moreBody", () => {
  it("sends an email channel's fields, the recipients as a list and an empty port as the default", () => {
    const v = { ...emptyMore, host: " smtp.example.com ", to: "ops@example.com, me@example.com;you@example.com", from: "epiak@example.com" };
    expect(moreBody("email", v)).toEqual({
      host: "smtp.example.com",
      port: 0,
      security: "starttls",
      username: "",
      from: "epiak@example.com",
      to: ["ops@example.com", "me@example.com", "you@example.com"],
    });
  });

  it("sends the secret only when typed, and an empty one to remove it", () => {
    expect(moreBody("ntfy", { ...emptyMore, topic: "alerts" })).toEqual({ url: "", topic: "alerts" });
    expect(moreBody("ntfy", { ...emptyMore, topic: "alerts", secret: "" })).toEqual({ url: "", topic: "alerts", secret: "" });
  });

  it("sends nothing but the webhook address for Discord and Slack", () => {
    expect(moreBody("discord", { ...emptyMore, host: "x", secret: "https://discord.example.com/api/webhooks/1/abc" })).toEqual({
      secret: "https://discord.example.com/api/webhooks/1/abc",
    });
    expect(moreBody("slack", emptyMore)).toEqual({});
  });
});

describe("moreFrom", () => {
  it("reads a channel back into the form", () => {
    expect(moreFrom({ host: "smtp.example.com", port: 465, security: "tls", to: ["a@example.com", "b@example.com"] })).toMatchObject({
      port: "465",
      security: "tls",
      to: "a@example.com, b@example.com",
    });
  });
});

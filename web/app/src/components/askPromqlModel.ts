// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The pure rules of "Ask in plain language" (spec 072), kept apart from the component so Vitest can
// check them.

export interface ChatMessage {
  role: string;
  content: string;
}

// ChatRequest is the request a question sends, as the API shows it: the same bytes the model gets.
export interface ChatRequest {
  model: string;
  messages: ChatMessage[];
}

export interface PromQLCheck {
  series: number;
  sample: Record<string, string>[];
  error?: string;
}

// Suggestion is a checked query the model proposed, kept by the API for an hour under its token.
export interface Suggestion {
  token: string;
  query: string;
  model: string;
  check: PromQLCheck;
  request: ChatRequest;
}

// reviewParts splits the request into what the review shows: the fixed instructions and the message
// that carries the question and the names. Anything else in the request is shown as it is.
export function reviewParts(req: ChatRequest): { system: string; user: string } {
  const system = req.messages.find((m) => m.role === "system")?.content ?? "";
  const user = req.messages.find((m) => m.role === "user")?.content ?? "";
  return { system, user };
}

// labelsText writes one series' labels as PromQL would: name="value", sorted by name.
export function labelsText(labels: Record<string, string>): string {
  const pairs = Object.keys(labels)
    .sort()
    .map((k) => `${k}="${labels[k]}"`);
  return pairs.length > 0 ? `{${pairs.join(", ")}}` : "{}";
}

// canAsk is whether the box is shown: the feature is on with a provider, and the person may operate.
export function canAsk(featureOn: boolean | undefined, operator: boolean): boolean {
  return featureOn === true && operator;
}

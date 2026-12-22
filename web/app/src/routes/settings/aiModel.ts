// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The pure rules of Settings › AI (spec 010), kept apart from the screen so Vitest can check them.

export type Kind = "ollama" | "openai";

export interface Provider {
  kind: Kind;
  base_url: string;
  model: string;
  key_set: boolean;
  version: number;
}

export interface Feature {
  feature: "probable_cause" | "incident_summary" | "draft_rewrite" | "health_summary" | "promql_assist" | "agent";
  enabled: boolean;
  model: string;
  raw_metrics: boolean;
  version: number;
}

export interface FeatureUsage {
  feature: string;
  calls: number;
  failed: number;
  skipped: number;
  tokens_in: number;
  tokens_out: number;
}

export const ollamaDefault = "http://localhost:11434/v1";

// switchState says what a feature's switch may do: nothing without a provider; switching on only
// after its request was shown (FR-006); switching off always.
export function switchState(provider: Provider | null, f: Feature, previewed: boolean): "no_provider" | "needs_preview" | "ready" {
  if (f.enabled) return "ready";
  if (!provider) return "no_provider";
  return previewed ? "ready" : "needs_preview";
}

// totals adds up a month of usage.
export function totals(rows: FeatureUsage[]): FeatureUsage {
  const out: FeatureUsage = { feature: "total", calls: 0, failed: 0, skipped: 0, tokens_in: 0, tokens_out: 0 };
  for (const r of rows) {
    out.calls += r.calls;
    out.failed += r.failed;
    out.skipped += r.skipped;
    out.tokens_in += r.tokens_in;
    out.tokens_out += r.tokens_out;
  }
  return out;
}

// providerBody is what the provider form sends: the key only when typed or removed. A local model
// takes none, so switching to one (`was` is the kind stored now) drops the stored key: the server
// asks for a new key for a new address otherwise, and the screen has no field to type it in. A
// provider that already was local keeps whatever key it has.
export function providerBody(d: { kind: Kind; base_url: string; model: string; key?: string }, was?: Kind): Record<string, string> {
  const out: Record<string, string> = { kind: d.kind, base_url: d.base_url.trim(), model: d.model.trim() };
  if (d.kind === "ollama" && was !== undefined && was !== "ollama") out.key = "";
  else if (d.key !== undefined) out.key = d.key;
  return out;
}

// pretty shows a request body as indented JSON, the way a person reads it; what is sent is the same
// object.
export function pretty(request: unknown): string {
  return JSON.stringify(request, null, 2);
}

// CapStatus is the monthly token cap against this month's use (spec 015).
export interface CapStatus {
  monthly_tokens: number; // 0: no cap
  used: number;
  percent: number;
  state: "none" | "ok" | "warning" | "reached";
  month: string;
  resets_at: string;
  version: number;
}

// capFill is how much of the meter is filled, 0 to 100, and where its 80% tick is.
export const capWarnAt = 80;
export function capFill(c: Pick<CapStatus, "monthly_tokens" | "percent">): number {
  return c.monthly_tokens > 0 ? Math.max(0, Math.min(100, c.percent)) : 0;
}

// capBody is what the cap form sends: an empty or negative field is no cap, a fraction is cut.
export function capBody(v: number | null): { monthly_tokens: number } {
  return { monthly_tokens: v === null || !Number.isFinite(v) || v < 0 ? 0 : Math.floor(v) };
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Plans (spec 114, ADR-0023): one kind of action on one or up to 500 objects, read from
// GET /plans/{id}, decided once through POST /plans/{id}/decide, and stopped through
// POST /plans/{id}/stop.
import { get, post } from "./client";

export type PlanRisk = "read" | "own" | "change" | "alone";

export type PlanState = "waiting" | "running" | "done" | "stopped" | "interrupted" | "declined" | "expired";

export type ItemState = "waiting" | "running" | "done" | "failed" | "skipped" | "left" | "unknown";

export interface PlanDetail {
  code: string;
  params?: Record<string, string>;
}

export interface PlanChange {
  field: string;
  before: unknown;
  after: unknown;
}

export interface PlanItem {
  n: number;
  name: string;
  args: Record<string, unknown>;
  version?: string;
  changes: PlanChange[];
  chosen: boolean;
  state: ItemState;
  detail?: PlanDetail | null;
  at?: string | null;
  // A secret the action just created (for example a token), sent once to the approver.
  made?: unknown;
}

export interface PlanSecret {
  field: string;
  needed: boolean;
}

export interface Plan {
  id: number;
  conversation_id?: number;
  agent: string;
  action: string;
  says?: string;
  risk: PlanRisk;
  note: string;
  secrets: PlanSecret[];
  state: PlanState;
  detail?: PlanDetail | null;
  created_at: string;
  expires_at: string;
  decided_at?: string | null;
  decided_by?: string;
  decided_in?: string;
  items: PlanItem[];
  undo?: boolean; // it can be put back now
}

export interface PlanDecision {
  approve: boolean;
  left?: number[];
  secrets?: Record<string, string>;
}

export const planQueryKey = (id: number) => ["plan", id] as const;

export const getPlan = (id: number) => get<Plan>(`/plans/${id}`);

export const decidePlan = (id: number, decision: PlanDecision) => post(`/plans/${id}/decide`, decision);

export const stopPlan = (id: number) => post(`/plans/${id}/stop`);

export const undoPlan = (id: number) => post(`/plans/${id}/undo`);

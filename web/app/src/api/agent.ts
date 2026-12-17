// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The agent's conversations (spec 109, contracts/rest.md): the shapes the API answers with and the
// one query that says whether an agent is on at all.
import { useQuery } from "@tanstack/react-query";
import { get } from "./client";

export interface AgentInfo {
  on: boolean;
  name?: string;
  suggestions?: string[];
  can_run?: boolean;
  hosts?: number;
}

export interface Conversation {
  id: number;
  title: string;
  subject_incident?: number | null;
  subject_host?: string | null;
  agent: string;
  state: "idle" | "working";
  created_at: string;
  updated_at: string;
}

export type CommandClass = "read" | "safe_repair" | "needs_person" | "never";

export interface Fact {
  ref: string;
  text: string;
  to?: string;
}

export interface AgentAsk {
  question?: string;
  choices?: string[];
}

export interface AgentBody {
  text?: string;
  conclusion?: string;
  check_first?: string;
  facts?: Fact[];
  asks?: AgentAsk | string[];
  dropped?: number;
}

// ChangeState is where a change to Epiak the agent asked for stands (spec 113).
export type ChangeState = "waiting" | "approved" | "done" | "failed" | "declined" | "expired";

// ToolBody is what the agent consulted, or, with change set, a change to Epiak it asked for: what
// is then the change in Epiak's own words, as the person approves it.
export interface ToolBody {
  name: string;
  what: string;
  ok: boolean;
  summary?: string;
  change?: ChangeState;
  plan?: number;
}

export interface CommandBody {
  host: string;
  command: string;
  reason?: string;
  class: CommandClass;
  ran: boolean;
  exit?: number;
  output?: string;
  cut?: number;
  refused?: string;
}

export interface ProposalCommand {
  command: string;
  what?: string;
  class: CommandClass;
}

export interface Outcome {
  command: string;
  exit: number;
  output?: string;
}

export type ProposalState = "waiting" | "approved" | "rejected" | "ran" | "failed" | "refused";

export interface ProposalBody {
  host: string;
  problem: string;
  commands: ProposalCommand[];
  expect?: string;
  risk?: string;
  state: ProposalState;
  refused?: string;
  outcome?: Outcome[];
  recovered?: boolean;
}

export interface NoteBody {
  code: string;
  text: string;
}

interface Base {
  seq: number;
  at: string;
  // The tokens this entry cost, when the server counts them.
  tokens_in?: number;
  tokens_out?: number;
}

export type Entry =
  | (Base & { role: "person"; body: { text: string } })
  | (Base & { role: "agent"; body: AgentBody })
  | (Base & { role: "tool"; body: ToolBody })
  | (Base & { role: "command"; body: CommandBody })
  | (Base & { role: "proposal"; body: ProposalBody })
  | (Base & { role: "note"; body: NoteBody });

export interface Doing {
  kind: "model" | "consult" | "run" | "repair" | "act";
  what?: string;
}

export interface ConversationView {
  conversation: Conversation;
  entries: Entry[];
  doing: Doing | null;
}

export const agentKey = ["agent"] as const;

// useAgent says whether an agent plugin is on, and its name. An answer that is not `on` (or no
// answer) means there is no such place, no route, nothing.
export function useAgent() {
  return useQuery({
    queryKey: agentKey,
    queryFn: async (): Promise<AgentInfo> => {
      try {
        return await get<AgentInfo>("/agent");
      } catch {
        return { on: false };
      }
    },
    staleTime: 30_000,
  });
}

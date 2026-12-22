// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Epibot's learning mode (spec 115, ADR-0024): what Epibot wrote in its notebook, the nights it
// studied, what would be sent, and the settings of the learning mode.
import { del, get, patch, post, put } from "./client";
import type { PlanState } from "./plans";

export type NoteKind = "fact" | "pattern";
export type NoteState = "tentative" | "settled" | "archived";
export type NoteAuthor = "agent" | "person";
export type WhyArchived = "night" | "joined" | "subject_gone" | "pattern_absent" | "not_seen";
export type SourceKind = "incident" | "check" | "host" | "knowledge";

export interface NoteSource {
  kind: SourceKind;
  ref: string;
  day: string;
  name?: string;
}

export interface Note {
  id: number;
  subject: string;
  subject_name?: string;
  text: string;
  kind: NoteKind;
  state: NoteState;
  written_by: NoteAuthor;
  pinned: boolean;
  confirmed_by?: string;
  confirmed_at?: string;
  seen: number;
  first_seen?: string;
  last_seen?: string;
  every_s?: number;
  why_archived?: WhyArchived;
  archived_at?: string;
  updated_at: string;
  version: number;
  sources?: NoteSource[];
}

export interface NoteCounts {
  tentative: number;
  settled: number;
  archived: number;
}

export interface NotesResponse {
  notes: Note[];
  counts: NoteCounts;
}

export interface CreateNoteInput {
  subject: string;
  kind: NoteKind;
  text: string;
}

export interface PatchNoteInput {
  text?: string;
  pinned?: boolean;
}

export type NightKind = "night" | "general" | "now";
export type NightState = "done" | "partial" | "failed" | "missed" | "undone";

export const NIGHT_REASONS = [
  "off",
  "late",
  "no_agent",
  "agent_cannot_study",
  "feature_off",
  "plugin_unreadable",
  "model_unreadable",
  "model_failed",
  "token_ceiling",
  "cap_reached",
  "archives_over_quarter",
] as const;

export type NightWhy = (typeof NIGHT_REASONS)[number];

export interface NightCounts {
  added: number;
  joined: number;
  corrected: number;
  archived: number;
  refused: number;
  skipped: number;
}

export interface Night {
  id: number;
  kind: NightKind;
  state: NightState;
  why?: NightWhy;
  due_at?: string; // none for a study asked for by hand
  started_at?: string;
  ended_at: string;
  tokens: number;
  counts: NightCounts;
  undone_by?: string;
  undone_at?: string;
  can_undo: boolean;
}

export type WhyNotStudy = "no_agent" | "agent_cannot_study" | "feature_off";

export interface NightsResponse {
  nights: Night[];
  studying: boolean;
  next: string | null;
  can_study: boolean;
  why_not: WhyNotStudy | null;
}

export interface StudyPreview {
  material: string;
  bytes: number;
  groups: number;
}

// Proposal is a card of the weekly study: it belongs to nobody, and any operator decides it.
export interface Proposal {
  id: number;
  action: string;
  says: string;
  state: PlanState;
  items: number;
  created_at: string;
  expires_at: string;
  decided_by?: string;
}

export interface ProposalsResponse {
  proposals: Proposal[];
  waiting: number;
}

export interface LearningSettings {
  enabled: boolean;
  hour: number;
  weekday: number;
  max_tokens: number;
  guidance: string;
  version: number;
}

export type LearningSettingsBody = Omit<LearningSettings, "version">;

export const notesQueryKey = ["agent-notes"] as const;
export const nightsQueryKey = ["agent-nights"] as const;
export const proposalsQueryKey = ["agent-proposals"] as const;
export const learningSettingsKey = ["settings", "agent-learning"] as const;

export function listNotes(params?: { state?: NoteState; subject?: string }): Promise<NotesResponse> {
  const q = new URLSearchParams();
  if (params?.state) q.set("state", params.state);
  if (params?.subject) q.set("subject", params.subject);
  const qs = q.toString();
  return get<NotesResponse>(qs ? `/agent/notes?${qs}` : "/agent/notes");
}

export function createNote(input: CreateNoteInput): Promise<Note> {
  return post<Note>("/agent/notes", input);
}

export function updateNote(id: number, body: PatchNoteInput, version: number): Promise<Note> {
  return patch<Note>(`/agent/notes/${id}`, body, { ifMatch: version });
}

export function deleteNote(id: number): Promise<unknown> {
  return del(`/agent/notes/${id}`);
}

// version is the one the person read; an archived note is brought back by confirming it.
export function confirmNote(id: number, version: number): Promise<Note> {
  return post<Note>(`/agent/notes/${id}/confirm`, undefined, { ifMatch: version });
}

export function listNights(): Promise<NightsResponse> {
  return get<NightsResponse>("/agent/nights");
}

export function studyNow(): Promise<unknown> {
  return post("/agent/nights");
}

export function undoNight(id: number): Promise<unknown> {
  return post(`/agent/nights/${id}/undo`);
}

export function listProposals(): Promise<ProposalsResponse> {
  return get<ProposalsResponse>("/agent/proposals");
}

export function getStudyPreview(): Promise<StudyPreview> {
  return get<StudyPreview>("/agent/nights/preview");
}

export function getLearningSettings(): Promise<LearningSettings> {
  return get<LearningSettings>("/settings/agent-learning");
}

export function saveLearningSettings(body: LearningSettingsBody, version: number): Promise<LearningSettings> {
  return put<LearningSettings>("/settings/agent-learning", body, { ifMatch: version });
}

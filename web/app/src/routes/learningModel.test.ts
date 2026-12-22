// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { NIGHT_REASONS, type Note } from "../api/learning";
import en from "../locales/en.json";
import ptBR from "../locales/pt-BR.json";
import {
  describeSubject,
  filterNotes,
  formatEvery,
  formatShortDay,
  groupNotes,
  nightCountParts,
  noteViewCounts,
  prettyMaterial,
  queryStateForView,
  sourceLink,
  validateLearningDraft,
} from "./learningModel";

const makeNote = (over: Partial<Note>): Note => ({
  id: 1,
  subject: "host:web1",
  subject_name: "web1",
  text: "Backups run at 02:00 on Sunday.",
  kind: "pattern",
  state: "settled",
  written_by: "agent",
  pinned: false,
  seen: 3,
  last_seen: "2026-12-13",
  updated_at: "2026-12-14T03:05:00Z",
  version: 1,
  ...over,
});

describe("groupNotes", () => {
  it("puts installation first, sorts other subjects alphabetically, and puts pinned notes first inside a group", () => {
    const notes: Note[] = [
      makeNote({ id: 1, subject: "host:web2", subject_name: "web2", updated_at: "2026-12-10T03:00:00Z" }),
      makeNote({ id: 2, subject: "host:db1", subject_name: "db1", updated_at: "2026-12-12T03:00:00Z" }),
      makeNote({ id: 3, subject: "installation", subject_name: "", text: "Maintenance runs on Sundays." }),
      makeNote({ id: 4, subject: "host:db1", subject_name: "db1", pinned: true, updated_at: "2026-12-09T03:00:00Z" }),
      makeNote({ id: 5, subject: "check:12", subject_name: "api/http" }),
    ];

    const groups = groupNotes(notes);
    expect(groups.map((g) => g.subject)).toEqual(["installation", "check:12", "host:db1", "host:web2"]);
    expect(groups[2]?.notes.map((n) => n.id)).toEqual([4, 2]);
  });

  it("marks subjects whose host or check is gone without producing a link", () => {
    expect(describeSubject("host:web1", "web1")).toEqual({ kind: "host", name: "web1", to: "/hosts/web1", gone: false });
    expect(describeSubject("host:retired1", "")).toEqual({ kind: "host", name: "retired1", to: null, gone: true });
    expect(describeSubject("check:42", "git1/http")).toEqual({ kind: "check", name: "git1/http", to: "/checks/42", gone: false });
    expect(describeSubject("check:42", "")).toEqual({ kind: "check", name: "42", to: null, gone: true });
    expect(describeSubject("installation", "")).toEqual({ kind: "installation", name: "", to: null, gone: false });
    expect(describeSubject("label:env=prod", "")).toEqual({ kind: "label", name: "env=prod", to: null, gone: false });
  });
});

describe("filterNotes", () => {
  const list: Note[] = [
    makeNote({
      id: 1,
      subject: "host:git1",
      subject_name: "git1",
      text: "Drops briefly during Sunday backup of nas1.",
      sources: [{ kind: "incident", ref: "18", day: "2026-12-13", name: "Backup window" }],
    }),
    makeNote({
      id: 2,
      subject: "installation",
      subject_name: "",
      text: "Office network restarts at 04:00.",
      confirmed_by: "ana",
    }),
  ];

  it("matches note text, subject name, installation label, author, and source name", () => {
    expect(filterNotes(list, "", "The installation")).toHaveLength(2);
    expect(filterNotes(list, "nas1", "The installation").map((n) => n.id)).toEqual([1]);
    expect(filterNotes(list, "git1", "The installation").map((n) => n.id)).toEqual([1]);
    expect(filterNotes(list, "Backup window", "The installation").map((n) => n.id)).toEqual([1]);
    expect(filterNotes(list, "installation", "The installation").map((n) => n.id)).toEqual([2]);
    expect(filterNotes(list, "ana", "The installation").map((n) => n.id)).toEqual([2]);
    expect(filterNotes(list, "unrelated", "The installation")).toEqual([]);
  });
});

describe("views, sources, dates and periods", () => {
  it("computes counter totals and maps view to API state", () => {
    expect(noteViewCounts({ settled: 4, tentative: 2, archived: 3 })).toEqual({ all: 6, settled: 4, tentative: 2, archived: 3 });
    expect(queryStateForView("all")).toBeUndefined();
    expect(queryStateForView("settled")).toBe("settled");
    expect(queryStateForView("tentative")).toBe("tentative");
    expect(queryStateForView("archived")).toBe("archived");
  });

  it("links incidents, knowledge, hosts and checks, and marks gone host/check sources", () => {
    expect(sourceLink({ kind: "incident", ref: "15", day: "2026-12-13" })).toEqual({ to: "/incidents/15", id: "15", gone: false });
    expect(sourceLink({ kind: "incident", ref: "incident:15", day: "2026-12-13" })).toEqual({ to: "/incidents/15", id: "15", gone: false });
    expect(sourceLink({ kind: "knowledge", ref: "7", day: "2026-12-13", name: "Backup runbook" })).toEqual({ to: "/knowledge/7", id: "7", gone: false });
    expect(sourceLink({ kind: "host", ref: "web1", day: "2026-12-13", name: "web1" })).toEqual({ to: "/hosts/web1", id: "web1", gone: false });
    expect(sourceLink({ kind: "host", ref: "old1", day: "2026-12-13", name: "" })).toEqual({ to: null, id: "old1", gone: true });
    expect(sourceLink({ kind: "check", ref: "9", day: "2026-12-13", name: "" })).toEqual({ to: null, id: "9", gone: true });
  });

  it("formats bare dates without shifting the day across time zones", () => {
    const out = formatShortDay("2026-12-13", "en", "America/Sao_Paulo", Date.parse("2026-12-17T12:00:00Z"));
    expect(out).toMatch(/13/);
    expect(out).toMatch(/Dec/);
  });

  it("formats repeating periods and night count summaries", () => {
    expect(formatEvery(undefined)).toBeNull();
    expect(formatEvery(604_800)).toEqual({ key: "learning.every_week" });
    expect(formatEvery(86_400)).toEqual({ key: "learning.every_day" });
    expect(formatEvery(3600)).toEqual({ key: "learning.every_hour" });
    expect(formatEvery(3 * 86_400)).toEqual({ key: "learning.every_days", count: 3 });

    expect(nightCountParts({ added: 2, joined: 0, corrected: 1, archived: 0, refused: 0, skipped: 0 })).toEqual([
      { key: "learning.night_added", count: 2 },
      { key: "learning.night_corrected", count: 1 },
    ]);
    expect(nightCountParts({ added: 0, joined: 0, corrected: 0, archived: 0, refused: 0, skipped: 0 })).toEqual([]);
  });

  it("validates learning settings bounds and formats preview JSON", () => {
    expect(validateLearningDraft({ hour: 3, weekday: 0, max_tokens: 200_000, guidance: "" })).toEqual({});
    expect(validateLearningDraft({ hour: 3, weekday: 0, max_tokens: null, guidance: "" })).toEqual({ max_tokens: "form.required" });
    expect(validateLearningDraft({ hour: 24, weekday: 7, max_tokens: 5_000, guidance: "a".repeat(2001) })).toEqual({
      hour: "learning.err_hour",
      weekday: "learning.err_weekday",
      max_tokens: "learning.err_max_tokens",
      guidance: "learning.err_guidance",
    });
    expect(prettyMaterial('{"group":1}')).toBe('{\n  "group": 1\n}');
    expect(prettyMaterial("plain text")).toBe("plain text");
  });
});

describe("learning catalogs", () => {
  const enCat = en as Record<string, string>;
  const ptCat = ptBR as Record<string, string>;

  it("gives every night reason a plain-language sentence in both en and pt-BR", () => {
    for (const reason of NIGHT_REASONS) {
      const key = `learning.night_why.${reason}`;
      expect(enCat[key], `en missing ${key}`).toBeTruthy();
      expect(ptCat[key], `pt-BR missing ${key}`).toBeTruthy();
      if (!reason.includes("_")) continue; // "off" and "late" are words too
      expect(enCat[key]).not.toContain(reason);
      expect(ptCat[key]).not.toContain(reason);
    }
  });

  it("includes all required server audit labels in both languages", () => {
    const required = [
      "audit.action.agent_note.create",
      "audit.action.agent_note.update",
      "audit.action.agent_note.confirm",
      "audit.action.agent_note.delete",
      "audit.action.agent_night.undo",
      "audit.action.agent_night.run",
      "audit.action.settings.agent_learning",
    ];
    for (const key of required) {
      expect(enCat[key], `en missing ${key}`).toBeTruthy();
      expect(ptCat[key], `pt-BR missing ${key}`).toBeTruthy();
    }
  });
});

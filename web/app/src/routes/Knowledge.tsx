// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import { ApiError, get, post, upload } from "../api/client";
import { gist, subjectWords, types, useSummary, type Entry, type EntryInput } from "../api/knowledge";
import { can, useMe } from "../api/session";
import { EntryForm } from "../components/EntryForm";
import { ago, formatTime, useTimeZone } from "../components/Time";
import { useNow } from "../components/useNow";
import { Confirm } from "../forms/Confirm";
import s from "../components/Knowledge.module.css";
import sw from "../components/Switch.module.css";
import fs from "../forms/Forms.module.css";
import f from "./Form.module.css";
import { GroupHead, RowMenu, ViewCounters, type MenuItem } from "./settings/ListParts";
import c from "./settings/Lists.module.css";
import k from "./KnowledgeList.module.css";
import {
  about,
  authorOf,
  groupsFor,
  isKnowledgeView,
  openOn,
  pickAll,
  statusOf,
  toggle,
  viewCounts,
  whenOf,
  type KnowledgeView,
} from "./knowledgeModel";

interface Page {
  entries: Entry[];
  total: number;
  total_capped?: boolean; // total is a lower bound: a search with more matches than it counts (spec 073)
}

interface ImportDiff {
  hash: string;
  added: { id: number | null; type: string; title: string }[];
  changed: { id: number; title: string; fields: string[] }[];
  unchanged: number;
  ignored: number;
}

const PAGE = 100;
const MAX = 200; // what the API gives in one page

// Knowledge is the knowledge screen as a list of things (spec 084, after spec 009 and 023): the
// drafts Epiak wrote and nobody has confirmed, the library of what the team knows, and everything.
// It opens on the drafts while there are any; the view, the words and the type are in the link.
export default function Knowledge() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const now = useNow();
  const qc = useQueryClient();
  const me = useMe().data;
  const operator = can(me, "operator");
  const id = useId();
  const [params, setParams] = useSearchParams();
  const summaryQuery = useSummary(true);
  const summary = summaryQuery.data;
  // The old ?tab=review is the drafts.
  const asked = params.get("view") ?? (params.get("tab") === "review" ? "drafts" : null);
  // Without the counts to choose from (they failed), the library: the screen must not wait for them for ever.
  const view: KnowledgeView | null = isKnowledgeView(asked) ? asked : summary ? openOn(summary) : summaryQuery.isError ? "library" : null;
  const words = params.get("q") ?? "";
  const type = types.find((x) => x === params.get("type")) ?? "";
  // The drafts view loads what one discard can take, so "select every draft" is every draft (up to
  // MAX); the other views load a page and more on request.
  const [more, setMore] = useState<number | null>(null);
  const [adding, setAdding] = useState(false);
  const [picked, setPicked] = useState<Set<number>>(new Set());
  const [asking, setAsking] = useState<Entry[] | null>(null);
  const set = (next: Record<string, string>) => {
    setParams(
      (p) => {
        const n = new URLSearchParams(p);
        n.delete("tab");
        for (const [k, v] of Object.entries(next)) {
          if (v) n.set(k, v);
          else n.delete(k);
        }
        return n;
      },
      { replace: true },
    );
    setMore(null);
    setPicked(new Set());
  };

  const limit = more ?? (view === "drafts" ? MAX : PAGE);
  const query = new URLSearchParams({ status: view ? statusOf(view) : "confirmed", limit: String(Math.min(limit, MAX)) });
  if (words) query.set("q", words);
  if (type) query.set("type", type);
  const list = useQuery({ queryKey: ["knowledge", "list", query.toString()], queryFn: () => get<Page>("/knowledge?" + query), enabled: view !== null });
  const entries = list.data?.entries ?? [];
  const groups = view ? groupsFor(view, entries) : [];
  const counts = summary ? viewCounts(summary) : null;
  const drafting = view === "drafts";
  const canPick = operator && drafting;

  const create = useMutation({
    mutationFn: (input: EntryInput) => post<Entry>("/knowledge", input),
    onSuccess: () => {
      setAdding(false);
      void qc.invalidateQueries({ queryKey: ["knowledge"] });
    },
  });
  const discard = useMutation({
    mutationFn: (ids: number[]) => post<{ discarded: number[]; skipped: { id: number; reason: string }[] }>("/knowledge/discard", { ids }),
    onSuccess: () => {
      setAsking(null);
      setPicked(new Set());
      void qc.invalidateQueries({ queryKey: ["knowledge"] });
    },
  });
  const status = useMutation({
    mutationFn: ({ entry, action }: { entry: Entry; action: "archive" | "restore" }) => post<Entry>(`/knowledge/${entry.id}/${action}`, undefined, { ifMatch: entry.version }),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["knowledge"] }),
  });
  const failure = (status.error ?? create.error) as Error | null;
  const subject = (x: string) => subjectWords(t, x);

  const ids = entries.map((e) => e.id);
  const allPicked = ids.length > 0 && ids.every((x) => picked.has(x));
  const behind = list.data ? Math.max(0, list.data.total - entries.length) : 0; // drafts past what one step takes
  const filtered = words !== "" || type !== "";
  const cols = canPick ? 4 : 3;

  return (
    <div className={s.page}>
      <header>
        <h1>{t("knowledge.title")}</h1>
        <p className={s.lead}>{t("knowledge.lead")}</p>
      </header>

      <ViewCounters<KnowledgeView>
        label={t("knowledge.views")}
        view={view}
        onChoose={(v) => set({ view: v })}
        views={[
          { view: "drafts", label: t("knowledge.view_drafts"), count: counts?.drafts, alert: true, context: t("knowledge.ctx_drafts") },
          { view: "library", label: t("knowledge.view_library"), count: counts?.library, context: t("knowledge.ctx_library") },
          { view: "all", label: t("knowledge.view_all"), count: counts?.all, context: summary ? t("knowledge.ctx_archived", { count: summary.archived }) : "" },
        ]}
      />

      <div className={c.tools}>
        <Search key={words} words={words} onSearch={(q) => set({ q })} />
        <div className={s.field}>
          <label htmlFor={id + "type"}>{t("knowledge.form.type")}</label>
          <select id={id + "type"} value={type} onChange={(e) => set({ type: e.target.value })}>
            <option value="">{t("knowledge.any_type")}</option>
            {types.map((ty) => (
              <option key={ty} value={ty}>
                {t("knowledge.type." + ty)}
              </option>
            ))}
          </select>
        </div>
        {operator && !adding && (
          <button type="button" className={`${s.secondary} ${k.toolEnd}`} onClick={() => setAdding(true)}>
            {t("knowledge.write")}
          </button>
        )}
      </div>

      {adding && (
        <div className={s.panel}>
          <div className={s.newEntry}>
            <EntryForm
              initial={{ type: "note", title: "", body: "", fields: {}, subjects: [], incidents: [] }}
              offered={[]}
              confirming
              submitLabel={t("knowledge.save")}
              busy={create.isPending}
              error={create.error ? (create.error as Error).message : undefined}
              onSubmit={(input) => create.mutate(input)}
              onCancel={() => setAdding(false)}
            />
          </div>
        </div>
      )}

      {canPick && picked.size > 0 && (
        <div className={k.selection} role="region" aria-label={t("knowledge.selection")}>
          <span>{behind > 0 ? t("knowledge.picked_partial", { picked: picked.size, total: list.data?.total ?? 0 }) : t("knowledge.picked", { count: picked.size })}</span>
          <button type="button" className={`${f.secondary} ${fs.danger}`} onClick={() => setAsking(entries.filter((e) => picked.has(e.id)))}>
            {t("knowledge.discard_many", { count: picked.size })}
          </button>
          <button type="button" className={s.plain} onClick={() => setPicked(new Set())}>
            {t("found.clear_selection")}
          </button>
        </div>
      )}
      {failure && (
        <p className={s.error} role="alert">
          {failure instanceof ApiError ? failure.message : t("common.network_error")}
        </p>
      )}

      {list.isPending || view === null ? (
        <p className={c.empty} role="status" data-motion="wait">
          {t("common.loading")}
        </p>
      ) : list.isError ? (
        <div className={c.empty}>
          <p role="alert">{list.error instanceof ApiError ? list.error.message : t("common.network_error")}</p>
          <button type="button" className={s.secondary} onClick={() => void list.refetch()}>
            {t("knowledge.retry")}
          </button>
        </div>
      ) : entries.length === 0 ? (
        <div className={c.empty}>
          <p>{words ? t("knowledge.no_match", { words }) : filtered ? t("knowledge.none_filtered") : t("knowledge.empty_" + view)}</p>
          {filtered && (
            <button type="button" className={s.secondary} onClick={() => set({ q: "", type: "" })}>
              {t("knowledge.clear_filters")}
            </button>
          )}
        </div>
      ) : (
        <div className={c.wrap} role="region" aria-label={t("knowledge.list")}>
          <table className={c.table}>
            <colgroup>
              {canPick && <col style={{ width: 40 }} />}
              <col />
              <col style={{ width: "28%" }} />
              <col style={{ width: 150 }} />
            </colgroup>
            <thead>
              <tr>
                {canPick && (
                  <th scope="col">
                    <input type="checkbox" aria-label={t("knowledge.select_all")} checked={allPicked} onChange={() => setPicked(pickAll(picked, ids))} />
                  </th>
                )}
                <th scope="col">{t("knowledge.col_entry")}</th>
                <th scope="col">{t("knowledge.col_about")}</th>
                <th scope="col">
                  <span className={c.sr}>{t("lists.col_actions")}</span>
                </th>
              </tr>
            </thead>
            {groups.map((g) => (
              <tbody key={g.key}>
                <GroupHead cols={cols} title={g.kind === "topic" ? g.name : t(g.kind === "type" ? "knowledge.type." + g.name : "knowledge.group." + g.name)} count={g.entries.length} />
                {g.entries.map((e) => (
                  <EntryRow
                    key={e.id}
                    e={e}
                    pick={canPick ? { on: picked.has(e.id), toggle: () => setPicked(toggle(picked, e.id)) } : null}
                    menu={operator ? menuFor(e) : []}
                    lang={i18n.language}
                    tz={tz}
                    now={now}
                    subject={subject}
                  />
                ))}
              </tbody>
            ))}
          </table>
        </div>
      )}
      {list.data && entries.length < list.data.total && (
        <div className={c.more}>
          {limit < MAX ? (
            <button type="button" className={f.secondary} onClick={() => setMore(Math.min(limit + PAGE, MAX))}>
              {t("knowledge.more", { count: list.data.total - entries.length })}
            </button>
          ) : (
            <p className={c.notice}>{t("knowledge.capped", { count: MAX })}</p>
          )}
        </div>
      )}
      {view !== "drafts" && operator && <Files admin={can(me, "admin")} />}

      <Confirm
        open={asking !== null}
        title={t("knowledge.discard_many_title", { count: asking?.length ?? 0 })}
        body={t("knowledge.discard_many_body")}
        consequences={asking?.map((e) => e.title)}
        action={t("knowledge.discard_many", { count: asking?.length ?? 0 })}
        danger
        busy={discard.isPending}
        error={discard.error ? (discard.error as Error).message : null}
        onConfirm={() => asking && discard.mutate(asking.map((e) => e.id))}
        onCancel={() => setAsking(null)}
      />
    </div>
  );

  // The rest of a row's actions, behind its menu: a draft is discarded, an entry archived or restored.
  function menuFor(e: Entry): MenuItem[] {
    if (e.status === "draft") return [{ label: t("knowledge.discard"), danger: true, onClick: () => setAsking([e]) }];
    if (e.status === "confirmed") return [{ label: t("knowledge.archive"), onClick: () => status.mutate({ entry: e, action: "archive" }) }];
    return [{ label: t("knowledge.restore"), onClick: () => status.mutate({ entry: e, action: "restore" }) }];
  }
}

// Search is the words to look for, applied on Enter or when the field is left. It starts again from
// the address when that changes (a link, the back button), through its key.
function Search({ words, onSearch }: { words: string; onSearch: (q: string) => void }) {
  const { t } = useTranslation();
  const id = useId();
  const [typed, setTyped] = useState(words);
  return (
    <form
      className={c.search}
      role="search"
      onSubmit={(e) => {
        e.preventDefault();
        onSearch(typed.trim());
      }}
    >
      <div className={s.field}>
        <label htmlFor={id}>{t("knowledge.search")}</label>
        <input id={id} type="search" value={typed} placeholder={t("knowledge.search")} maxLength={200} onChange={(e) => setTyped(e.target.value)} onBlur={() => typed.trim() !== words && onSearch(typed.trim())} />
      </div>
    </form>
  );
}

// EntryRow is one entry in two lines: its title with its badges, then the kind, when, by whom and
// from which incidents; what it applies to has a column; one action opens it, the rest is the menu.
function EntryRow({
  e,
  pick,
  menu,
  lang,
  tz,
  now,
  subject,
}: {
  e: Entry;
  pick: { on: boolean; toggle: () => void } | null;
  menu: MenuItem[];
  lang: string;
  tz: string | undefined;
  now: number;
  subject: (s: string) => string;
}) {
  const { t } = useTranslation();
  const [menuOpen, setMenuOpen] = useState(false);
  const at = whenOf(e);
  const author = authorOf(e);
  const who = author.kind === "ai" ? t("knowledge.by_model", { model: author.model }) : author.kind === "mechanical" ? t("knowledge.by_epiak") : t("knowledge.by_person", { who: author.who });
  const facts = [
    t("knowledge.type." + e.type),
    t(e.status === "draft" ? "knowledge.drafted_ago" : e.status === "archived" ? "knowledge.archived_ago" : "knowledge.confirmed_ago", { ago: ago(at, now, lang) }),
    who,
    ...(e.incidents.length > 0 ? [t("knowledge.from_incident", { count: e.incidents.length, id: e.incidents[0] })] : []),
  ];
  const where = about(e.subjects, subject);
  const line = gist(e);
  return (
    <tr className={c.row} data-quiet={e.status === "archived" ? "" : undefined}>
      {pick && (
        <td>
          <input type="checkbox" aria-label={t("knowledge.select", { title: e.title })} checked={pick.on} onChange={pick.toggle} />
        </td>
      )}
      <td className={c.cellMain}>
        <span className={c.line1}>
          <Link to={`/knowledge/${e.id}`} className={c.name} title={line && !e.title.includes(line) ? line : undefined}>
            {e.title}
          </Link>
          {e.expired && (
            <span className={c.badge} data-level="quiet">
              {t("knowledge.expired")}
            </span>
          )}
          {e.status === "archived" && (
            <span className={c.badge} data-level="quiet">
              {t("knowledge.status.archived")}
            </span>
          )}
        </span>
        <span className={c.sub} title={`${facts.join(" · ")} · ${formatTime(at, lang, tz)}`}>
          {facts.join(" · ")}
        </span>
      </td>
      <td className={c.cellFact}>
        <span className={c.line1}>
          <span className={c.what} title={e.subjects.map(subject).join(" · ")}>
            {where.shown.join(" · ")}
            {where.more > 0 && <span className={c.muted}> +{where.more}</span>}
          </span>
        </span>
      </td>
      <td className={c.cellActions}>
        <span className={c.actions}>
          <Link to={`/knowledge/${e.id}`} className={`${s.secondary}`}>
            {e.status === "draft" ? t("knowledge.review") : t("knowledge.open")}
          </Link>
          <RowMenu name={e.title} items={menu} open={menuOpen} onOpen={setMenuOpen} />
        </span>
      </td>
    </tr>
  );
}

// Files takes the knowledge out as Markdown files, and, for administrators, brings a file back
// after showing what it would change (ADR-0015, Export and import as files).
function Files({ admin }: { admin: boolean }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const id = useId();
  const [drafts, setDrafts] = useState(false);
  const [archived, setArchived] = useState(false);
  const [file, setFile] = useState<File | null>(null);
  const [notice, setNotice] = useState("");
  const preview = useMutation({ mutationFn: (f: File) => upload<ImportDiff>("/knowledge/import/preview", f, "application/x-tar") });
  const apply = useMutation({
    mutationFn: ({ f, hash }: { f: File; hash: string }) => upload<ImportDiff>(`/knowledge/import/apply?diff_hash=${hash}`, f, "application/x-tar"),
    onSuccess: (d) => {
      setNotice(t("knowledge.imported", { added: d.added.length, changed: d.changed.length }));
      setFile(null);
      preview.reset();
      void qc.invalidateQueries({ queryKey: ["knowledge"] });
    },
  });
  const exportURL = `/api/v1/knowledge/export?drafts=${drafts}&archived=${archived}`;
  const d = preview.data;
  const err = (preview.error ?? apply.error) as Error | null;
  return (
    <details className={s.panel + " " + s.files}>
      <summary>
        <h2>{t("knowledge.files")}</h2>
        <span className={s.hint}>{t("knowledge.files_hint")}</span>
      </summary>
      <div className={s.form}>
        <p className={s.hint}>{t("knowledge.export_lead")}</p>
        <div className={s.buttons}>
          <label>
            <input type="checkbox" className={sw.switch} checked={drafts} onChange={(e) => setDrafts(e.target.checked)} /> {t("knowledge.export_drafts")}
          </label>
          <label>
            <input type="checkbox" className={sw.switch} checked={archived} onChange={(e) => setArchived(e.target.checked)} /> {t("knowledge.export_archived")}
          </label>
          <a className={s.secondary} href={exportURL} download>
            {t("knowledge.export")}
          </a>
        </div>
      </div>
      {admin && (
        <div className={s.form}>
          <div className={s.field}>
            <label htmlFor={id + "file"}>{t("knowledge.import")}</label>
            <input
              id={id + "file"}
              type="file"
              accept=".tar,application/x-tar"
              onChange={(e) => {
                const f = e.target.files?.[0] ?? null;
                setFile(f);
                setNotice("");
                preview.reset();
                if (f) preview.mutate(f);
              }}
            />
            <p className={s.hint}>{t("knowledge.import_lead")}</p>
          </div>
          {d && file && (
            <>
              <p>{t("knowledge.import_preview", { added: d.added.length, changed: d.changed.length, unchanged: d.unchanged })}</p>
              <ul className={s.diff}>
                {d.added.map((a, i) => (
                  <li key={"a" + i}>
                    + {t("knowledge.type." + a.type)}: {a.title}
                  </li>
                ))}
                {d.changed.map((c) => (
                  <li key={"c" + c.id}>
                    ~ #{c.id} {c.title} ({c.fields.join(", ")})
                  </li>
                ))}
              </ul>
              <div className={s.buttons}>
                <button
                  type="button"
                  className={s.primary}
                  aria-busy={apply.isPending}
                  disabled={apply.isPending || d.added.length + d.changed.length === 0}
                  onClick={() => apply.mutate({ f: file, hash: d.hash })}
                >
                  {t("knowledge.import_apply")}
                </button>
              </div>
            </>
          )}
        </div>
      )}
      {notice && (
        <p className={s.status} role="status">
          {notice}
        </p>
      )}
      {err && (
        <p className={s.error} role="alert">
          {err.message}
        </p>
      )}
    </details>
  );
}

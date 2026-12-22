// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import { ApiError, get, post, upload } from "../api/client";
import { gist, subjectWords, types, useSummary, type Entry, type EntryInput, type Status } from "../api/knowledge";
import { can, useMe } from "../api/session";
import { Empty } from "../components/Empty";
import { EntryForm } from "../components/EntryForm";
import fold from "../components/FoldRun.module.css";
import { Mark } from "../components/Mark";
import { ago, formatTime, useTimeZone } from "../components/Time";
import { useNow } from "../components/useNow";
import { Confirm } from "../forms/Confirm";
import { FileField } from "../forms/fields";
import s from "../components/Knowledge.module.css";
import sw from "../components/Switch.module.css";
import fs from "../forms/Forms.module.css";
import f from "./Form.module.css";
import { RowMenu, ViewCounters, type MenuItem } from "./settings/ListParts";
import c from "./settings/Lists.module.css";
import k from "./KnowledgeList.module.css";
import {
  about,
  authorOf,
  foldRuns,
  groupsFor,
  groupUniformState,
  isKnowledgeView,
  kindTone,
  openOn,
  pickAll,
  statusOf,
  stripGroupName,
  toggle,
  viewCounts,
  whenOf,
  type GroupKind,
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
  const [left, setLeft] = useState(0); // drafts the last discard did not take: someone changed them first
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
    setLeft(0);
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
    onSuccess: (done) => {
      setLeft(done.skipped?.length ?? 0);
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
  const hasDrafts = entries.some((e) => e.status === "draft");
  const showActions = operator || hasDrafts;
  const actColClass = hasDrafts ? k.colActWide : k.colAct;
  const cols = 4 + (canPick ? 1 : 0) + (showActions ? 1 : 0);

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
        <Search words={words} onSearch={(q) => set({ q })} />
        <div className={`${s.field} ${s.toolField}`}>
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
      {left > 0 && (
        <p className={c.notice} role="status">
          {t("knowledge.discard_skipped", { count: left })}
        </p>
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
        <Empty
          action={
            filtered ? (
              <button type="button" className={s.secondary} onClick={() => set({ q: "", type: "" })}>
                {t("knowledge.clear_filters")}
              </button>
            ) : undefined
          }
        >
          {words ? t("knowledge.no_match", { words }) : filtered ? t("knowledge.none_filtered") : t("knowledge.empty_" + view)}
        </Empty>
      ) : (
        <div className={c.wrap} role="region" aria-label={t("knowledge.list")}>
          <table className={k.table}>
            <colgroup>
              {canPick && <col className={k.colChk} />}
              <col />
              <col className={k.colKind} />
              <col className={k.colWhen} />
              <col className={k.colWho} />
              {showActions && <col className={actColClass} />}
            </colgroup>
            <thead>
              <tr>
                {canPick && (
                  <th scope="col">
                    <input type="checkbox" aria-label={t("knowledge.select_all")} checked={allPicked} onChange={() => setPicked(pickAll(picked, ids))} />
                  </th>
                )}
                <th scope="col">{t("knowledge.col_entry")}</th>
                <th scope="col">{t("knowledge.col_kind")}</th>
                <th scope="col" className={k.colR}>
                  {t("knowledge.col_state_age")}
                </th>
                <th scope="col" className={k.colR}>
                  {t("knowledge.col_author")}
                </th>
                {showActions && (
                  <th scope="col" className={k.colR}>
                    <span className={c.sr}>{t("lists.col_actions")}</span>
                  </th>
                )}
              </tr>
            </thead>
            {groups.map((g) => {
              const items = foldRuns(g.entries);
              const uniformState = groupUniformState(g.entries);
              const groupTitle = g.kind === "topic" ? g.name : t(g.kind === "type" ? "knowledge.type." + g.name : "knowledge.group." + g.name);
              return (
                <tbody key={g.key}>
                  <tr className={k.group}>
                    <th colSpan={cols} scope="rowgroup">
                      <div className={k.groupInner}>
                        <span className={k.groupName}>
                          {groupTitle} <span className={k.groupCount}>{g.entries.length}</span>
                        </span>
                        <span className={k.groupMarks}>
                          {g.kind === "type" && (
                            <Mark tone={kindTone(g.name)} data-kind={g.name}>
                              {t("knowledge.kind_short." + g.name)}
                            </Mark>
                          )}
                          {!drafting && uniformState && (
                            <Mark tone={uniformState === "draft" ? "medium" : "plain"} dot={uniformState === "draft"} data-state={uniformState}>
                              {t("knowledge.state_short." + uniformState)}
                            </Mark>
                          )}
                        </span>
                      </div>
                    </th>
                  </tr>
                  {items.map((item) => {
                    if (item.kind === "entry") {
                      return (
                        <EntryRow
                          key={item.entry.id}
                          e={item.entry}
                          groupKind={g.kind}
                          groupName={g.name}
                          groupState={uniformState}
                          inRun={false}
                          showActions={showActions}
                          pick={canPick ? { on: picked.has(item.entry.id), toggle: () => setPicked(toggle(picked, item.entry.id)) } : null}
                          menu={operator ? menuFor(item.entry) : []}
                          lang={i18n.language}
                          tz={tz}
                          now={now}
                          subject={subject}
                        />
                      );
                    }
                    const runTitle = t("knowledge.run_" + item.status + "." + item.type, { count: item.entries.length });
                    const selectedInRun = canPick ? item.entries.filter((e) => picked.has(e.id)).length : 0;
                    const metaParts = [
                      ...(item.range ? [t("knowledge.run_range", { from: item.range.from, to: item.range.to })] : []),
                      t("knowledge.run_newest", { ago: ago(item.newestAt, now, i18n.language) }),
                      ...(selectedInRun > 0 ? [t("knowledge.run_selected", { count: selectedInRun })] : []),
                    ];
                    return (
                      <tr key={item.key} className={`${fold.row} ${k.foldRow}`}>
                        <td colSpan={cols}>
                          <details className={fold.details}>
                            <summary>
                              <span className={fold.left}>
                                <span className={fold.chev} aria-hidden="true">▸</span>
                                <span className={fold.title}>{runTitle}</span>
                                {!drafting && item.status === "draft" && uniformState !== "draft" && (
                                  <Mark tone="medium" dot data-state="draft">
                                    {t("knowledge.state_short.draft")}
                                  </Mark>
                                )}
                              </span>
                              <span className={fold.meta}>{metaParts.join(" · ")}</span>
                            </summary>
                            <table className={`${k.table} ${fold.inner}`} aria-label={runTitle}>
                              <colgroup>
                                {canPick && <col className={k.colChk} />}
                                <col />
                                <col className={k.colKind} />
                                <col className={k.colWhen} />
                                <col className={k.colWho} />
                                {showActions && <col className={actColClass} />}
                              </colgroup>
                              <tbody>
                                {item.entries.map((e) => (
                                  <EntryRow
                                    key={e.id}
                                    e={e}
                                    groupKind={g.kind}
                                    groupName={g.name}
                                    groupState={uniformState}
                                    inRun
                                    showActions={showActions}
                                    pick={canPick ? { on: picked.has(e.id), toggle: () => setPicked(toggle(picked, e.id)) } : null}
                                    menu={operator ? menuFor(e) : []}
                                    lang={i18n.language}
                                    tz={tz}
                                    now={now}
                                    subject={subject}
                                  />
                                ))}
                              </tbody>
                            </table>
                          </details>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              );
            })}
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
  // The words change from outside (the back button): what is typed follows. Not a new input, so a
  // keyboard user keeps the focus after Enter.
  const [seen, setSeen] = useState(words);
  if (seen !== words) {
    setSeen(words);
    setTyped(words);
  }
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

// EntryRow is one entry in fixed columns: title (without repeating the group's object name),
// kind, state with age, author, and the row menu (spec 105, US1).
function EntryRow({
  e,
  groupKind,
  groupName,
  groupState,
  inRun,
  showActions,
  pick,
  menu,
  lang,
  tz,
  now,
  subject,
}: {
  e: Entry;
  groupKind: GroupKind;
  groupName: string;
  groupState: Status | null;
  inRun: boolean;
  showActions: boolean;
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
  const who = author.kind === "ai" ? author.model || t("knowledge.author_model") : author.kind === "mechanical" ? t("knowledge.author_epiak") : author.who;
  const displayTitle = groupKind === "topic" ? stripGroupName(e.title, groupName) : e.title;
  const where = about(e.subjects, subject);
  const firstIncident = e.incidents[0];
  const subParts: string[] = [];
  if (groupKind !== "topic" && where.shown.length > 0) {
    subParts.push(where.shown.join(" · ") + (where.more > 0 ? ` +${where.more}` : ""));
  }
  if (firstIncident !== undefined && !displayTitle.includes("#" + firstIncident)) {
    subParts.push(t("knowledge.from_incident", { count: e.incidents.length, id: firstIncident }));
  }
  const line = gist(e);
  const titleHint = line && !e.title.includes(line) ? line : displayTitle !== e.title ? e.title : undefined;
  const showKindTag = !inRun && groupKind !== "type";
  const showState = e.status !== groupState;
  return (
    <tr className={k.row} data-kind={e.type} data-quiet={e.status === "archived" ? "" : undefined}>
      {pick && (
        <td className={k.cellChk}>
          <input type="checkbox" aria-label={t("knowledge.select", { title: e.title })} checked={pick.on} onChange={pick.toggle} />
        </td>
      )}
      <td className={k.cellMain}>
        <span className={k.titleRow}>
          <Link to={`/knowledge/${e.id}`} className={k.title} title={titleHint}>
            {displayTitle}
          </Link>
          {e.expired && <Mark>{t("knowledge.expired")}</Mark>}
          {e.status === "archived" && groupKind !== "status" && <Mark>{t("knowledge.status.archived")}</Mark>}
        </span>
        {subParts.length > 0 && (
          <span className={k.sub} title={subParts.join(" · ")}>
            {subParts.join(" · ")}
          </span>
        )}
      </td>
      <td className={k.cellKind}>
        {showKindTag ? (
          <Mark tone={kindTone(e.type)} data-kind={e.type}>
            {t("knowledge.kind_short." + e.type)}
          </Mark>
        ) : (
          t("knowledge.kind_short." + e.type)
        )}
      </td>
      <td className={k.cellWhen}>
        <span className={k.whenLine} title={formatTime(at, lang, tz)}>
          {showState && (
            <>
              {t("knowledge.state_short." + e.status)}
              {" · "}
            </>
          )}
          <span className={k.age}>{ago(at, now, lang)}</span>
        </span>
      </td>
      <td className={k.cellWho} title={who}>
        {who}
      </td>
      {showActions && (
        <td className={k.cellAct}>
          {(e.status === "draft" || menu.length > 0) && (
            <span className={k.actions}>
              {e.status === "draft" && (
                <Link to={`/knowledge/${e.id}`} className={k.reviewBtn}>
                  {t("knowledge.review")}
                </Link>
              )}
              <RowMenu name={e.title} items={menu} open={menuOpen} onOpen={setMenuOpen} />
            </span>
          )}
        </td>
      )}
    </tr>
  );
}

// Files takes the knowledge out as Markdown files, and, for administrators, brings a file back
// after showing what it would change (ADR-0015, Export and import as files).
function Files({ admin }: { admin: boolean }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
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
          <FileField
            label={t("knowledge.import")}
            hint={t("knowledge.import_lead")}
            accept=".tar,application/x-tar"
            fileName={file?.name ?? null}
            onChange={(picked) => {
              setFile(picked);
              setNotice("");
              preview.reset();
              if (picked) preview.mutate(picked);
            }}
          />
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

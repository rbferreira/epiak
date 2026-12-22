// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError } from "../api/client";
import { decidePlan, getPlan, planQueryKey, stopPlan, undoPlan, type Plan, type PlanChange, type PlanItem, type PlanState } from "../api/plans";
import { CopyText } from "./CopyText";
import { Mark, type MarkTone } from "./Mark";
import { When } from "./When";
import {
  detailText,
  diffFlatTextMaps,
  extraArgs,
  fieldName,
  formatMapDiff,
  formatValue,
  isCreateAction,
  isLongValue,
  itemLink,
  itemName,
  madeEntries,
  planTitle,
  splitCommon,
  type CommonChange,
  type ItemBefore,
  type Translate,
} from "./planWords";
import s from "./PlanCard.module.css";

const INITIAL_VISIBLE = 8;
const SEARCH_THRESHOLD = 20;
const NOTE_CLAMP_CHARS = 180;
const NOTE_CLAMP_LINES = 3;

type Made = { key: string | null; value: string }[];

// The server gives what an item made (a token, say) once, to the first read after it. It is kept here,
// outside the card, until the person says they copied it: a card that unmounts between two polls (they
// opened another conversation) does not take the only copy along.
const keptMadeByPlan = new Map<number, Record<number, Made>>();

// forgetKeptMade is for tests: no secret is kept from the one before.
export function forgetKeptMade(): void {
  keptMadeByPlan.clear();
}

const ENDED: ReadonlySet<PlanState> = new Set(["done", "stopped", "interrupted", "declined", "expired"]);

function stateMarkTone(plan: Plan): { tone: MarkTone; dot: boolean; key: string } {
  switch (plan.state) {
    case "waiting":
      return { tone: "medium", dot: true, key: "plan.state.waiting" };
    case "running":
      return { tone: "medium", dot: true, key: "plan.state.running" };
    case "done": {
      const anyFailed = plan.items.some((it) => it.state === "failed");
      return anyFailed ? { tone: "high", dot: true, key: "plan.state.done_with_failures" } : { tone: "plain", dot: false, key: "plan.state.done" };
    }
    case "stopped":
      return { tone: "plain", dot: false, key: "plan.state.stopped" };
    case "interrupted":
      return { tone: "high", dot: true, key: "plan.state.interrupted" };
    case "declined":
      return { tone: "plain", dot: false, key: "plan.state.declined" };
    case "expired":
      return { tone: "plain", dot: false, key: "plan.state.expired" };
  }
}

function itemMarkTone(state: PlanItem["state"]): { tone: MarkTone; dot: boolean } {
  if (state === "failed") return { tone: "high", dot: true };
  if (state === "unknown") return { tone: "medium", dot: true };
  return { tone: "plain", dot: false };
}

function isLongNote(note: string): boolean {
  return note.length > NOTE_CLAMP_CHARS || note.split("\n").length > NOTE_CLAMP_LINES;
}

export interface PlanCardProps {
  id: number;
  why?: (count: number) => string; // why Epiak proposes it, under the heading
  onSettled?: () => void;
}

// PlanCard draws one plan in a conversation (spec 114): Epiak's heading, Epibot's quiet note,
// choosable items with per-item changes and extra args, secret fields, Approve/Decline, running
// progress with Stop, and ended counts with problems first and open.
export function PlanCard({ id, why, onSettled }: PlanCardProps) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const baseId = useId();

  const [keptMade, setKeptMade] = useState<Record<number, Made>>(() => keptMadeByPlan.get(id) ?? {});
  const copiedMade = (n: number) => {
    const rest = Object.fromEntries(Object.entries(keptMadeByPlan.get(id) ?? {}).filter(([k]) => Number(k) !== n));
    if (Object.keys(rest).length > 0) keptMadeByPlan.set(id, rest);
    else keptMadeByPlan.delete(id);
    setKeptMade(rest);
  };

  const q = useQuery({
    queryKey: planQueryKey(id),
    queryFn: async () => {
      const pl = await getPlan(id);
      const found: Record<number, Made> = {};
      for (const it of pl.items ?? []) {
        const entries = madeEntries(it.made);
        if (entries.length > 0) found[it.n] = entries;
      }
      if (Object.keys(found).length > 0) {
        const all = { ...(keptMadeByPlan.get(id) ?? {}), ...found };
        keptMadeByPlan.set(id, all);
        setKeptMade(all);
      }
      return pl;
    },
    refetchInterval: (query) => (query.state.data?.state === "running" ? 2_000 : false),
  });

  const plan = q.data;
  const [noteOpen, setNoteOpen] = useState(false);
  const [unticked, setUnticked] = useState<Set<number>>(() => new Set());
  const [openItems, setOpenItems] = useState<Set<number>>(() => new Set());
  const [singleClosed, setSingleClosed] = useState(false);
  const [showAll, setShowAll] = useState(false);
  const focusAfterRest = useRef<number | null>(null); // the first item the button shows: it takes the focus the button leaves
  const [filter, setFilter] = useState("");

  // Secret values never enter React state, query keys or logs: inputs stay uncontrolled and only
  // their filled/empty booleans are tracked to enable or block Approve.
  const secretRefs = useRef<Record<string, HTMLInputElement | null>>({});
  const [secretFilled, setSecretFilled] = useState<Record<string, boolean>>({});

  const [deciding, setDeciding] = useState<"approve" | "decline" | null>(null);
  const [stopping, setStopping] = useState(false);
  const [stopSent, setStopSent] = useState(false);
  const [undoing, setUndoing] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);
  const [conflictNote, setConflictNote] = useState<string | null>(null);

  // One live region for the whole card, always there: what the plan came to is said in it when it ends
  // (the running block that held the progress is gone by then).
  const [announcement, setAnnouncement] = useState("");
  const cardRef = useRef<HTMLElement>(null);
  const headRef = useRef<HTMLHeadingElement>(null);

  // When the plan changes state: tell the conversation once if it settled, say how it ended, and keep
  // the keyboard where it was: the button that was pressed is gone, and focus would fall to the page.
  const prevState = useRef<PlanState | undefined>(undefined);
  useEffect(() => {
    const cur = plan?.state;
    const was = prevState.current;
    if (plan && cur && was && cur !== was) {
      if (!ENDED.has(was) && ENDED.has(cur)) {
        onSettled?.();
        void qc.invalidateQueries({ queryKey: ["conversation"] });
        const failed = plan.items.filter((it) => it.state === "failed").length;
        setAnnouncement([t(stateMarkTone(plan).key), failed > 0 ? t("plan.count.failed", { count: failed }) : ""].filter(Boolean).join(" · "));
      }
      const on = document.activeElement;
      if (!on || on === document.body || cardRef.current?.contains(on)) headRef.current?.focus({ preventScroll: true });
    }
    prevState.current = cur;
  }, [plan, onSettled, qc, t]);

  // Running progress counts and throttled polite live region (at most every 10 items).
  const isRunning = plan?.state === "running";
  const progress = useMemo(() => {
    if (!plan) return { completed: 0, total: 0, current: undefined as PlanItem | undefined };
    const all = plan.items ?? [];
    const active = all.filter((it) => it.chosen || it.state === "running" || it.state === "done" || it.state === "failed" || it.state === "skipped");
    const list = active.length > 0 ? active : all;
    const completed = list.filter((it) => it.state === "done" || it.state === "failed" || it.state === "skipped").length;
    const current = list.find((it) => it.state === "running");
    return { completed, total: list.length, current };
  }, [plan]);

  const lastAnnounced = useRef(-1);
  useEffect(() => {
    if (!isRunning) {
      lastAnnounced.current = -1;
      return;
    }
    const { completed, total } = progress;
    if (completed <= 0) return;
    const prev = lastAnnounced.current;
    const crossedTen = Math.floor(completed / 10) > Math.floor(Math.max(0, prev) / 10);
    if (crossedTen || (completed === total && prev !== completed)) {
      lastAnnounced.current = completed;
      setAnnouncement(t("plan.progress_announce", { done: completed, total }));
    }
  }, [isRunning, progress, t]);

  useEffect(() => {
    if (showAll && focusAfterRest.current !== null) {
      document.getElementById(`${baseId}-chk-${focusAfterRest.current}`)?.focus();
      focusAfterRest.current = null;
    }
  }, [showAll, baseId]);

  const split = useMemo(() => {
    const choosableItems = (plan?.items ?? []).filter((it) => it.chosen);
    return splitCommon(choosableItems);
  }, [plan]);

  if (q.isPending) {
    return (
      <section className={s.card} aria-busy="true">
        <p className={s.quietLine} role="status" data-motion="wait">
          {t("common.loading")}
        </p>
      </section>
    );
  }

  if (q.isError || !plan) {
    return (
      <section className={s.card}>
        <p className={s.error} role="alert">
          {t("plan.load_error")}
        </p>
      </section>
    );
  }

  const items = plan.items ?? [];
  const planSecrets = plan.secrets ?? [];
  const choosable = items.filter((it) => it.chosen);
  const unchoosable = plan.state === "waiting" ? items.filter((it) => !it.chosen) : [];
  const acted = plan.state === "waiting" ? choosable.length : items.filter((it) => it.state !== "left").length;
  const headingCount = acted || items.length; // what it is about, not what was left out
  const title = planTitle(plan.action, headingCount, t);
  const says = (plan.says ?? "").trim();
  const badge = stateMarkTone(plan);
  const create = isCreateAction(plan.action);
  const single = plan.state === "waiting" && items.length === 1 && choosable.length === 1;
  const hasCommon = split.common.changes.length > 0 || split.common.args.length > 0;

  const tickedCount = single ? 1 : choosable.filter((it) => !unticked.has(it.n)).length;
  const missingNeededSecrets = planSecrets.filter((sec) => sec.needed && !secretFilled[sec.field]);
  const canApprove = tickedCount > 0 && missingNeededSecrets.length === 0 && deciding === null;

  const trimmedNote = (plan.note ?? "").trim();
  const noteCanClamp = isLongNote(trimmedNote);

  const toggleTick = (n: number) => {
    setUnticked((prev) => {
      const next = new Set(prev);
      if (next.has(n)) next.delete(n);
      else next.add(n);
      return next;
    });
  };

  const toggleOpen = (n: number) => {
    if (single) {
      setSingleClosed((v) => !v);
      return;
    }
    setOpenItems((prev) => {
      const next = new Set(prev);
      if (next.has(n)) next.delete(n);
      else next.add(n);
      return next;
    });
  };

  const submitDecision = async (approve: boolean) => {
    if (deciding !== null) return;
    setDeciding(approve ? "approve" : "decline");
    setActionError(null);
    setConflictNote(null);
    try {
      if (approve) {
        const left = single ? [] : choosable.filter((it) => unticked.has(it.n)).map((it) => it.n);
        const secrets: Record<string, string> = {};
        for (const sec of planSecrets) {
          const val = secretRefs.current[sec.field]?.value ?? "";
          if (val.trim() !== "") secrets[sec.field] = val;
        }
        await decidePlan(id, {
          approve: true,
          left,
          ...(Object.keys(secrets).length > 0 ? { secrets } : {}),
        });
        for (const sec of planSecrets) {
          const el = secretRefs.current[sec.field];
          if (el) el.value = "";
        }
        setSecretFilled({});
      } else {
        await decidePlan(id, { approve: false });
      }
      await qc.invalidateQueries({ queryKey: planQueryKey(id) });
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        const fresh = await q.refetch();
        const pl = fresh.data;
        if (pl?.state === "expired") {
          setConflictNote(t("plan.conflict_expired"));
        } else if (pl?.decided_in === "telegram" || pl?.decided_in === "interface") {
          const where = t("plan.where." + pl.decided_in);
          setConflictNote(pl.decided_by ? t("plan.conflict_elsewhere_by", { who: pl.decided_by, where }) : t("plan.conflict_elsewhere_in", { where }));
        } else {
          setConflictNote(t("plan.conflict_elsewhere"));
        }
      } else {
        setActionError(e instanceof ApiError ? e.message : t("common.network_error"));
      }
    } finally {
      setDeciding(null);
    }
  };

  const requestUndo = async () => {
    setUndoing(true);
    setActionError(null);
    try {
      await undoPlan(id);
    } catch (e) {
      setActionError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      await qc.invalidateQueries({ queryKey: planQueryKey(id) });
      setUndoing(false);
    }
  };

  const requestStop = async () => {
    if (stopping) return;
    setStopping(true);
    setActionError(null);
    try {
      await stopPlan(id);
      setStopSent(true);
      await qc.invalidateQueries({ queryKey: planQueryKey(id) });
    } catch (e) {
      setActionError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setStopping(false);
    }
  };

  // Filter and paginate choosable items while waiting.
  const qText = filter.trim().toLowerCase();
  const filteredChoosable = qText
    ? choosable.filter((it) => it.name.toLowerCase().includes(qText) || String(it.n).includes(qText))
    : choosable;
  const visibleChoosable = showAll || qText ? filteredChoosable : filteredChoosable.slice(0, INITIAL_VISIBLE);
  const hiddenCount = filteredChoosable.length - visibleChoosable.length;

  const approveLabel =
    plan.risk === "alone"
      ? planTitle(plan.action, tickedCount, t).text
      : single
        ? t("plan.approve")
        : t("plan.approve_count", { count: tickedCount });

  return (
    <section ref={cardRef} className={s.card} aria-labelledby={`${baseId}-title`} data-state={plan.state} data-risk={plan.risk}>
      <span className="visually-hidden" role="status" aria-live="polite">
        {announcement}
      </span>
      <header className={s.head}>
        <div className={s.titleBlock}>
          <div className={s.titleRow}>
            <h3 id={`${baseId}-title`} ref={headRef} tabIndex={-1} className={s.title}>
              {title.text}
            </h3>
            <Mark>{t("plan.risk." + plan.risk)}</Mark>
          </div>
          {(!title.known || plan.risk === "alone") && (says ? <p className={s.says}>{says}</p> : !title.known && title.address && <code className={s.address}>{title.address}</code>)}
          {why && <p className={s.says}>{why(items.length)}</p>}
        </div>
        <Mark tone={badge.tone} dot={badge.dot}>
          {t(badge.key)}
        </Mark>
      </header>

      {trimmedNote && (
        <div className={s.noteBlock}>
          <p className={noteCanClamp && !noteOpen ? `${s.noteText} ${s.clamped}` : s.noteText}>
            {t("plan.agent_note", { agent: plan.agent || "Epibot", note: trimmedNote })}
          </p>
          {noteCanClamp && (
            <button type="button" className={s.textBtn} aria-expanded={noteOpen} onClick={() => setNoteOpen((v) => !v)}>
              {t(noteOpen ? "plan.show_less" : "plan.show_all")}
            </button>
          )}
        </div>
      )}

      {conflictNote && (
        <p className={s.quietLine} role="status">
          {conflictNote}
        </p>
      )}

      {plan.state === "waiting" && (
        <>
          {hasCommon && <CommonBlock changes={split.common.changes} args={split.common.args} create={create} t={t} />}

          {choosable.length > SEARCH_THRESHOLD && (
            <input
              type="search"
              className={s.search}
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder={t("plan.search")}
              aria-label={t("plan.search")}
            />
          )}

          {choosable.length > 0 && (
            <>
              {filteredChoosable.length === 0 ? (
                <p className={s.quietLine}>{t("plan.search_none")}</p>
              ) : (
                <ul className={s.items} aria-label={t("plan.items_list")}>
                  {visibleChoosable.map((item) => {
                    const checked = !unticked.has(item.n);
                    const open = single ? !singleClosed : openItems.has(item.n);
                    const rawChanges = item.changes ?? [];
                    const own = split.byItem.get(item.n) ?? { n: item.n, changes: rawChanges, befores: [], args: extraArgs(item.args, rawChanges) };
                    // The item's name already says it. What an agent asked for shows every other argument; on a
                    // card Epiak made itself, the number is the link's.
                    const numbered = why !== undefined && itemLink(plan.action, item.args) !== null;
                    const ownArgs = own.args.filter(([k, v]) => v !== item.name && !(k === "id" && numbered));
                    const singleShortBefore =
                      !single && own.changes.length === 0 && ownArgs.length === 0 && own.befores.length === 1 && !isLongValue(own.befores[0]?.before);
                    const hasDetails = !singleShortBefore && (own.changes.length > 0 || ownArgs.length > 0 || own.befores.length > 0);
                    const chkId = `${baseId}-chk-${item.n}`;
                    const detId = `${baseId}-det-${item.n}`;
                    return (
                      <li key={item.n} className={s.item}>
                        <div className={s.itemRow}>
                          <div className={s.itemMain}>
                            {single ? (
                              <span className={s.itemName}>{itemName(item, plan.items.length)}</span>
                            ) : (
                              <label htmlFor={chkId} className={s.checkLabel}>
                                <input id={chkId} type="checkbox" checked={checked} onChange={() => toggleTick(item.n)} />
                                <span className={s.itemName}>{itemName(item, plan.items.length)}</span>
                              </label>
                            )}
                            <ItemSummary changes={own.changes} befores={own.befores} create={create} t={t} />
                          </div>
                          {hasDetails && (
                            <button
                              type="button"
                              className={s.expandBtn}
                              aria-expanded={open}
                              aria-controls={detId}
                              aria-label={itemName(item, plan.items.length) ? t(open ? "plan.hide_details_named" : "plan.show_details_named", { name: itemName(item, plan.items.length) }) : undefined}
                              onClick={() => toggleOpen(item.n)}
                            >
                              {t(open ? "plan.hide_details" : "plan.show_details")}
                            </button>
                          )}
                        </div>
                        {open && hasDetails && (
                          <div id={detId} className={s.details}>
                            <ItemDetails changes={own.changes} befores={own.befores} extra={ownArgs} create={create} t={t} />
                          </div>
                        )}
                      </li>
                    );
                  })}
                </ul>
              )}
              {hiddenCount > 0 && (
                <div>
                  <button
                    type="button"
                    className={s.quiet}
                    onClick={() => {
                      focusAfterRest.current = filteredChoosable[visibleChoosable.length]?.n ?? null;
                      setShowAll(true);
                    }}
                  >
                    {t("plan.show_rest", { count: hiddenCount })}
                  </button>
                </div>
              )}
            </>
          )}

          {unchoosable.length > 0 && (
            <div className={s.group}>
              <h4 className={s.groupTitle}>{t("plan.unchoosable_title", { count: unchoosable.length })}</h4>
              <ul className={s.groupList}>
                {unchoosable.map((item) => {
                  const reason = detailText(item.detail, t);
                  const link = itemLink(plan.action, item.args);
                  return (
                    <li key={item.n} className={s.groupItem}>
                      <span className={s.itemName}>{itemName(item, plan.items.length)}</span>
                      {reason && <span className={s.summary}>{reason}</span>}
                      {link && (
                        <Link to={link} className={s.itemLink}>
                          {link.startsWith("/knowledge/") ? t("plan.open_note") : t("plan.open_item")}
                        </Link>
                      )}
                    </li>
                  );
                })}
              </ul>
            </div>
          )}

          {planSecrets.length > 0 && (
            <div className={s.secrets}>
              <p className={s.secretNotice}>{t("plan.secret_notice")}</p>
              {planSecrets.map((sec) => {
                const secId = `${baseId}-sec-${sec.field}`;
                const fl = fieldName(sec.field, t);
                const missing = sec.needed && !secretFilled[sec.field];
                const hintText = missing ? t("plan.secret_required") : !sec.needed ? t("plan.secret_optional") : "";
                return (
                  <div key={sec.field} className={s.secretField}>
                    <label htmlFor={secId} className={fl.mono ? s.fieldCode : s.fieldLabel}>
                      {fl.label}
                    </label>
                    <input
                      id={secId}
                      type="password"
                      className={s.secretInput}
                      autoComplete="new-password"
                      required={sec.needed}
                      aria-describedby={hintText ? `${secId}-hint` : undefined}
                      ref={(el) => {
                        secretRefs.current[sec.field] = el;
                      }}
                      onChange={(e) => {
                        const nonEmpty = e.target.value.trim().length > 0;
                        setSecretFilled((prev) => (prev[sec.field] === nonEmpty ? prev : { ...prev, [sec.field]: nonEmpty }));
                      }}
                    />
                    {hintText && (
                      <p id={`${secId}-hint`} className={s.secretHint}>
                        {hintText}
                      </p>
                    )}
                  </div>
                );
              })}
            </div>
          )}

          {actionError && (
            <p className={s.error} role="alert">
              {actionError}
            </p>
          )}

          {tickedCount === 0 && (
            <p id={`${baseId}-tick`} className={s.quietLine}>
              {t("plan.tick_one")}
            </p>
          )}
          <footer className={s.foot}>
            <div className={s.buttons}>
              <button
                type="button"
                className={plan.action.startsWith("DELETE ") ? s.danger : s.primary}
                disabled={!canApprove}
                aria-describedby={tickedCount === 0 ? `${baseId}-tick` : undefined}
                aria-busy={deciding === "approve"}
                onClick={() => void submitDecision(true)}
              >
                {approveLabel}
              </button>
              <button
                type="button"
                className={s.secondary}
                disabled={deciding !== null}
                aria-busy={deciding === "decline"}
                onClick={() => void submitDecision(false)}
              >
                {t("plan.decline")}
              </button>
            </div>
            <span className={s.expires}>
              <span>{t("plan.expires")}</span>
              <When at={plan.expires_at} inline />
            </span>
          </footer>
        </>
      )}

      {plan.state === "running" && (
        <div className={s.running}>
          <div className={s.progressRow}>
            <span className={s.progressCount}>{t("plan.progress_count", { done: progress.completed, total: progress.total })}</span>
            <button type="button" className={s.secondary} disabled={stopping || stopSent} aria-busy={stopping} onClick={() => void requestStop()}>
              {stopSent ? t("plan.stopping") : t("plan.stop")}
            </button>
          </div>
          <div
            className={s.track}
            role="progressbar"
            aria-valuenow={progress.completed}
            aria-valuemin={0}
            aria-valuemax={progress.total}
            aria-label={t("plan.progress_label", { done: progress.completed, total: progress.total })}
          >
            <div className={s.fill} style={{ transform: `scaleX(${progress.total > 0 ? Math.round((progress.completed / progress.total) * 100) / 100 : 0})` }} />
          </div>
          {progress.current && <p className={s.currentName}>{t("plan.running_now", { name: progress.current.name || `#${progress.current.n}` })}</p>}
          {actionError && (
            <p className={s.error} role="alert">
              {actionError}
            </p>
          )}
        </div>
      )}

      <MadeBlocks plan={plan} kept={keptMade} onCopied={copiedMade} t={t} />
      {ENDED.has(plan.state) && <EndedBody plan={plan} t={t} />}
      {/* Stop works between items: asked during the last one, the plan ends done, and it says why. */}
      {plan.state === "done" && stopSent && (
        <p className={s.quietLine} role="status">
          {t("plan.stop_too_late")}
        </p>
      )}
      {plan.undo && (
        <div className={s.buttons}>
          <button type="button" className={s.secondary} disabled={undoing} aria-busy={undoing} onClick={() => void requestUndo()}>
            {t(undoing ? "plan.undoing" : "plan.undo")}
          </button>
        </div>
      )}
      {ENDED.has(plan.state) && actionError && (
        <p className={s.error} role="alert">
          {actionError}
        </p>
      )}
    </section>
  );
}

function CommonBlock({
  changes,
  args,
  create,
  t,
}: {
  changes: CommonChange[];
  args: [string, unknown][];
  create: boolean;
  t: Translate;
}) {
  return (
    <div className={s.common}>
      <h4 className={s.groupTitle}>{t("plan.common_heading")}</h4>
      <div className={s.changeList}>
        {changes.map((c) => {
          if (c.sameBefore) {
            return <ChangeRow key={c.field} change={{ field: c.field, before: c.before, after: c.after }} create={create} t={t} />;
          }
          const fl = fieldName(c.field, t);
          const after = formatValue(c.field, c.after, t);
          if (after.block) {
            return (
              <div key={c.field} className={s.changeStack}>
                <span className={fl.mono ? s.fieldCode : s.fieldLabel}>{fl.label}</span>
                {after.mono ? <pre className={s.preVal}>{after.text}</pre> : <p className={s.longText}>{after.text}</p>}
              </div>
            );
          }
          return (
            <div key={c.field} className={s.changeRow}>
              <span className={fl.mono ? s.fieldCode : s.fieldLabel}>{fl.label}</span>
              <span className={after.mono ? `${s.afterVal} ${s.mono}` : s.afterVal}>{after.text}</span>
            </div>
          );
        })}
        {args.map(([k, v]) => (
          <ArgRow key={k} name={k} value={v} t={t} />
        ))}
      </div>
    </div>
  );
}

function ItemSummary({
  changes,
  befores,
  create,
  t,
}: {
  changes: PlanChange[];
  befores: ItemBefore[];
  create: boolean;
  t: Translate;
}) {
  const total = changes.length + befores.length;
  if (total === 0 || (create && changes.length > 1)) return null; // what is new is in its details
  if (changes.length === 0 && befores.length === 1) {
    const b = befores[0];
    if (!b) return null;
    if (isLongValue(b.before)) {
      const fl = fieldName(b.field, t);
      return (
        <span className={s.summary}>
          <span className={fl.mono ? s.mono : undefined}>{fl.label}</span>
        </span>
      );
    }
    const bf = formatValue(b.field, b.before, t);
    return <span className={bf.mono ? `${s.summary} ${s.mono}` : s.summary}>{t("plan.now_value", { value: bf.text })}</span>;
  }
  if (total > 1) {
    return <span className={s.summary}>{t("plan.changes_count", { count: total })}</span>;
  }
  const c = changes[0];
  if (!c) return null;
  const mDiff = !create ? diffFlatTextMaps(c.before, c.after) : null;
  if (mDiff && !isLongValue(c.before) && !isLongValue(c.after)) {
    const fl = fieldName(c.field, t);
    return (
      <span className={s.summary}>
        <span className={fl.mono ? s.mono : undefined}>{fl.label}</span> {formatMapDiff(mDiff)}
      </span>
    );
  }
  if (isLongValue(c.before) || isLongValue(c.after)) {
    return <span className={s.summary}>{t("plan.changes_count", { count: 1 })}</span>;
  }
  const fl = fieldName(c.field, t);
  const before = formatValue(c.field, c.before, t);
  const after = formatValue(c.field, c.after, t);
  return (
    <span className={s.summary}>
      <span className={fl.mono ? s.mono : undefined}>{fl.label}</span>{" "}
      {create && before.empty ? (
        <span className={after.mono ? s.mono : undefined}>{after.text}</span>
      ) : (
        <>
          <span className={before.mono ? s.mono : undefined}>{before.text}</span>
          {" → "}
          <span className={after.mono ? s.mono : undefined}>{after.text}</span>
        </>
      )}
    </span>
  );
}

function ChangeRow({ change: c, create, t }: { change: PlanChange; create: boolean; t: Translate }) {
  const fl = fieldName(c.field, t);
  const mDiff = !create ? diffFlatTextMaps(c.before, c.after) : null;
  if (mDiff && !isLongValue(c.before) && !isLongValue(c.after)) {
    return (
      <div className={s.changeRow}>
        <span className={fl.mono ? s.fieldCode : s.fieldLabel}>{fl.label}</span>
        <span className={s.afterVal}>{formatMapDiff(mDiff)}</span>
      </div>
    );
  }
  const before = formatValue(c.field, c.before, t);
  const after = formatValue(c.field, c.after, t);
  const stacked = isLongValue(c.before) || isLongValue(c.after) || before.block || after.block;
  if (stacked) {
    return (
      <div className={s.changeStack}>
        <span className={fl.mono ? s.fieldCode : s.fieldLabel}>{fl.label}</span>
        {!(create && before.empty) && (
          <div className={s.textBox}>
            <span className={s.boxTag}>{t("plan.before")}</span>
            {before.mono ? <pre className={s.preVal}>{before.text}</pre> : <p className={s.longText}>{before.text}</p>}
          </div>
        )}
        <div className={`${s.textBox} ${s.textBoxAfter}`}>
          <span className={s.boxTag}>{t("plan.after")}</span>
          {after.mono ? <pre className={s.preVal}>{after.text}</pre> : <p className={s.longText}>{after.text}</p>}
        </div>
      </div>
    );
  }
  return (
    <div className={s.changeRow}>
      <span className={fl.mono ? s.fieldCode : s.fieldLabel}>{fl.label}</span>
      <span className={s.inlineDiff}>
        {!(create && before.empty) && (
          <>
            <span className={before.mono ? `${s.beforeVal} ${s.mono}` : s.beforeVal}>{before.text}</span>
            <span className={s.arrow} aria-hidden="true">
              →
            </span>
          </>
        )}
        <span className={after.mono ? `${s.afterVal} ${s.mono}` : s.afterVal}>{after.text}</span>
      </span>
    </div>
  );
}

function ArgRow({ name, value, t }: { name: string; value: unknown; t: Translate }) {
  const fl = fieldName(name, t);
  const val = formatValue(name, value, t);
  if (val.block) {
    return (
      <div className={s.changeStack}>
        <span className={fl.mono ? s.fieldCode : s.fieldLabel}>{fl.label}</span>
        {val.mono ? <pre className={s.preVal}>{val.text}</pre> : <p className={s.longText}>{val.text}</p>}
      </div>
    );
  }
  return (
    <div className={s.changeRow}>
      <span className={fl.mono ? s.fieldCode : s.fieldLabel}>{fl.label}</span>
      <span className={val.mono ? `${s.afterVal} ${s.mono}` : s.afterVal}>{val.text}</span>
    </div>
  );
}

function ItemDetails({
  changes,
  befores,
  extra,
  create,
  t,
}: {
  changes: PlanChange[];
  befores: ItemBefore[];
  extra: [string, unknown][];
  create: boolean;
  t: Translate;
}) {
  const hasChangePart = changes.length > 0 || befores.length > 0;
  return (
    <>
      {hasChangePart && (
        <div className={s.changeList}>
          {changes.map((c) => (
            <ChangeRow key={c.field} change={c} create={create} t={t} />
          ))}
          {befores.map((b) => {
            const fl = fieldName(b.field, t);
            const bf = formatValue(b.field, b.before, t);
            if (isLongValue(b.before) || bf.block) {
              return (
                <div key={`b-${b.field}`} className={s.changeStack}>
                  <span className={fl.mono ? s.fieldCode : s.fieldLabel}>{fl.label}</span>
                  <div className={s.textBox}>
                    <span className={s.boxTag}>{t("plan.now_label")}</span>
                    {bf.mono ? <pre className={s.preVal}>{bf.text}</pre> : <p className={s.longText}>{bf.text}</p>}
                  </div>
                </div>
              );
            }
            return (
              <div key={`b-${b.field}`} className={s.changeRow}>
                <span className={fl.mono ? s.fieldCode : s.fieldLabel}>{fl.label}</span>
                <span className={bf.mono ? `${s.beforeVal} ${s.mono}` : s.beforeVal}>{t("plan.now_value", { value: bf.text })}</span>
              </div>
            );
          })}
        </div>
      )}

      {extra.length > 0 && (
        <div className={hasChangePart ? s.argsSection : s.changeList}>
          {hasChangePart && <span className={s.argsTitle}>{t("plan.args_heading")}</span>}
          {extra.map(([k, v]) => (
            <ArgRow key={k} name={k} value={v} t={t} />
          ))}
        </div>
      )}
    </>
  );
}

// MadeBlocks shows what the items made, once, as soon as it is there (the plan may be running still).
function MadeBlocks({ plan, kept, onCopied, t }: { plan: Plan; kept: Record<number, Made>; onCopied: (n: number) => void; t: Translate }) {
  return (
    <>
      {plan.items
        .filter((it) => (kept[it.n]?.length ?? 0) > 0)
        .map((item) => (
          <div key={`made-${item.n}`} className={s.madeBlock} role="status">
            <p className={s.madeTitle}>{plan.items.length > 1 ? itemName(item, plan.items.length) : t("plan.made_title")}</p>
            {(kept[item.n] ?? []).map((entry, idx) => (
              <div key={entry.key ?? idx}>
                {entry.key && <span className={s.fieldLabel}>{fieldName(entry.key, t).label}</span>}
                <CopyText text={entry.value} />
              </div>
            ))}
            <p className={s.quietLine}>{t("plan.made_once")}</p>
            <button type="button" className={s.textBtn} onClick={() => onCopied(item.n)}>
              {t("plan.made_copied")}
            </button>
          </div>
        ))}
    </>
  );
}

function EndedBody({ plan, t }: { plan: Plan; t: Translate }) {
  if (plan.state === "declined") {
    const where = plan.decided_in === "telegram" || plan.decided_in === "interface" ? t("plan.where." + plan.decided_in) : "";
    const line = where
      ? plan.decided_by
        ? t("plan.declined_by", { who: plan.decided_by, where })
        : t("plan.declined_in", { where })
      : t("plan.declined");
    return <p className={s.quietLine}>{line}</p>;
  }
  if (plan.state === "expired") {
    return <p className={s.quietLine}>{t("plan.expired")}</p>;
  }

  const planReason = detailText(plan.detail, t) || (plan.state === "interrupted" ? t("plan.interrupted") : "");

  const counts = { done: 0, skipped: 0, failed: 0, unknown: 0, left: 0 };
  for (const it of plan.items) {
    if (it.state === "done") counts.done++;
    else if (it.state === "skipped") counts.skipped++;
    else if (it.state === "failed") counts.failed++;
    else if (it.state === "unknown") counts.unknown++;
    else if (it.state === "left") counts.left++;
  }
  const countParts = [
    counts.done > 0 ? t("plan.count.done", { count: counts.done }) : "",
    counts.skipped > 0 ? t("plan.count.skipped", { count: counts.skipped }) : "",
    counts.failed > 0 ? t("plan.count.failed", { count: counts.failed }) : "",
    counts.unknown > 0 ? t("plan.count.unknown", { count: counts.unknown }) : "",
    counts.left > 0 ? t("plan.count.left", { count: counts.left }) : "",
  ].filter(Boolean);

  // Interrupted with nothing executed yet: one quiet line.
  if (plan.state === "interrupted" && counts.done === 0 && counts.failed === 0 && counts.skipped === 0 && counts.unknown === 0) {
    return <p className={s.quietLine}>{planReason}</p>;
  }

  // Failed, unknown, and skipped come first and open (problems first).
  const order: Record<string, number> = { failed: 0, unknown: 1, skipped: 2 };
  const attention = plan.items
    .filter((it) => it.state === "failed" || it.state === "skipped" || it.state === "unknown")
    .sort((a, b) => (order[a.state] ?? 9) - (order[b.state] ?? 9));
  const rest = plan.items.filter((it) => it.state === "done" || it.state === "left");
  const restMixed = counts.done > 0 && counts.left > 0;
  const restParts = [
    counts.done > 0 ? t("plan.count.done", { count: counts.done }) : "",
    counts.left > 0 ? t("plan.count.left", { count: counts.left }) : "",
  ].filter(Boolean);

  return (
    <>
      {planReason && <p className={s.reasonLine}>{planReason}</p>}
      {attention.length > 0 && countParts.length > 0 && <p className={s.counts}>{countParts.join(" · ")}</p>}

      {attention.length > 0 && (
        <ul className={s.attention}>
          {attention.map((item) => {
            const m = itemMarkTone(item.state);
            const reason = detailText(item.detail, t) || (item.state === "unknown" ? t("plan.detail.unknown_outcome") : "");
            const link = itemLink(plan.action, item.args);
            return (
              <li key={item.n} className={s.attentionItem}>
                <div className={s.attentionHead}>
                  <span className={s.itemName}>{itemName(item, plan.items.length)}</span>
                  <Mark tone={m.tone} dot={m.dot}>
                    {t("plan.item_state." + item.state)}
                  </Mark>
                  {link && (item.detail?.code === "missing_field" || item.detail?.code === "rewritten_not_confirmed") && (
                    <Link to={link} className={s.itemLink}>
                      {link.startsWith("/knowledge/") ? t("plan.open_note") : t("plan.open_item")}
                    </Link>
                  )}
                </div>
                {reason && <p className={s.reasonLine}>{reason}</p>}
              </li>
            );
          })}
        </ul>
      )}

      {rest.length > 0 && (
        <details className={s.folded}>
          <summary>{restParts.join(" · ")}</summary>
          <ul className={s.foldedList}>
            {rest.map((item) => {
              const reason = detailText(item.detail, t);
              return (
                <li key={item.n} className={s.foldedItem}>
                  <span className={s.itemName}>{itemName(item, plan.items.length)}</span>
                  {restMixed && item.state === "left" && <Mark>{t("plan.item_state.left")}</Mark>}
                  {reason && <span className={s.summary}>{reason}</span>}
                </li>
              );
            })}
          </ul>
        </details>
      )}
    </>
  );
}

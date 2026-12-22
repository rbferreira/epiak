// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Dialog from "@radix-ui/react-dialog";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { del, getText, post } from "../api/client";
import { gist, toInput, useRetrieval, type Entry, type EntryInput, type Retrieved } from "../api/knowledge";
import { can, useMe } from "../api/session";
import { Empty } from "./Empty";
import { EntryForm } from "./EntryForm";
import { LoadFailed } from "./LoadFailed";
import { Mark } from "./Mark";
import { organizeRetrieval, targetOf, webUrl, type SectionGroup } from "./knowledgeSectionModel";
import { kindTone } from "../routes/knowledgeModel";
import s from "./Knowledge.module.css";

interface Props {
  object: string; // the object, or the incident's root
  incident?: number; // on an incident page
  offered: string[]; // subjects proposed for a new entry
}

type T = (key: string, opts?: Record<string, unknown>) => string;

// why says in words why an entry is shown here (ADR-0015, Retrieval).
export function why(t: T, r: Retrieved): string {
  if (r.reason === "label") return t("knowledge.why.label", { label: r.via.replace(/^label:/, "") });
  if (r.reason === "text") return t("knowledge.why.text");
  return t("knowledge.why." + r.reason, { via: r.via });
}

// KnowledgeSection is what the team knows about an object or an incident (spec 009, US2): on an
// incident, the draft waiting for it first, then "last time" and the runbook, then everything that
// applies with why; and "Copy context", the document every AI feature reads.
export function KnowledgeSection({ object, incident, offered }: Props) {
  const { t } = useTranslation();
  const heading = useId();
  const qc = useQueryClient();
  const operator = can(useMe().data, "operator");
  const q = useRetrieval(incident !== undefined ? { incident } : { object });
  const [adding, setAdding] = useState(false);
  const [notice, setNotice] = useState("");
  const [manual, setManual] = useState<string | null>(null);
  const done = () => void qc.invalidateQueries({ queryKey: ["knowledge"] });
  // The form opening takes the focus from Add; closing gives it back.
  const addBtn = useRef<HTMLButtonElement>(null);
  const formBox = useRef<HTMLDivElement>(null);
  const wasAdding = useRef(false);
  useEffect(() => {
    if (adding && !wasAdding.current) formBox.current?.querySelector<HTMLElement>("select, input, textarea")?.focus();
    if (!adding && wasAdding.current) addBtn.current?.focus();
    wasAdding.current = adding;
  }, [adding]);

  const create = useMutation({
    mutationFn: (input: EntryInput) => post<Entry>("/knowledge", input),
    onSuccess: () => {
      setAdding(false);
      setNotice(t("knowledge.added"));
      done();
    },
  });
  const copy = useMutation({
    mutationFn: () => getText(incident !== undefined ? `/context/incidents/${incident}?format=markdown` : `/context/objects/${object}?format=markdown`),
    onSuccess: async (md) => {
      try {
        await navigator.clipboard.writeText(md);
        setNotice(t("knowledge.copied"));
      } catch {
        setManual(md); // the browser refused the clipboard: show it to copy by hand
      }
    },
  });

  const r = q.data;
  const target = targetOf(object);
  const { featured, runbook, groups } = organizeRetrieval(r, object);
  const sameBadge = target.kind === "host" ? t("knowledge.same_host") : target.kind === "check" ? t("knowledge.same_check") : t("knowledge.same_direct");
  const lastHeading = target.kind === "host" && target.name ? t("knowledge.last_time_on", { name: target.name }) : t("knowledge.last_time");
  const groupTitle = (group: SectionGroup) => {
    if (group.kind === "direct") {
      if (target.kind === "host" && target.name) return t("knowledge.group_this_host", { name: target.name });
      if (target.kind === "check") return t("knowledge.group_this_check");
      return t("knowledge.group_direct");
    }
    if (group.kind === "related") {
      if (group.reason === "neighbour" && group.via) {
        return target.kind === "host" && target.name
          ? t("knowledge.group_neighbour_host", { via: group.via, name: target.name })
          : t("knowledge.group_neighbour", { via: group.via });
      }
      if (group.reason === "label" && group.via) {
        return t("knowledge.group_label", { label: group.via });
      }
      return t("knowledge.group_related");
    }
    return target.kind === "host" ? t("knowledge.group_similar_hosts") : t("knowledge.group_similar");
  };

  return (
    <section id="knowledge" className={s.panel} aria-labelledby={heading}>
      <div className={s.head}>
        <h2 id={heading}>{t("knowledge.section")}</h2>
        <div className={s.tools}>
          <button type="button" className={s.secondary} onClick={() => copy.mutate()} disabled={copy.isPending}>
            {t("knowledge.copy_context")}
          </button>
          {operator && !adding && (
            <button ref={addBtn} type="button" className={s.secondary} onClick={() => setAdding(true)}>
              {t("knowledge.add")}
            </button>
          )}
        </div>
      </div>
      {notice && (
        <p className={s.status} role="status">
          {notice}
        </p>
      )}
      {copy.error && (
        <p className={s.error} role="alert">
          {(copy.error as Error).message}
        </p>
      )}
      {r?.draft && <Draft key={r.draft.id} draft={r.draft} operator={operator} offered={offered} onDone={done} />}
      {featured && (
        <div className={s.last}>
          <div className={s.lastHead}>
            <span className={s.lastLabel}>{lastHeading}</span>
            {featured.sameObject && (
              <Mark tone="s1" dot data-host="">
                {sameBadge}
              </Mark>
            )}
          </div>
          <p className={s.lastFix}>{featured.item.entry.fields.fix || featured.item.entry.title}</p>
          <Link to={`/knowledge/${featured.item.entry.id}`} className={s.lastSrc}>
            {t("knowledge.last_time_open", { title: featured.item.entry.title })}
          </Link>
        </div>
      )}
      {runbook && (
        <p className={s.runbook}>
          <Mark tone={kindTone("runbook")} data-kind="runbook">
            {t("knowledge.kind_short.runbook")}
          </Mark>
          {webUrl(runbook.fields.url) ? (
            <a href={webUrl(runbook.fields.url) ?? undefined} target="_blank" rel="noreferrer noopener">
              {runbook.title}
            </a>
          ) : (
            <Link to={`/knowledge/${runbook.id}`}>{runbook.title}</Link>
          )}
        </p>
      )}
      {adding && (
        <div ref={formBox}>
        <EntryForm
          initial={{ type: "note", title: "", body: "", fields: {}, subjects: offered.slice(0, 1), incidents: incident ? [incident] : [] }}
          offered={offered}
          confirming
          submitLabel={t("knowledge.save")}
          busy={create.isPending}
          error={create.error ? (create.error as Error).message : undefined}
          onSubmit={(input) => create.mutate(input)}
          onCancel={() => setAdding(false)}
        />
        </div>
      )}
      {q.isPending ? (
        <p className={s.calm} role="status" data-motion="wait">
          {t("common.loading")}
        </p>
      ) : !r ? (
        <LoadFailed query={q} />
      ) : r.entries.length === 0 ? (
        !r.draft && <Empty inPanel>{t("knowledge.none")}</Empty>
      ) : (
        groups.map((group) => (
          <div key={group.key} className={s.secGroup}>
            <div className={s.secGroupHead}>
              <span className={s.secGroupTitle}>
                {groupTitle(group)}
                {group.kind === "direct" && (
                  <Mark tone="s1" dot data-host="">
                    {sameBadge}
                  </Mark>
                )}
              </span>
              <span className={s.secGroupCount}>{group.entries.length}</span>
            </div>
            <ul className={s.secEntries}>
              {group.entries.map((e) => (
                <li key={e.entry.id} className={s.secEntry} data-weak={group.kind === "similar" ? "" : undefined}>
                  <div className={s.secEntryMain}>
                    <Link to={`/knowledge/${e.entry.id}`} className={s.secEntryTitle}>
                      {e.entry.title}
                    </Link>
                    {gist(e.entry) && <p className={s.secEntryText}>{gist(e.entry)}</p>}
                  </div>
                  <div className={s.secEntrySide}>
                    <Mark tone={kindTone(e.entry.type)} data-kind={e.entry.type}>
                      {t("knowledge.kind_short." + e.entry.type)}
                    </Mark>
                  </div>
                </li>
              ))}
            </ul>
          </div>
        ))
      )}
      <Dialog.Root open={manual !== null} onOpenChange={(open) => !open && setManual(null)}>
        <Dialog.Portal>
          <Dialog.Overlay data-motion="fade" className={s.overlay} />
          <Dialog.Content className={s.dialog}>
            <Dialog.Title>{t("knowledge.copy_context")}</Dialog.Title>
            <Dialog.Description>{t("knowledge.copy_by_hand")}</Dialog.Description>
            <textarea readOnly value={manual ?? ""} aria-label={t("knowledge.copy_context")} onFocus={(e) => e.currentTarget.select()} />
            <div className={s.buttons}>
              <Dialog.Close className={s.secondary}>{t("common.close")}</Dialog.Close>
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </section>
  );
}

// Draft is the entry waiting for this incident: for an operator, the form to say what fixed it and
// confirm it, or to discard it (SC-004: under a minute).
export function Draft({ draft, operator, offered, onDone }: { draft: Entry; operator: boolean; offered: string[]; onDone: () => void }) {
  const { t } = useTranslation();
  // The form shows the draft as it was when it opened, so the version sent is that one: if someone
  // saved the draft meanwhile, the server answers that it changed, instead of taking what is on
  // the screen over their work.
  const [version] = useState(draft.version);
  const confirm = useMutation({
    mutationFn: (input: EntryInput) => post<Entry>(`/knowledge/${draft.id}/confirm`, input, { ifMatch: version }),
    onSuccess: onDone,
  });
  const discard = useMutation({ mutationFn: () => del(`/knowledge/${draft.id}`, { ifMatch: version }), onSuccess: onDone });
  if (!operator) {
    return <p className={s.status}>{t("knowledge.draft_waiting_viewer")}</p>;
  }
  return (
    <div className={s.last}>
      <span className={s.lastLabel}>{t("knowledge.draft_title")}</span>
      <span className={s.muted}>{t("knowledge.draft_lead")}</span>
      <EntryForm
        key={draft.id}
        initial={toInput(draft)}
        offered={offered}
        confirming
        submitLabel={t("knowledge.confirm")}
        busy={confirm.isPending}
        error={(confirm.error ?? discard.error) ? ((confirm.error ?? discard.error) as Error).message : undefined}
        onSubmit={(input) => confirm.mutate(input)}
        extra={
          <button type="button" className={s.secondary} onClick={() => discard.mutate()} disabled={discard.isPending}>
            {t("knowledge.discard")}
          </button>
        }
      />
    </div>
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Dialog from "@radix-ui/react-dialog";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { del, getText, post } from "../api/client";
import { gist, toInput, useRetrieval, type Entry, type EntryInput, type Retrieved } from "../api/knowledge";
import { can, useMe } from "../api/session";
import { EntryForm } from "./EntryForm";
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
  const byId = new Map((r?.entries ?? []).map((e) => [e.entry.id, e.entry]));
  const last = (r?.last_time ?? []).map((id) => byId.get(id)).find((e): e is Entry => !!e);
  const runbook = r?.entries.find((e) => e.entry.type === "runbook")?.entry;

  return (
    <section id="knowledge" className={s.panel} aria-labelledby={heading}>
      <div className={s.head}>
        <h2 id={heading}>{t("knowledge.section")}</h2>
        <div className={s.tools}>
          <button type="button" className={s.secondary} onClick={() => copy.mutate()} disabled={copy.isPending}>
            {t("knowledge.copy_context")}
          </button>
          {operator && !adding && (
            <button type="button" className={s.secondary} onClick={() => setAdding(true)}>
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
      {r?.draft && <Draft draft={r.draft} operator={operator} offered={offered} onDone={done} />}
      {last && (
        <div className={s.last}>
          <span className={s.lastLabel}>{t("knowledge.last_time")}</span>
          <span className={s.lastFix}>{last.fields.fix || last.title}</span>
          <Link to={`/knowledge/${last.id}`} className={s.why}>
            {t("knowledge.last_time_from", { title: last.title })}
          </Link>
        </div>
      )}
      {runbook && (
        <p className={s.runbook}>
          <span className={s.lastLabel}>{t("knowledge.type.runbook")}</span>{" "}
          {runbook.fields.url ? (
            <a href={runbook.fields.url} target="_blank" rel="noreferrer noopener">
              {runbook.title}
            </a>
          ) : (
            <Link to={`/knowledge/${runbook.id}`}>{runbook.title}</Link>
          )}
        </p>
      )}
      {adding && (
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
      )}
      {q.isPending ? (
        <p className={s.calm} role="status" data-motion="wait">
          {t("common.loading")}
        </p>
      ) : !r || r.entries.length === 0 ? (
        !r?.draft && <p className={s.calm}>{t("knowledge.none")}</p>
      ) : (
        <ul className={s.entries}>
          {r.entries.map((e) => (
            <li key={e.entry.id}>
              <div className={s.entryHead}>
                <span className={s.type}>{t("knowledge.type." + e.entry.type)}</span>
                <Link to={`/knowledge/${e.entry.id}`} className={s.title}>
                  {e.entry.title}
                </Link>
              </div>
              {gist(e.entry) && <p className={s.text}>{gist(e.entry)}</p>}
              <span className={s.why}>{why(t, e)}</span>
            </li>
          ))}
        </ul>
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
function Draft({ draft, operator, offered, onDone }: { draft: Entry; operator: boolean; offered: string[]; onDone: () => void }) {
  const { t } = useTranslation();
  const confirm = useMutation({
    mutationFn: (input: EntryInput) => post<Entry>(`/knowledge/${draft.id}/confirm`, input, { ifMatch: draft.version }),
    onSuccess: onDone,
  });
  const discard = useMutation({ mutationFn: () => del(`/knowledge/${draft.id}`, { ifMatch: draft.version }), onSuccess: onDone });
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

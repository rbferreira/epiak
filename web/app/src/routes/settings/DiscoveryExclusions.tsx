// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, del, get, patch, post } from "../../api/client";
import { Empty } from "../../components/Empty";
import { LoadFailed } from "../../components/LoadFailed";
import { Mark } from "../../components/Mark";
import { When } from "../../components/When";
import { Confirm } from "../../forms/Confirm";
import { Conflict } from "../../forms/Conflict";
import { TextField } from "../../forms/fields";
import { useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import s from "../../forms/Forms.module.css";
import f from "../Form.module.css";
import h from "../Host.module.css";
import { describeEntry, type DiscoveryExclusion } from "../discovery-data";

const message = (e: unknown, fallback: string) => (e instanceof ApiError ? e.message : fallback);

// DiscoveryExclusions is the "Never scanned" section of Settings › Discovery (spec 106, ADR-0018):
// the addresses discovery never touches, as an address, a range of addresses or a network, each with
// a note saying why. It is a list of things in small: the entry, one line of facts, one action.
export function DiscoveryExclusions() {
  const { t } = useTranslation();
  const list = useQuery({ queryKey: ["discovery-exclusions"], queryFn: () => get<{ exclusions: DiscoveryExclusion[]; max: number }>("/discovery/exclusions") });
  const [adding, setAdding] = useState(false);
  const entries = list.data?.exclusions ?? [];
  const full = list.data !== undefined && entries.length >= list.data.max;
  return (
    <section className={f.section} aria-labelledby="discovery-exclusions">
      <div className={f.about}>
        <h2 id="discovery-exclusions">{t("discovery.exclusions_title")}</h2>
        <p>{t("discovery.exclusions_explain")}</p>
      </div>
      <div className={f.form}>
        <LoadFailed query={list} />
        {list.isSuccess && entries.length === 0 && !adding ? (
          <Empty
            action={
              <button type="button" className={f.secondary} onClick={() => setAdding(true)}>
                {t("discovery.add_exclusion")}
              </button>
            }
          >
            {t("discovery.no_exclusions")}
          </Empty>
        ) : (
          <>
            {entries.length > 0 && (
              <ul className={h.list} aria-label={t("discovery.exclusions_title")}>
                {entries.map((e) => (
                  <ExclusionRow key={e.id} entry={e} />
                ))}
              </ul>
            )}
            {adding ? (
              <ExclusionForm entry={null} onDone={() => setAdding(false)} />
            ) : full ? (
              <p className={f.hint}>{t("discovery.exclusions_full", { count: list.data?.max ?? 0 })}</p>
            ) : (
              <div className={f.buttons}>
                <button type="button" className={f.secondary} onClick={() => setAdding(true)}>
                  {t("discovery.add_exclusion")}
                </button>
              </div>
            )}
          </>
        )}
      </div>
    </section>
  );
}

// ExclusionRow is one entry: what it is and how many addresses it covers, the note, a warning when it
// leaves a registered range with nothing to scan, and a way to change it.
function ExclusionRow({ entry: e }: { entry: DiscoveryExclusion }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  return (
    <li>
      <strong className={h.mono}>{e.entry}</strong>
      <span className={h.mono}>
        <Mark mono>{t("discovery.exclusion_kind_" + e.kind)}</Mark> {t("discovery.addresses", { count: e.addresses })} · <When at={e.created_at} since inline />
      </span>
      {e.note && <span className={h.muted}>{e.note}</span>}
      {e.covers.length > 0 && (
        <span className={f.hint} role="status">
          {t("discovery.exclusion_covers", { count: e.covers.length, names: e.covers.join(", ") })}
        </span>
      )}
      {!open && (
        <span className={f.buttons}>
          <button type="button" className={f.secondary} onClick={() => setOpen(true)}>
            {t("checkform.edit")}
          </button>
        </span>
      )}
      {open && <ExclusionForm entry={e} onDone={() => setOpen(false)} />}
    </li>
  );
}

interface ExclusionDraft {
  entry: string;
  note: string;
  version: number;
}

const toDraft = (e: DiscoveryExclusion | null): ExclusionDraft => ({ entry: e?.entry ?? "", note: e?.note ?? "", version: e?.version ?? 0 });

// ExclusionForm adds an entry (entry null) or changes one below its row.
function ExclusionForm({ entry, onDone }: { entry: DiscoveryExclusion | null; onDone: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const path = entry ? `/discovery/exclusions/${entry.id}` : "/discovery/exclusions";
  const reload = async () => toDraft((await get<{ exclusions: DiscoveryExclusion[] }>("/discovery/exclusions")).exclusions.find((x) => x.id === entry?.id) ?? null);
  const form = useForm(toDraft(entry), reload, t("common.network_error"));
  const leave = useUnsaved(form.dirty);
  const d = form.draft;
  const [removing, setRemoving] = useState(false);
  const [removeError, setRemoveError] = useState<string | null>(null);
  const reads = describeEntry(d.entry);

  // What leaves the list or comes back is read from the list, and the ranges' counts follow it.
  const refresh = async () => {
    await qc.invalidateQueries({ queryKey: ["discovery-exclusions"] });
    await qc.invalidateQueries({ queryKey: ["discovery-ranges"] });
    await qc.invalidateQueries({ queryKey: ["discovery-devices"] });
  };

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const ok = await form.submit(async (draft) => {
      const body = { entry: draft.entry.trim(), note: draft.note };
      const saved = entry ? await patch<DiscoveryExclusion>(path, body, { ifMatch: draft.version }) : await post<DiscoveryExclusion>(path, body);
      return toDraft(saved);
    });
    if (ok) {
      await refresh();
      onDone();
    }
  };
  const remove = async () => {
    try {
      await del(path, { ifMatch: d.version });
      await refresh();
      onDone();
    } catch (e) {
      setRemoveError(message(e, t("common.network_error")));
    }
  };

  return (
    <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={entry ? t("discovery.edit_exclusion", { entry: entry.entry }) : t("discovery.add_exclusion")}>
      {form.conflict && <Conflict mine={d} theirs={form.conflict} label={(k) => t("discovery.field_" + k)} onReload={form.takeTheirs} onOverwrite={form.keepMine} />}
      <TextField
        label={t("discovery.field_entry")}
        hint={t("discovery.entry_hint")}
        example="192.0.2.10-192.0.2.20"
        value={d.entry}
        onChange={(v) => form.set("entry", v)}
        error={form.errors.entry}
        spellCheck={false}
      />
      {reads && !form.errors.entry && (
        <p className={f.hint} role="status">
          {t("discovery.entry_reads_" + reads.kind, { count: reads.addresses })}
        </p>
      )}
      <TextField label={t("discovery.field_note")} hint={t("discovery.note_hint")} example="printer, crashes when probed" value={d.note} onChange={(v) => form.set("note", v)} error={form.errors.note} />
      {form.formError && (
        <p className={f.error} role="alert">
          {form.formError}
        </p>
      )}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={form.saving} disabled={form.saving || !form.dirty}>
          {entry ? t("form.save") : t("discovery.create_exclusion")}
        </button>
        <button
          type="button"
          className={f.secondary}
          onClick={() => {
            form.revert();
            onDone();
          }}
        >
          {entry ? t("form.discard") : t("common.cancel")}
        </button>
        {entry && (
          <button
            type="button"
            className={`${f.secondary} ${s.danger}`}
            onClick={() => {
              setRemoveError(null);
              setRemoving(true);
            }}
          >
            {t("discovery.remove_exclusion")}
          </button>
        )}
      </div>
      {entry && (
        <Confirm
          open={removing}
          title={t("discovery.remove_exclusion_title", { entry: entry.entry })}
          consequences={[t("discovery.remove_exclusion_found")]}
          action={t("discovery.remove_exclusion")}
          danger
          error={removeError}
          onConfirm={() => void remove()}
          onCancel={() => {
            setRemoving(false);
            setRemoveError(null);
          }}
        />
      )}
      {leave}
    </form>
  );
}

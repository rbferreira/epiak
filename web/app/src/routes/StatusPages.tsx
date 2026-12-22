// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Dialog from "@radix-ui/react-dialog";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useOutletContext } from "react-router";
import { ApiError, del, get, patch, post } from "../api/client";
import { useLabels } from "../api/labels";
import { CopyText } from "../components/CopyText";
import { Empty } from "../components/Empty";
import { Mark } from "../components/Mark";
import { ChoiceRow } from "../forms/ChoiceRow";
import { Confirm } from "../forms/Confirm";
import f from "./Form.module.css";
import p from "./Panels.module.css";
import {
  blankEntry,
  complete,
  maxEntries,
  splitPages,
  type EntryKind,
  type PageEntry,
  type StatusPage,
} from "./status-pages-data";
import { RowMenu } from "./settings/ListParts";
import c from "./settings/Lists.module.css";
import s from "./StatusPages.module.css";

interface Saved extends StatusPage {
  link?: string;
  public_address_missing?: boolean;
}

interface Made {
  name: string;
  link: string;
  missing: boolean;
}

const asMade = (r: Saved): Made | null =>
  r.link ? { name: r.name, link: r.public_address_missing ? window.location.origin + r.link : r.link, missing: !!r.public_address_missing } : null;

// EntryRow is one object of a page: what it is, which one, and the name the public sees for it.
function EntryRow({
  entry,
  hosts,
  checks,
  labels,
  onChange,
  onRemove,
}: {
  entry: PageEntry;
  hosts: string[];
  checks: { value: string; label: string }[];
  labels: string[];
  onChange: (e: PageEntry) => void;
  onRemove: () => void;
}) {
  const { t } = useTranslation();
  const options: { value: string; label: string }[] =
    entry.kind === "host" ? hosts.map((h) => ({ value: h, label: h })) : entry.kind === "check" ? checks : labels.map((l) => ({ value: l, label: l }));
  return (
    <li className={s.entry}>
      <select aria-label={t("statuspages.entry_kind")} value={entry.kind} onChange={(e) => onChange({ ...blankEntry(e.target.value as EntryKind), display_name: entry.display_name })}>
        <option value="host">{t("statuspages.kind.host")}</option>
        <option value="check">{t("statuspages.kind.check")}</option>
        <option value="label">{t("statuspages.kind.label")}</option>
      </select>
      <select aria-label={t("statuspages.entry_ref")} value={entry.ref} onChange={(e) => onChange({ ...entry, ref: e.target.value })}>
        <option value="">{t("statuspages.choose")}</option>
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
      <input
        aria-label={t("statuspages.entry_name")}
        placeholder={t("statuspages.entry_name_example")}
        value={entry.display_name}
        maxLength={60}
        autoComplete="off"
        onChange={(e) => onChange({ ...entry, display_name: e.target.value })}
      />
      <button type="button" className={f.secondary} onClick={onRemove}>
        {t("statuspages.remove_entry")}
      </button>
    </li>
  );
}

// Editor makes or changes a page. A new page, or a new link, ends on the link, once.
function Editor({ page, onClose }: { page: StatusPage | null; onClose: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const nameId = useId();
  const [name, setName] = useState(page?.name ?? "");
  const [open, setOpen] = useState(page?.open ?? false);
  const [entries, setEntries] = useState<PageEntry[]>(page?.entries ?? [blankEntry()]);
  const [made, setMade] = useState<Made | null>(null);
  const hosts = useQuery({ queryKey: ["hosts", "names"], queryFn: () => get<{ name: string }[]>("/hosts") });
  const checks = useQuery({ queryKey: ["checks", "all"], queryFn: () => get<{ id: number; name: string; host?: string }[]>("/checks") });
  const labels = useLabels();
  const save = useMutation({
    mutationFn: (rotate: boolean) => {
      const body = { name: name.trim(), open, entries: entries.map((e) => ({ ...e, ref: e.ref.trim(), display_name: e.display_name.trim() })), rotate };
      return page ? patch<Saved>(`/status-pages/${page.id}`, body) : post<Saved>("/status-pages", body);
    },
    onSuccess: (r) => {
      void qc.invalidateQueries({ queryKey: ["status-pages"] });
      const m = asMade(r);
      if (m) setMade(m);
      else onClose();
    },
  });
  const submit = (ev: FormEvent) => {
    ev.preventDefault();
    save.mutate(false);
  };
  const setEntry = (i: number, e: PageEntry) => setEntries((all) => all.map((x, j) => (j === i ? e : x)));
  return (
    <Dialog.Root open onOpenChange={(o) => !o && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay data-motion="fade" className={p.overlay} />
        <Dialog.Content className={`${p.dialog} ${s.dialog}`} aria-describedby={undefined}>
          {made ? (
            <>
              <Dialog.Title>{t("statuspages.made_title", { name: made.name })}</Dialog.Title>
              <div className={p.made} role="status">
                <CopyText text={made.link} />
                <p className={p.hint}>{t("statuspages.link_once")}</p>
                {made.missing && <p className={p.hint}>{t("panels.public_missing")}</p>}
              </div>
              <div className={p.dialogButtons}>
                <Dialog.Close className={f.primary}>{t("showpanel.close")}</Dialog.Close>
              </div>
            </>
          ) : (
            <form onSubmit={submit} className={p.newForm}>
              <Dialog.Title>{page ? t("statuspages.edit_title", { name: page.name }) : t("statuspages.new_title")}</Dialog.Title>
              <div className={f.field}>
                <label htmlFor={nameId}>{t("statuspages.name")}</label>
                <input id={nameId} value={name} onChange={(e) => setName(e.target.value)} required maxLength={100} autoComplete="off" autoFocus />
                <p className={p.hint}>{t("statuspages.name_hint")}</p>
              </div>
              <div className={f.field}>
                <span className={f.legend}>{t("statuspages.entries")}</span>
                <p className={p.hint}>{t("statuspages.entries_hint")}</p>
                <ul className={s.entries}>
                  {entries.map((e, i) => (
                    <EntryRow
                      key={i}
                      entry={e}
                      hosts={(hosts.data ?? []).map((h) => h.name)}
                      checks={(checks.data ?? []).map((ck) => ({ value: String(ck.id), label: ck.host ? `${ck.host}/${ck.name}` : ck.name }))}
                      labels={(labels.data?.labels ?? []).map((l) => `${l.key}=${l.value}`)}
                      onChange={(x) => setEntry(i, x)}
                      onRemove={() => setEntries((all) => all.filter((_, j) => j !== i))}
                    />
                  ))}
                </ul>
                <div>
                  <button type="button" className={f.secondary} disabled={entries.length >= maxEntries} onClick={() => setEntries((all) => [...all, blankEntry()])}>
                    {t("statuspages.add_entry")}
                  </button>
                </div>
              </div>
              <ChoiceRow label={t("statuspages.open")} hint={t("statuspages.open_hint")} checked={open} onChange={setOpen} />
              {open && <p className={p.hint}>{t("statuspages.open_warning")}</p>}
              {save.error && <p className={f.error} role="alert">{save.error instanceof ApiError ? save.error.message : String(save.error)}</p>}
              <div className={p.dialogButtons}>
                <button className={f.primary} disabled={save.isPending || !complete(name, entries)}>
                  {page ? t("form.save") : t("statuspages.create")}
                </button>
                <Dialog.Close className={f.secondary}>{page ? t("form.discard") : t("common.cancel")}</Dialog.Close>
              </div>
            </form>
          )}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

// StatusPages is where an administrator publishes, changes and revokes public status pages (spec
// 055, spec 105), the third choice of Charts (spec 107): a list row per live page (name, access mark, objects count in the facts line,
// Edit as the row's action and New link / Revoke behind the toggle).
export default function StatusPages() {
  const { t } = useTranslation();
  const tabs = useOutletContext<ReactNode>();
  const qc = useQueryClient();
  const list = useQuery({ queryKey: ["status-pages"], queryFn: () => get<StatusPage[]>("/status-pages") });
  const [editing, setEditing] = useState<StatusPage | "new" | null>(null);
  const [revoking, setRevoking] = useState<StatusPage | null>(null);
  const [menu, setMenu] = useState<number | null>(null);
  const [made, setMade] = useState<Made | null>(null);
  const revoke = useMutation({
    mutationFn: (id: number) => del(`/status-pages/${id}`),
    onSuccess: () => {
      setRevoking(null);
      void qc.invalidateQueries({ queryKey: ["status-pages"] });
    },
  });
  const rotate = useMutation({
    mutationFn: (x: StatusPage) => patch<Saved>(`/status-pages/${x.id}`, { name: x.name, open: x.open, entries: x.entries, rotate: true }),
    onSuccess: (r) => {
      setMade(asMade(r));
      void qc.invalidateQueries({ queryKey: ["status-pages"] });
    },
  });
  const { live, revoked } = splitPages(list.data ?? []);
  return (
    <section className={p.page}>
      <header className={p.head}>
        <div>
          <h1>{t("statuspages.heading")}</h1>
          <p className={p.lead}>{t("statuspages.explain")}</p>
        </div>
        <div className={p.headActions}>
          {tabs}
          <button type="button" className={f.secondary} onClick={() => setEditing("new")}>
            {t("statuspages.new")}
          </button>
        </div>
      </header>
      {list.isSuccess && live.length === 0 && <Empty>{t("statuspages.none")}</Empty>}
      {live.length > 0 && (
        <div className={c.wrap}>
          <table className={c.table} aria-label={t("statuspages.heading")}>
            <colgroup>
              <col />
              <col style={{ width: 140 }} />
            </colgroup>
            <tbody>
              {live.map((x) => {
                const countText = t("statuspages.objects", { count: x.entries.length });
                const names = x.entries.map((e) => e.display_name).join(", ");
                const facts = names ? `${countText} · ${names}` : countText;
                const items = [
                  { label: t("statuspages.new_link"), onClick: () => rotate.mutate(x) },
                  { label: t("statuspages.revoke"), danger: true, onClick: () => setRevoking(x) },
                ];
                return (
                  <tr key={x.id} className={c.row}>
                    <td className={c.cellMain}>
                      <span className={c.line1}>
                        <span className={c.name}>{x.name}</span>
                        {x.open && <Mark>{t("statuspages.badge_open")}</Mark>}
                        {!x.linked && <Mark dot>{t("statuspages.badge_nolink")}</Mark>}
                      </span>
                      <span className={c.sub} title={facts}>
                        {facts}
                      </span>
                    </td>
                    <td className={c.cellActions}>
                      <span className={c.actions}>
                        <button type="button" className={f.secondary} onClick={() => setEditing(x)}>
                          {t("statuspages.edit")}
                        </button>
                        <RowMenu name={x.name} items={items} open={menu === x.id} onOpen={(o) => setMenu(o ? x.id : null)} />
                      </span>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {rotate.error && <p className={f.error} role="alert">{rotate.error.message}</p>}
      {revoked.length > 0 && (
        <details className={p.revoked}>
          <summary>{t("statuspages.revoked_title", { n: revoked.length })}</summary>
          <ul>
            {revoked.map((x) => (
              <li key={x.id}>
                <strong>{x.name}</strong>
              </li>
            ))}
          </ul>
        </details>
      )}
      {editing && <Editor page={editing === "new" ? null : editing} onClose={() => setEditing(null)} />}
      <Dialog.Root open={made !== null} onOpenChange={(o) => !o && setMade(null)}>
        <Dialog.Portal>
          <Dialog.Overlay data-motion="fade" className={p.overlay} />
          <Dialog.Content className={p.dialog} aria-describedby={undefined}>
            <Dialog.Title>{t("statuspages.made_title", { name: made?.name })}</Dialog.Title>
            <div className={p.made} role="status">
              {made && <CopyText text={made.link} />}
              <p className={p.hint}>{t("statuspages.link_once")}</p>
              <p className={p.hint}>{t("statuspages.old_link_stopped")}</p>
            </div>
            <div className={p.dialogButtons}>
              <Dialog.Close className={f.primary}>{t("showpanel.close")}</Dialog.Close>
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
      <Confirm
        open={revoking !== null}
        title={t("statuspages.revoke_title", { name: revoking?.name })}
        body={t("statuspages.revoke_body")}
        action={t("statuspages.revoke")}
        danger
        busy={revoke.isPending}
        error={revoke.error ? revoke.error.message : null}
        onConfirm={() => revoking && revoke.mutate(revoking.id)}
        onCancel={() => setRevoking(null)}
      />
    </section>
  );
}

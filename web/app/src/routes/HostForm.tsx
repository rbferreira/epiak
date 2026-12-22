// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { del, get, patch } from "../api/client";
import { Confirm } from "../forms/Confirm";
import { Conflict } from "../forms/Conflict";
import { Select, TextField } from "../forms/fields";
import { DependsPicker } from "../forms/DependsPicker";
import { LabelsInput } from "../forms/LabelsInput";
import { useForm } from "../forms/useForm";
import { useUnsaved } from "../forms/useUnsaved";
import f from "./Form.module.css";
import s from "../forms/Forms.module.css";

export interface EditableHost {
  name: string;
  address: string;
  labels: Record<string, string>;
  depends_on: string[];
  host_check: string | null;
  version: number;
}

const editable = (h: EditableHost): EditableHost => ({
  name: h.name,
  address: h.address,
  labels: h.labels ?? {},
  depends_on: h.depends_on ?? [],
  host_check: h.host_check,
  version: h.version,
});

// HostForm changes what a host is (spec 006 story 1): its address, labels, the check that says
// whether it is up, and what it depends on. Sent as one PATCH with the version shown (FR-003).
export function HostForm({ host, checks, onDone }: { host: EditableHost; checks: string[]; onDone: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const enc = encodeURIComponent(host.name);
  const reload = async () => editable(await get<EditableHost>(`/hosts/${enc}`));
  const form = useForm(editable(host), reload, t("common.network_error"));
  const leave = useUnsaved(form.dirty);
  const d = form.draft;

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const labels = Object.fromEntries(Object.entries(d.labels).filter(([k]) => k.trim() !== ""));
    const ok = await form.submit((draft) =>
      patch<EditableHost>(
        `/hosts/${enc}`,
        { address: draft.address.trim(), labels, depends_on: draft.depends_on, host_check: draft.host_check },
        { ifMatch: draft.version },
      ).then(editable),
    );
    if (ok) {
      // Only the host itself is waited for (its version, for the next edit), never the page's charts.
      void qc.invalidateQueries({ queryKey: ["host", host.name] });
      await qc.refetchQueries({ queryKey: ["host", host.name], exact: true }, { cancelRefetch: false });
      onDone();
    }
  };

  const label = (k: string) => t(k === "host_check" ? "hostform.host_check" : "host." + k);
  return (
    <form className={`${f.form} ${f.box}`} onSubmit={save} noValidate aria-label={t("hostform.title", { name: host.name })}>
      <h2>{t("hostform.title", { name: host.name })}</h2>
      {form.conflict && <Conflict mine={d} theirs={form.conflict} label={label} onReload={form.takeTheirs} onOverwrite={form.keepMine} />}
      <TextField
        label={t("host.address")}
        hint={t("hostform.address_hint")}
        example="192.0.2.10 · db1.example.com"
        value={d.address}
        onChange={(v) => form.set("address", v)}
        error={form.errors.address}
        required
        spellCheck={false}
      />
      <LabelsInput label={t("host.labels")} hint={t("hostform.labels_hint")} value={d.labels} onChange={(v) => form.set("labels", v)} error={form.errors.labels} />
      <Select
        label={t("hostform.host_check")}
        hint={t("hostform.host_check_hint")}
        value={d.host_check ?? ""}
        onChange={(v) => form.set("host_check", v === "" ? null : v)}
        error={form.errors.host_check}
        options={[{ value: "", label: t("hostform.host_check_none") }, ...checks.map((c) => ({ value: c, label: c }))]}
      />
      <DependsPicker
        value={d.depends_on}
        onChange={(next) => form.set("depends_on", next)}
        exclude={host.name}
        error={form.errors.depends_on}
        hint={t("hostform.depends_hint")}
      />
      {form.formError && (
        <p className={f.error} role="alert">
          {form.formError}
        </p>
      )}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={form.saving} disabled={form.saving || !form.dirty}>
          {t("form.save")}
        </button>
        <button type="button" className={f.secondary} onClick={onDone}>
          {t("form.discard")}
        </button>
      </div>
      {leave}
    </form>
  );
}

// RemoveHost removes a host after saying what goes with it (FR-004): its checks and agent go, its
// history stays, and hosts that depended on it lose that dependency. A host a reader reads comes
// back at the next read, so the dialog says so and offers to disable it instead (spec 020).
export function RemoveHost({ host, version, checks, reader, disabled, proxmox }: { host: string; version: number; checks: number; reader?: string; disabled?: boolean; proxmox?: boolean }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const hintId = useId();
  // A host a Proxmox VE cluster reads is refused by the server (409): the action is shown disabled,
  // with the reason beside it, rather than offered (spec 035, #101).
  if (proxmox) {
    const hint = t("hostform.remove_owned");
    return (
      <>
        <button type="button" className={`${f.secondary} ${s.danger}`} disabled title={hint} aria-describedby={hintId}>
          {t("hostform.remove")}
        </button>
        <p id={hintId} className={f.hint}>
          {hint}
        </p>
      </>
    );
  }
  const remove = async () => {
    setBusy(true);
    setError(null);
    try {
      await del(`/hosts/${encodeURIComponent(host)}`, { ifMatch: version });
      await qc.invalidateQueries({ queryKey: ["overview"] });
      navigate("/hosts");
    } catch (e) {
      setError(e instanceof Error ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };
  const disableInstead = async () => {
    setBusy(true);
    setError(null);
    try {
      await patch(`/hosts/${encodeURIComponent(host)}`, { disabled: true }, { ifMatch: version });
      await qc.invalidateQueries();
      setOpen(false);
    } catch (e) {
      setError(e instanceof Error ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };
  const consequences = [t("hostform.remove_checks", { count: checks }), t("hostform.remove_agent"), t("hostform.remove_deps"), t("hostform.remove_history")];
  if (reader) consequences.unshift(t("hostform.remove_reader", { reader }));
  return (
    <>
      <button type="button" className={`${f.secondary} ${s.danger}`} onClick={() => setOpen(true)}>
        {t("hostform.remove")}
      </button>
      <Confirm
        open={open}
        title={t("hostform.remove_title", { name: host })}
        consequences={consequences}
        action={t("hostform.remove")}
        danger
        busy={busy}
        error={error}
        extra={
          reader && !disabled ? (
            <p>
              {t("hostform.remove_instead")}{" "}
              <button type="button" className={f.secondary} aria-busy={busy} disabled={busy} onClick={disableInstead}>
                {t("hostswitch.disable")}
              </button>
            </p>
          ) : undefined
        }
        onConfirm={remove}
        onCancel={() => setOpen(false)}
      />
    </>
  );
}

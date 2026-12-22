// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Fragment, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, del, get, patch, post } from "../../api/client";
import { useMe } from "../../api/session";
import { ChoiceRow } from "../../forms/ChoiceRow";
import { Confirm } from "../../forms/Confirm";
import { Select, TextField } from "../../forms/fields";
import { useUnsaved } from "../../forms/useUnsaved";
import { Conflict } from "../../forms/Conflict";
import { placeError, useForm } from "../../forms/useForm";
import { Mark } from "../../components/Mark";
import { Sessions } from "../../components/Sessions";
import { SettingsFrame } from "../../components/SettingsFrame";
import f from "../Form.module.css";
import { RowMenu, useView, ViewCounters } from "./ListParts";
import c from "./Lists.module.css";
import { inView, missing, sorted, userViews, viewCounts, type Policy, type UserRow, type UserView } from "./usersModel";

interface User extends UserRow {
  language?: string;
  version: number;
}

const roles = ["viewer", "operator", "admin"] as const;

// Users is who may sign in and what they may do (spec 006 story 4), as a list of things (DESIGN.md
// §4): who signs in with a password only, whom the two-factor policy asks for more (spec 089), and
// each user's sessions. The API keeps at least one enabled administrator; its refusal is shown as
// it says it.
export default function Users() {
  const { t } = useTranslation();
  const list = useQuery({ queryKey: ["users"], queryFn: () => get<User[]>("/users") });
  const policy = useQuery({ queryKey: ["two-factor-policy"], queryFn: () => get<{ policy: Policy }>("/settings/two-factor") });
  const [adding, setAdding] = useState(false);
  const [menu, setMenu] = useState<number | null>(null);
  const [open, setOpen] = useState<{ id: number; pane: "edit" | "sessions" } | null>(null);
  const p = policy.data?.policy;
  const all = list.data ?? [];
  const n = viewCounts(all);
  const needed = all.filter((u) => missing(u, p)).length;
  const [view, choose] = useView<UserView>(userViews, list.isSuccess ? "all" : null);
  const rows = view ? sorted(all, p).filter((u) => inView(u, view)) : [];
  return (
    <SettingsFrame
      area="users"
      wide
      actions={
        <button type="button" className={adding ? f.secondary : f.primary} disabled={adding} onClick={() => setAdding(true)}>
          {t("users.add")}
        </button>
      }
    >
      {adding && <AddUser onDone={() => setAdding(false)} />}
      <ViewCounters
        label={t("users.views")}
        view={view}
        onChoose={choose}
        views={[
          { view: "all", label: t("users.view_all"), count: list.data ? n.all : undefined },
          {
            view: "password_only",
            label: t("users.view_password_only"),
            count: list.data ? n.password_only : undefined,
            context: needed > 0 ? t("users.needed", { count: needed }) : "",
            alert: needed > 0,
          },
          { view: "disabled", label: t("users.view_disabled"), count: list.data ? n.disabled : undefined },
        ]}
      />
      {p === "off" && <p className={c.notice}>{t("users.policy_off")}</p>}
      {list.data && rows.length === 0 && <p className={c.empty}>{t("users.none_here")}</p>}
      {rows.length > 0 && (
        <div className={c.wrap}>
          <table className={c.table} aria-label={t("settings.area.users.title")}>
            <colgroup>
              <col />
              <col style={{ width: "9rem" }} />
              <col style={{ width: "11rem" }} />
              <col style={{ width: "9rem" }} />
            </colgroup>
            <thead>
              <tr>
                <th scope="col">{t("users.username")}</th>
                <th scope="col">{t("users.role")}</th>
                <th scope="col">{t("users.col_two_factor")}</th>
                <th scope="col">
                  <span className={c.sr}>{t("sessions.col_action")}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((u) => (
                <UserLine
                  key={u.id + ":" + u.version}
                  user={u}
                  policy={p}
                  menuOpen={menu === u.id}
                  onMenu={(o) => setMenu(o ? u.id : null)}
                  pane={open?.id === u.id ? open.pane : null}
                  onPane={(pane) => setOpen(pane ? { id: u.id, pane } : null)}
                />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </SettingsFrame>
  );
}

// UserLine is a user's row and, below it when open, the form that changes them or their sessions.
function UserLine({ user: u, policy, menuOpen, onMenu, pane, onPane }: {
  user: User;
  policy: Policy | undefined;
  menuOpen: boolean;
  onMenu: (open: boolean) => void;
  pane: "edit" | "sessions" | null;
  onPane: (pane: "edit" | "sessions" | null) => void;
}) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const me = useMe().data;
  const [removing, setRemoving] = useState(false);
  const [resetting, setResetting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const done = () => qc.invalidateQueries({ queryKey: ["users"] });
  const remove = async () => {
    try {
      await del(`/users/${u.id}`, { ifMatch: u.version });
      setRemoving(false);
      await done();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
      setRemoving(false);
    }
  };
  const reset = async () => {
    try {
      await post(`/users/${u.id}/two-factor/reset`);
      setResetting(false);
      await done();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
      setResetting(false);
    }
  };
  const isMe = me?.id === u.id;
  const needs = missing(u, policy);
  const items = [
    { label: t("users.sessions"), onClick: () => onPane("sessions") },
    ...(u.two_factor && !isMe ? [{ label: t("users.reset_two_factor"), onClick: () => setResetting(true) }] : []),
    { label: t("users.remove"), danger: true, onClick: () => setRemoving(true) },
  ];
  return (
    <Fragment>
      <tr className={c.row} data-rule={needs ? "medium" : undefined} data-quiet={u.disabled ? "" : undefined}>
        <td>
          <div className={c.line1}>
            <span className={`${c.name} ${c.mono}`}>{u.username}</span>
            {isMe && <Mark data-level="quiet">{t("users.you")}</Mark>}
            {u.disabled && <Mark data-level="quiet">{t("users.disabled")}</Mark>}
          </div>
          <div className={c.meta}>
            <span>{u.disabled ? t("users.disabled") : t("users.enabled")}</span>
            {needs && <span>{t("users.asked_at_sign_in")}</span>}
          </div>
        </td>
        <td>{t("role." + u.role)}</td>
        <td>{u.two_factor ? t("users.two_factor_on") : needs ? <Mark tone="medium">{t("users.password_only")}</Mark> : <span className={c.muted}>{t("users.password_only")}</span>}</td>
        <td className={c.cellActions}>
          <span className={c.actions}>
            <button type="button" className={f.secondary} aria-expanded={pane === "edit"} onClick={() => onPane(pane === "edit" ? null : "edit")}>
              {t("checkform.edit")}
            </button>
            <RowMenu name={u.username} items={items} open={menuOpen} onOpen={onMenu} />
          </span>
        </td>
      </tr>
      {(pane || error) && (
        <tr className={c.formRow}>
          <td colSpan={4}>
            {error && (
              <p className={f.error} role="alert">
                {error}
              </p>
            )}
            {pane === "edit" && <EditUser user={u} onClose={() => onPane(null)} />}
            {pane === "sessions" && (
              <div className={`${f.form} ${f.box}`}>
                <h2>{t("sessions.of", { name: u.username })}</h2>
                <Sessions userId={u.id} name={u.username} />
                <div className={f.buttons}>
                  <button type="button" className={f.secondary} onClick={() => onPane(null)}>
                    {t("common.close")}
                  </button>
                </div>
              </div>
            )}
          </td>
        </tr>
      )}
      <Confirm
        open={removing}
        title={t("users.remove_title", { name: u.username })}
        consequences={[t("users.remove_sessions"), t("users.remove_audit")]}
        action={t("users.remove")}
        danger
        onConfirm={remove}
        onCancel={() => setRemoving(false)}
      />
      <Confirm
        open={resetting}
        title={t("users.reset_title", { name: u.username })}
        consequences={[t("users.reset_codes"), t("users.reset_sessions"), requiresNote(policy, u, t)]}
        action={t("users.reset_two_factor")}
        danger
        onConfirm={reset}
        onCancel={() => setResetting(false)}
      />
    </Fragment>
  );
}

function requiresNote(policy: Policy | undefined, u: User, t: (k: string) => string): string {
  return policy === "everyone" || (policy === "admins" && u.role === "admin") ? t("users.reset_again") : t("users.reset_password_only");
}

// EditUser changes the role and whether the person may sign in, saved or cancelled as a whole
// (spec 030). A role change asks for the password again (spec 089).
function EditUser({ user: u, onClose }: { user: User; onClose: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const toDraft = (x: User) => ({ role: x.role, disabled: x.disabled, version: x.version });
  const form = useForm(
    toDraft(u),
    async () => {
      const fresh = (await get<User[]>("/users")).find((x) => x.id === u.id);
      if (!fresh) throw new Error("gone");
      return toDraft(fresh);
    },
    t("common.network_error"),
  );
  const { draft, errors, formError, saving, dirty } = form;
  const leave = useUnsaved(dirty);
  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const body: Record<string, unknown> = {};
    if (draft.role !== form.base.role) body.role = draft.role;
    if (draft.disabled !== form.base.disabled) body.disabled = draft.disabled;
    const ok = await form.submit(async (d) => {
      await patch(`/users/${u.id}`, body, { ifMatch: d.version });
      await qc.invalidateQueries({ queryKey: ["users"] });
      return d;
    });
    if (ok) onClose();
  };
  return (
    <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={t("users.edit", { name: u.username })}>
      {form.conflict && (
        <Conflict
          mine={draft}
          theirs={form.conflict}
          label={(k) => (k === "role" ? t("users.role") : t("users.can_sign_in"))}
          onReload={form.takeTheirs}
          onOverwrite={form.keepMine}
        />
      )}
      <Select
        label={t("users.role")}
        hint={t("users.role_hint")}
        value={draft.role}
        onChange={(v) => form.set("role", v as User["role"])}
        error={errors.role}
        options={roles.map((r) => ({ value: r, label: t("role." + r) }))}
      />
      <ChoiceRow label={t("users.can_sign_in")} hint={t("users.can_sign_in_hint")} checked={!draft.disabled} onChange={(v) => form.set("disabled", !v)} />
      {errors.disabled && (
        <p className={f.error} role="alert">
          {errors.disabled}
        </p>
      )}
      {formError && (
        <p className={f.error} role="alert">
          {formError}
        </p>
      )}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={saving} disabled={saving || !dirty}>
          {t("form.save")}
        </button>
        <button type="button" className={f.secondary} onClick={onClose}>
          {t("form.discard")}
        </button>
      </div>
      {leave}
    </form>
  );
}

function AddUser({ onDone }: { onDone: () => void }) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const [u, setU] = useState({ username: "", password: "", role: "operator", language: i18n.language });
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const leave = useUnsaved(u.username !== "" || u.password !== "");
  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    setSaving(true);
    try {
      await post("/users", u);
      await qc.invalidateQueries({ queryKey: ["users"] });
      onDone();
    } catch (e) {
      const p = placeError(e, t("common.network_error"));
      setErrors(p.fields);
      setFormError(p.form);
    } finally {
      setSaving(false);
    }
  };
  return (
    <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={t("users.add")}>
      <h2>{t("users.add")}</h2>
      <TextField label={t("users.username")} value={u.username} onChange={(v) => setU({ ...u, username: v })} error={errors.username} required autoComplete="off" />
      <TextField label={t("users.password")} hint={t("users.password_hint")} type="password" value={u.password} onChange={(v) => setU({ ...u, password: v })} error={errors.password} required autoComplete="new-password" />
      <Select label={t("users.role")} hint={t("users.role_hint")} value={u.role} onChange={(v) => setU({ ...u, role: v })} options={roles.map((r) => ({ value: r, label: t("role." + r) }))} />
      <Select label={t("channels.field_language")} value={u.language} onChange={(v) => setU({ ...u, language: v })} options={["en", "pt-BR"].map((l) => ({ value: l, label: t("language." + l) }))} />
      {formError && (
        <p className={f.error} role="alert">
          {formError}
        </p>
      )}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={saving} disabled={saving}>
          {t("users.create")}
        </button>
        <button type="button" className={f.secondary} onClick={onDone}>
          {t("common.cancel")}
        </button>
      </div>
      {leave}
    </form>
  );
}


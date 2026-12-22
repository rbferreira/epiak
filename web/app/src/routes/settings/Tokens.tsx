// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { ApiError, del, get, post } from "../../api/client";
import { CopyText } from "../../components/CopyText";
import { Empty } from "../../components/Empty";
import { SettingsFrame } from "../../components/SettingsFrame";
import { LoadFailed } from "../../components/LoadFailed";
import { formatTime, useTimeZone } from "../../components/Time";
import { Confirm } from "../../forms/Confirm";
import { Select, TextField } from "../../forms/fields";
import { placeError } from "../../forms/useForm";
import s from "../../forms/Forms.module.css";
import f from "../Form.module.css";
import h from "../Host.module.css";

interface Token {
  id: number;
  name: string;
  prefix: string;
  scope: "read" | "read-write";
  expires_at: string | null;
  last_used_at: string | null;
}

// Tokens are for scripts and other tools, such as Grafana (spec 006 story 4). A new token's value
// is shown once, here, and never again (Principle VI).
export default function Tokens() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const ids = { list: useId(), create: useId() };
  const list = useQuery({ queryKey: ["tokens"], queryFn: () => get<Token[]>("/tokens") });
  const [name, setName] = useState("");
  const [scope, setScope] = useState<Token["scope"]>("read");
  const [value, setValue] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const creatingRef = useRef(false);
  const [revoking, setRevoking] = useState<Token | null>(null);
  const [revokingBusy, setRevokingBusy] = useState(false);
  const revokingRef = useRef(false);
  const when = (iso: string | null) => (iso ? formatTime(iso, i18n.language, tz) : "—");

  const cancel = () => {
    const st = window.history.state as { idx?: number } | null;
    if (typeof st?.idx === "number" && st.idx > 0) navigate(-1);
    else navigate("/settings");
  };

  const create = async (ev: FormEvent) => {
    ev.preventDefault();
    if (creatingRef.current) return;
    creatingRef.current = true;
    setCreating(true);
    setError(null);
    try {
      const out = await post<{ value_once: string }>("/tokens", { name, scope });
      setValue(out.value_once);
      setName("");
      await qc.invalidateQueries({ queryKey: ["tokens"] });
    } catch (e) {
      const p = placeError(e, t("common.network_error"));
      setError(Object.values(p.fields)[0] ?? p.form);
    } finally {
      creatingRef.current = false;
      setCreating(false);
    }
  };
  const revoke = async () => {
    if (!revoking || revokingRef.current) return;
    revokingRef.current = true;
    setRevokingBusy(true);
    try {
      await del(`/tokens/${revoking.id}`);
      setRevoking(null);
      await qc.invalidateQueries({ queryKey: ["tokens"] });
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
      setRevoking(null);
    } finally {
      revokingRef.current = false;
      setRevokingBusy(false);
    }
  };

  const tokens = list.data ?? [];
  return (
    <SettingsFrame area="tokens">
      {value && (
        <div className={f.done} role="status">
          <p className={f.ok}>{t("tokens.created")}</p>
          <CopyText text={value} />
          <p className={f.hint}>{t("channels.secret_once")}</p>
        </div>
      )}
      <div className={f.sections}>
        <section className={f.section} aria-labelledby={ids.list}>
          <div className={f.about}>
            <h2 id={ids.list}>{t("tokens.list")}</h2>
            <p>{t("tokens.list_explain")}</p>
          </div>
          <LoadFailed query={list} />
          {list.isSuccess && tokens.length === 0 ? (
            <Empty>{t("tokens.none")}</Empty>
          ) : (
            <ul className={`${h.list} ${h.stack}`}>
              {tokens.map((tk) => (
                <li key={tk.id}>
                  <strong className={h.mono}>{tk.name}</strong>
                  <span className={h.mono}>{tk.prefix}…</span>
                  <span className={h.muted}>
                    {tk.scope === "read" ? t("tokens.scope_read") : t("tokens.scope_read_write")} · {t("tokens.last_used", { when: when(tk.last_used_at) })}
                  </span>
                  <button type="button" className={`${f.secondary} ${s.danger}`} onClick={() => setRevoking(tk)}>
                    {t("tokens.revoke")}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </section>
        <section className={f.section} aria-labelledby={ids.create}>
          <div className={f.about}>
            <h2 id={ids.create}>{t("tokens.create")}</h2>
            <p>{t("tokens.create_explain")}</p>
          </div>
          <form className={`${f.form} ${f.box}`} onSubmit={create} aria-label={t("tokens.create")}>
            <TextField label={t("tokens.name")} hint={t("tokens.name_hint")} example="grafana" value={name} onChange={setName} required autoComplete="off" />
            <Select
              label={t("tokens.scope")}
              hint={t("tokens.scope_hint")}
              value={scope}
              onChange={(v) => setScope(v as Token["scope"])}
              options={[
                { value: "read", label: t("tokens.scope_read") },
                { value: "read-write", label: t("tokens.scope_read_write") },
              ]}
            />
            {error && (
              <p className={f.error} role="alert">
                {error}
              </p>
            )}
            <div className={f.buttons}>
              <button className={f.primary} aria-busy={creating} disabled={creating}>
                {t("tokens.create")}
              </button>
              <button type="button" className={f.secondary} onClick={cancel}>
                {t("common.cancel")}
              </button>
            </div>
          </form>
        </section>
      </div>
      <Confirm
        open={revoking !== null}
        title={t("tokens.revoke_title", { name: revoking?.name ?? "" })}
        consequences={[t("tokens.revoke_effect")]}
        action={t("tokens.revoke")}
        danger
        busy={revokingBusy}
        onConfirm={revoke}
        onCancel={() => {
          if (!revokingRef.current) setRevoking(null);
        }}
      />
    </SettingsFrame>
  );
}

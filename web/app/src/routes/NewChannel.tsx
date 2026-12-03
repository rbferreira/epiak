// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import { SettingsFrame } from "../components/SettingsFrame";
import { ApiError, post } from "../api/client";
import { CopyText } from "../components/CopyText";
import { emptyMore, isMoreKind, moreBody, MoreChannelFields, moreKinds, type MoreFields } from "./settings/ChannelKinds";
import s from "./Form.module.css";

interface Channel {
  id: number;
  name: string;
  secret_once?: string;
}

// NewChannel adds a channel and sends it a test (US4, spec 006 story 2): Telegram, webhook, and the
// kinds of spec 037 (email, ntfy, Discord, Slack). A bot token, a password or a webhook address is a
// secret: sent once and never shown again (FR-016); a webhook's signing secret is made by Epiak and
// shown once, here.
const kinds = ["telegram", "webhook", ...moreKinds] as const;
type Kind = (typeof kinds)[number];

export default function NewChannel() {
  const { t, i18n } = useTranslation();
  const navigate = useNavigate();
  const ids = { name: useId(), chat: useId(), token: useId(), lang: useId(), url: useId() };
  const cancel = () => {
    const st = window.history.state as { idx?: number } | null;
    if (typeof st?.idx === "number" && st.idx > 0) navigate(-1);
    else navigate("/settings/channels");
  };
  const [kind, setKind] = useState<Kind>("telegram");
  const [more, setMore] = useState<MoreFields>(emptyMore);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [channel, setChannel] = useState<Channel | null>(null);
  const [test, setTest] = useState<{ ok: boolean; error?: string } | null>(null);

  const submit = async (ev: FormEvent<HTMLFormElement>) => {
    ev.preventDefault();
    const f = new FormData(ev.currentTarget);
    setBusy(true);
    setError("");
    try {
      const name = String(f.get("name")).trim();
      const language = String(f.get("lang"));
      setChannel(
        await post<Channel>(
          "/channels",
          isMoreKind(kind)
            ? { name, kind, language, ...moreBody(kind, more) }
            : kind === "telegram"
            ? {
                name: String(f.get("name")).trim(),
                kind,
                chat_id: String(f.get("chat")).trim(),
                secret: String(f.get("token")).trim(),
                language: String(f.get("lang")),
              }
            : { name: String(f.get("name")).trim(), kind, url: String(f.get("url")).trim(), language: String(f.get("lang")) },
        ),
      );
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };

  const sendTest = async () => {
    if (!channel) return;
    setBusy(true);
    setTest(null);
    try {
      setTest(await post<{ ok: boolean; error?: string }>(`/channels/${channel.id}/test`));
    } catch (e) {
      setTest({ ok: false, error: e instanceof ApiError ? e.message : t("common.network_error") });
    } finally {
      setBusy(false);
    }
  };

  if (channel) {
    return (
      <SettingsFrame title={t("newchannel.added", { name: channel.name })} description={null} parent={{ to: "/settings/channels", label: t("settings.area.channels.title") }}>
        {channel.secret_once && (
          <div className={s.done}>
            <p className={s.hint}>{t("channels.signing_secret_hint")}</p>
            <CopyText text={channel.secret_once} />
            <p className={s.hint}>{t("channels.secret_once")}</p>
          </div>
        )}
        <p className={s.hint}>{t("newchannel.test_explain")}</p>
        <div className={s.buttons}>
          <Link className={s.primary} to={`/settings/channels/${channel.id}`}>
            {t("channels.open")}
          </Link>
          <button type="button" className={s.secondary} onClick={sendTest} aria-busy={busy} disabled={busy}>
            {t("newchannel.test")}
          </button>
        </div>
        {test &&
          (test.ok ? (
            <p className={s.ok} role="status">
              {t(kind === "telegram" ? "newchannel.test_ok" : "newchannel.test_ok_other")}
            </p>
          ) : (
            <p className={s.bad} role="alert">
              {t("newchannel.test_failed", { error: test.error ?? "" })}
            </p>
          ))}
      </SettingsFrame>
    );
  }

  return (
    <SettingsFrame title={t("newchannel.heading")} description={t("newchannel.explain")} parent={{ to: "/settings/channels", label: t("settings.area.channels.title") }}>
      <form className={s.form} onSubmit={submit}>
        <fieldset className={s.choices}>
          <legend className={s.legend}>{t("channels.kind")}</legend>
          {kinds.map((k) => (
            <label key={k} className={s.choice}>
              <input type="radio" name="kind" value={k} checked={kind === k} onChange={() => setKind(k)} />
              <strong>{t("channels.kind_" + k)}</strong>
              <span>{t("channels." + k + "_explain")}</span>
            </label>
          ))}
        </fieldset>
        <div className={s.field}>
          <label htmlFor={ids.name}>{t("newchannel.name")}</label>
          <input id={ids.name} name="name" required defaultValue={kind} key={kind} autoComplete="off" />
        </div>
        {kind === "webhook" && (
          <div className={s.field}>
            <label htmlFor={ids.url}>{t("channels.field_url")}</label>
            <input id={ids.url} name="url" type="url" required spellCheck={false} />
          </div>
        )}
        {isMoreKind(kind) && <MoreChannelFields kind={kind} value={more} set={(k, v) => setMore((m) => ({ ...m, [k]: v }))} creating />}
        {kind === "telegram" && (
        <>
        <div className={s.field}>
          <label htmlFor={ids.token}>{t("newchannel.token")}</label>
          <input id={ids.token} name="token" type="password" required autoComplete="off" spellCheck={false} />
          <p className={s.hint}>{t("newchannel.token_hint")}</p>
        </div>
        <div className={s.field}>
          <label htmlFor={ids.chat}>{t("newchannel.chat")}</label>
          <input id={ids.chat} name="chat" required autoComplete="off" spellCheck={false} inputMode="numeric" />
          <p className={s.hint}>{t("newchannel.chat_hint")}</p>
        </div>
        </>
        )}
        <div className={s.field}>
          <label htmlFor={ids.lang}>{t("newchannel.language")}</label>
          <select id={ids.lang} name="lang" defaultValue={i18n.language}>
            <option value="en">{t("language.en")}</option>
            <option value="pt-BR">{t("language.pt-BR")}</option>
          </select>
        </div>
        {error && (
          <p className={s.error} role="alert">
            {error}
          </p>
        )}
        <div className={s.buttons}>
          <button className={s.primary} aria-busy={busy} disabled={busy}>
            {t("newchannel.submit")}
          </button>
          <button type="button" className={s.secondary} onClick={cancel}>
            {t("common.cancel")}
          </button>
        </div>
      </form>
    </SettingsFrame>
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, del, get, patch, post } from "../api/client";
import { serverNow } from "../api/clock";
import { changePassword, meKey, useMe } from "../api/session";
import { languages, setLanguage, type Language } from "../i18n";
import { Segmented } from "../components/Segmented";
import { formatTime, useTimeZone } from "../components/Time";
import { lookHasOwnBars, setAppearance, storedAppearance, type Appearance } from "../theme/theme";
import { LookChoice } from "../components/LookChoice";
import { ChoiceRow } from "../forms/ChoiceRow";
import { SaveBar } from "../forms/SaveBar";
import { useUnsaved } from "../forms/useUnsaved";
import { SettingsFrame } from "../components/SettingsFrame";
import { Sessions } from "../components/Sessions";
import { TwoFactorSection } from "../components/TwoFactor";
import { linkOpen, type IssuedLink } from "./telegram-link";
import f from "./Form.module.css";

// TelegramLink is the signed-in user's Telegram account (spec 061), as the profile reads it.
interface TelegramLink {
  linked: boolean;
  telegram_name?: string;
  linked_at?: string;
  channel: boolean;
}
const telegramKey = ["me-telegram"];

// MySettings is what a user changes for themself (FR-012): language and the UTC switch, kept on
// the server for every device; the appearance (spec 007, FR-011), kept on this device; and the
// password.
export default function MySettings() {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const tz = useTimeZone();
  const me = useMe().data;
  const ids = { localeForm: useId(), lang: useId(), current: useId(), next: useId(), confirm: useId() };
  const [revokeTokens, setRevokeTokens] = useState(false);
  const [issued, setIssued] = useState<IssuedLink | null>(null);
  const telegram = useQuery({
    queryKey: telegramKey,
    queryFn: () => get<TelegramLink>("/me/telegram"),
    // While a link waits for Start in Telegram, the profile asks again until the bot has linked the account.
    refetchInterval: (q) => (issued && !q.state.data?.linked && linkOpen(issued, serverNow()) ? 4000 : false),
  });
  const startLink = useMutation({
    mutationFn: () => post<IssuedLink>("/me/telegram/link"),
    onSuccess: (d) => setIssued(d),
  });
  const unlink = useMutation({
    mutationFn: () => del("/me/telegram"),
    onSuccess: async () => {
      setIssued(null);
      await qc.invalidateQueries({ queryKey: telegramKey });
    },
  });
  const [look, setLook] = useState<Appearance>(storedAppearance());
  const choose = <K extends keyof Appearance>(k: K, v: Appearance[K]) => {
    setAppearance(k, v);
    setLook((a) => ({ ...a, [k]: v }));
  };
  const ownBars = lookHasOwnBars(look.look);
  const [prefSaved, setPrefSaved] = useState(false);
  const [pwMsg, setPwMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [pwBusy, setPwBusy] = useState(false);
  const pwBusyRef = useRef(false);

  const prefs = useMutation({
    mutationFn: (body: { language?: string; utc?: boolean }) => patch(`/users/${me?.id}`, body, { ifMatch: me?.version }),
    onSuccess: async (_d, body) => {
      if (body.language) await setLanguage(body.language as Language);
      await qc.invalidateQueries({ queryKey: meKey });
    },
  });
  // The language and the time zone are kept on the server for every device: chosen here, saved with Save.
  const [pref, setPref] = useState<{ language?: string; utc?: boolean }>({});
  const language = pref.language ?? me?.language ?? "";
  const utc = pref.utc ?? !!me?.utc;
  const languageDirty = pref.language !== undefined && pref.language !== (me?.language ?? "");
  const utcDirty = pref.utc !== undefined && pref.utc !== !!me?.utc;
  const prefDirty = languageDirty || utcDirty;
  const prefChanges = [...(languageDirty ? [t("settings.language")] : []), ...(utcDirty ? [t("settings.time")] : [])];
  const leave = useUnsaved(prefDirty);
  const savePrefs = async (ev: FormEvent) => {
    ev.preventDefault();
    try {
      await prefs.mutateAsync({ ...(pref.language !== undefined ? { language: pref.language } : {}), ...(pref.utc !== undefined ? { utc: pref.utc } : {}) });
      setPref({});
      setPrefSaved(true);
    } catch {
      // shown under the section by prefs.error
    }
  };

  const submitPassword = async (ev: FormEvent<HTMLFormElement>) => {
    ev.preventDefault();
    if (pwBusyRef.current) return;
    const form = ev.currentTarget;
    const d = new FormData(form);
    if (d.get("next") !== d.get("confirm")) {
      setPwMsg({ ok: false, text: t("password.mismatch") });
      return;
    }
    pwBusyRef.current = true;
    setPwBusy(true);
    setPwMsg(null);
    try {
      await changePassword(String(d.get("current")), String(d.get("next")), revokeTokens);
      // The change raised the user's version: the next save of the language or the zone sends it.
      await qc.invalidateQueries({ queryKey: meKey });
      // A new password unlinks Telegram on the server: the panel must not go on saying it is linked.
      await qc.invalidateQueries({ queryKey: telegramKey });
      form.reset();
      setRevokeTokens(false);
      setPwMsg({ ok: true, text: t("settings.password_changed") });
    } catch (e) {
      setPwMsg({ ok: false, text: e instanceof ApiError ? e.message : t("common.network_error") });
    } finally {
      pwBusyRef.current = false;
      setPwBusy(false);
    }
  };

  if (!me) return null;
  return (
    <SettingsFrame title={t("nav.my_settings")} description={t("settings.area.me.explain")}>
      <div className={f.sections}>
        <form id={ids.localeForm} className={f.section} aria-labelledby="locale" onSubmit={savePrefs}>
          <div className={f.about}>
            <h2 id="locale">{t("settings.section_locale")}</h2>
            <p>{t("settings.section_locale_explain")}</p>
          </div>
          <div className={f.rows}>
            <div className={f.row}>
              <div>
                <strong>
                  <label htmlFor={ids.lang}>{t("settings.language")}</label>
                </strong>
                <span>{t("settings.language_explain")}</span>
              </div>
              <select id={ids.lang} value={language}
                onChange={(e) => {
                  setPrefSaved(false);
                  setPref({ ...pref, language: e.target.value });
                }}>
                <option value="" disabled>
                  {t("settings.language_browser")}
                </option>
                {languages.map((l) => (
                  <option key={l} value={l}>
                    {t("language." + l)}
                  </option>
                ))}
              </select>
            </div>
            <div className={f.row}>
              <div>
                <strong>{t("settings.time")}</strong>
                <span>{t("settings.utc_explain")}</span>
              </div>
              <Segmented
                label={t("settings.time")}
                value={utc ? "utc" : "local"}
                onChange={(v) => { setPrefSaved(false); setPref({ ...pref, utc: v === "utc" }); }}
                options={[
                  { value: "local", label: t("settings.time_local") },
                  { value: "utc", label: "UTC" },
                ]}
              />
            </div>
            {prefs.error && <p className={f.error} role="alert">{(prefs.error as Error).message}</p>}
          </div>
        </form>

        {telegram.data && (
          <section className={f.section} aria-labelledby="telegram">
            <div className={f.about}>
              <h2 id="telegram">{t("telegram.title")}</h2>
              <p>{t("telegram.explain")}</p>
            </div>
            <div className={f.rows}>
              <div className={f.row}>
                <div>
                  <strong>{t("telegram.account")}</strong>
                  <span>
                    {telegram.data.linked && telegram.data.linked_at
                      ? t("telegram.linked_as", { name: telegram.data.telegram_name, when: formatTime(telegram.data.linked_at, i18n.language, tz) })
                      : telegram.data.channel
                        ? t("telegram.not_linked")
                        : t("telegram.no_channel")}
                  </span>
                </div>
                {telegram.data.linked ? (
                  <button type="button" className={f.secondary} onClick={() => unlink.mutate()} disabled={unlink.isPending}>
                    {t("telegram.unlink")}
                  </button>
                ) : (
                  <button type="button" className={f.secondary} onClick={() => startLink.mutate()} disabled={!telegram.data.channel || startLink.isPending}>
                    {t("telegram.link")}
                  </button>
                )}
              </div>
              {!telegram.data.linked && issued && linkOpen(issued, serverNow()) && (
                <div className={f.row}>
                  <div>
                    <strong>
                      <a href={issued.url} target="_blank" rel="noreferrer">
                        {t("telegram.open")}
                      </a>
                    </strong>
                    <span>
                      {t("telegram.expires", { when: formatTime(issued.expires_at, i18n.language, tz) })} {t("telegram.waiting")}
                    </span>
                  </div>
                </div>
              )}
              {(startLink.error || unlink.error) && <p className={f.error} role="alert">{((startLink.error ?? unlink.error) as Error).message}</p>}
            </div>
          </section>
        )}

        <section className={f.section} aria-labelledby="appearance">
          <div className={f.about}>
            <h2 id="appearance">{t("appearance.title")}</h2>
            <p>{t("settings.theme_device")}</p>
          </div>
          <div className={f.rows}>
            <div className={f.row}>
              <div>
                <strong>{t("settings.theme")}</strong>
                <span>{t("appearance.theme_explain")}</span>
              </div>
              <Segmented
                label={t("settings.theme")}
                value={look.theme}
                onChange={(v) => choose("theme", v)}
                options={(["light", "system", "dark"] as const).map((v) => ({ value: v, label: t("appearance.theme_" + v) }))}
              />
            </div>
            <div className={`${f.row} ${f.rowWide}`}>
              <div>
                <strong>{t("appearance.look")}</strong>
                <span>{t("appearance.look_explain")}</span>
              </div>
              <LookChoice label={t("appearance.look")} value={look.look} onChange={(v) => choose("look", v)} />
            </div>
            <div className={f.row}>
              <div>
                <strong>{t("appearance.bar")}</strong>
                <span>{t("appearance.bar_explain")}</span>
              </div>
              <Segmented
                label={t("appearance.bar")}
                value={look.bar}
                onChange={(v) => choose("bar", v)}
                disabled={ownBars}
                options={(["glass", "solid"] as const).map((v) => ({ value: v, label: t("appearance.bar_" + v) }))}
              />
            </div>
            <div className={f.row}>
              <div>
                <strong>{t("appearance.background")}</strong>
                <span>{t("appearance.background_explain")}</span>
              </div>
              <Segmented
                label={t("appearance.background")}
                value={look.background}
                onChange={(v) => choose("background", v)}
                disabled={ownBars}
                options={(["plain", "grid"] as const).map((v) => ({ value: v, label: t("appearance.background_" + v) }))}
              />
            </div>
            {ownBars && <p className={f.rowNote}>{t("appearance.look_own_bars")}</p>}
          </div>
        </section>

        <section className={f.section} aria-labelledby="security-title" id="security">
          <div className={f.about}>
            <h2 id="security-title">{t("twofactor.section")}</h2>
            <p>{t("twofactor.section_explain")}</p>
          </div>
          <TwoFactorSection />
        </section>

        <section className={f.section} aria-labelledby="sessions">
          <div className={f.about}>
            <h2 id="sessions">{t("sessions.title")}</h2>
            <p>{t("sessions.explain")}</p>
          </div>
          <Sessions />
        </section>

        <section className={f.section} aria-labelledby="password">
          <div className={f.about}>
            <h2 id="password">{t("settings.password")}</h2>
            <p>{t("settings.password_explain")}</p>
          </div>
          <form className={f.box} onSubmit={submitPassword}>
            <div className={f.field}>
              <label htmlFor={ids.current}>{t("password.current")}</label>
              <input id={ids.current} name="current" type="password" autoComplete="current-password" required />
            </div>
            <div className={f.field}>
              <label htmlFor={ids.next}>{t("password.new")}</label>
              <input id={ids.next} name="next" type="password" autoComplete="new-password" minLength={12} required />
            </div>
            <div className={f.field}>
              <label htmlFor={ids.confirm}>{t("password.confirm")}</label>
              <input id={ids.confirm} name="confirm" type="password" autoComplete="new-password" minLength={12} required />
            </div>
            <ChoiceRow label={t("password.revoke_tokens")} hint={t("password.revoke_tokens_hint")} checked={revokeTokens} onChange={setRevokeTokens} />
            {pwMsg && (
              <p className={pwMsg.ok ? f.ok : f.bad} role={pwMsg.ok ? "status" : "alert"}>
                {pwMsg.text}
              </p>
            )}
            <div className={f.buttons}>
              <button className={f.secondary} aria-busy={pwBusy} disabled={pwBusy}>
                {t("password.submit")}
              </button>
            </div>
          </form>
        </section>
      </div>
      <SaveBar form={ids.localeForm} dirty={prefDirty} saving={prefs.isPending} saved={prefSaved} changes={prefChanges} onDiscard={() => setPref({})} />
      {leave}
    </SettingsFrame>
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, get, post, setCsrf } from "../api/client";
import { Link } from "react-router";
import { meKey, useMe } from "../api/session";
import { Confirm } from "../forms/Confirm";
import { CopyButton, CopyText } from "./CopyText";
import { LoadFailed } from "./LoadFailed";
import { Mark } from "./Mark";
import { QRCode } from "./QRCode";
import { formatTime, useTimeZone } from "./Time";
import fs from "../forms/Forms.module.css";
import f from "../routes/Form.module.css";
import s from "./TwoFactor.module.css";

// TwoFactorState is the signed-in user's two-factor, as GET /me/two-factor answers it.
export interface TwoFactorState {
  enabled: boolean;
  enabled_at?: string;
  required: boolean;
  policy?: "off" | "admins" | "everyone"; // who the installation requires it of (spec 110)
  recovery_codes_left: number;
}

export const twoFactorKey = ["me-two-factor"];

interface Setup {
  secret: string;
  uri: string;
  server_time: string;
}

// SetUp turns two-factor on (spec 089, US1): a new secret shown as a QR code drawn here, as the
// otpauth:// link and as text, then a code from the app to confirm, then the recovery codes once.
export function SetUp({ onDone, secondary = false }: { onDone: () => void; secondary?: boolean }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const [setup, setSetup] = useState<Setup | null>(null);
  const [codes, setCodes] = useState<string[] | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const codeId = useId();
  const start = async () => {
    setError("");
    setBusy(true);
    try {
      setSetup(await post<Setup>("/me/two-factor/setup"));
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };
  const confirm = async (ev: FormEvent<HTMLFormElement>) => {
    ev.preventDefault();
    const code = String(new FormData(ev.currentTarget).get("code") ?? "").replace(/\s/g, "");
    setBusy(true);
    setError("");
    try {
      // A wrong code is an answer (401 invalid_code), not a reason to leave the set-up: leaving
      // would make a new secret, and the one already in the phone would be dead.
      const a = await post<{ recovery_codes: string[]; csrf_token: string }>("/me/two-factor/enable", { code }, { quiet401: true });
      setCsrf(a.csrf_token); // the session was replaced (spec 089, FR-011)
      setCodes(a.recovery_codes); // the screens learn it is on once the codes were saved (onDone)
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };
  if (codes) return <RecoveryCodes codes={codes} onDone={onDone} />;
  if (!setup) {
    return (
      <div className={f.form}>
        <div className={f.buttons}>
          <button type="button" className={secondary ? f.secondary : f.primary} aria-busy={busy} disabled={busy} onClick={() => void start()}>
            {t("twofactor.set_up")}
          </button>
        </div>
        {error && (
          <p className={f.error} role="alert">
            {error}
          </p>
        )}
      </div>
    );
  }
  return (
    <form className={s.setup} onSubmit={confirm} aria-label={t("twofactor.set_up")}>
      <ol className={s.steps}>
        <li>
          <p>{t("twofactor.scan")}</p>
          <QRCode text={setup.uri} label={t("twofactor.qr_label")} />
          <p className={s.small}>
            {t("twofactor.or_type")}{" "}
            <a href={setup.uri} className={s.link}>
              {t("twofactor.open_app")}
            </a>
          </p>
          <div data-testid="totp-secret">
            <CopyText text={setup.secret} />
          </div>
          <p className={s.small}>{t("twofactor.server_time", { time: formatTime(setup.server_time, i18n.language, tz) })}</p>
        </li>
        <li>
          <label htmlFor={codeId}>{t("twofactor.confirm_code")}</label>
          <input
            id={codeId}
            name="code"
            className={s.code}
            inputMode="numeric"
            autoComplete="one-time-code"
            pattern="[0-9 ]{6,7}"
            maxLength={7}
            required
            aria-invalid={error ? true : undefined}
            aria-describedby={error ? codeId + "-error" : undefined}
          />
        </li>
      </ol>
      {error && (
        <p id={codeId + "-error"} className={f.error} role="alert">
          {error}
        </p>
      )}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={busy} disabled={busy}>
          {t("twofactor.turn_on")}
        </button>
      </div>
    </form>
  );
}

// RecoveryCodes shows a set of recovery codes, once, to download or copy.
export function RecoveryCodes({ codes, onDone }: { codes: string[]; onDone: () => void }) {
  const { t } = useTranslation();
  const download = () => {
    const url = URL.createObjectURL(new Blob([t("twofactor.codes_file_head") + "\n\n" + codes.join("\n") + "\n"], { type: "text/plain" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = "epiak-recovery-codes.txt";
    a.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000); // some browsers cancel a download whose address is gone at once
  };
  return (
    <div className={s.codesBox}>
      <p className={f.ok} role="status">
        {t("twofactor.codes_once")}
      </p>
      <ol className={s.codes} data-testid="recovery-codes">
        {codes.map((c) => (
          <li key={c}>{c}</li>
        ))}
      </ol>
      <div className={f.buttons}>
        <button type="button" className={f.secondary} onClick={download}>
          {t("twofactor.codes_download")}
        </button>
        <CopyButton text={codes.join("\n")} className={f.secondary} />
        <button type="button" className={f.primary} onClick={onDone}>
          {t("twofactor.codes_saved")}
        </button>
      </div>
    </div>
  );
}

// TwoFactorSection is My settings › Security's two-factor part: its state, and what can be done.
export function TwoFactorSection() {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const tz = useTimeZone();
  const st = useQuery({ queryKey: twoFactorKey, queryFn: () => get<TwoFactorState>("/me/two-factor") });
  const isAdmin = useMe().data?.role === "admin";
  const [fresh, setFresh] = useState<string[] | null>(null);
  const [turningOff, setTurningOff] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const refresh = async () => {
    await qc.invalidateQueries({ queryKey: twoFactorKey });
    await qc.invalidateQueries({ queryKey: meKey });
  };
  const act = async (fn: () => Promise<void>) => {
    setError("");
    setBusy(true);
    try {
      await fn();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };
  const d = st.data;
  if (!d) {
    return st.isPending ? (
      <p role="status" data-motion="wait">
        {t("common.loading")}
      </p>
    ) : (
      <LoadFailed query={st} />
    );
  }
  if (fresh) {
    return (
      <RecoveryCodes
        codes={fresh}
        onDone={() => {
          setFresh(null);
          void refresh();
        }}
      />
    );
  }
  if (!d.enabled) {
    return (
      <div className={f.form}>
        <div className={f.rows}>
          <div className={f.row}>
            <div>
              <strong>{t("twofactor.state_off")}</strong>
              {(d.required || !isAdmin) && <span>{d.required ? t("twofactor.required_explain") : t("twofactor.off_explain")}</span>}
            </div>
          </div>
          {!d.required && isAdmin && (
            // A standing warning, not a banner: it stays until two-factor is on (spec 110). Outside
            // the row, whose own rule for spans would repaint the mark.
            <p className={f.rowNote} data-testid="password-only-warning">
              <Mark tone="medium">{t("twofactor.warning_mark")}</Mark> {t("twofactor.risk")}
            </p>
          )}
        </div>
        <SetUp onDone={() => void refresh()} secondary />
      </div>
    );
  }
  return (
    <div className={f.form}>
      <div className={f.rows}>
        <div className={f.row}>
          <div>
            <strong>{t("twofactor.state_on")}</strong>
            <span>{d.enabled_at ? t("twofactor.on_since", { when: formatTime(d.enabled_at, i18n.language, tz) }) : ""}</span>
          </div>
        </div>
        <div className={f.row}>
          <div>
            <strong>{t("twofactor.codes_title")}</strong>
            <span className={d.recovery_codes_left <= 3 ? s.low : undefined}>{t("twofactor.recovery_left", { count: d.recovery_codes_left })}</span>
          </div>
          <button type="button" className={f.secondary} aria-busy={busy} disabled={busy} onClick={() => void act(async () => setFresh((await post<{ recovery_codes: string[] }>("/me/two-factor/recovery-codes")).recovery_codes))}>
            {t("twofactor.recovery_new")}
          </button>
        </div>
        <div className={f.row}>
          <div>
            <strong>{t("twofactor.turn_off")}</strong>
            {d.required ? (
              <span id="two-factor-required-reason" data-testid="required-reason">
                {t(d.policy === "everyone" ? "twofactor.required_by_everyone" : "twofactor.required_by_admins")}{" "}
                {isAdmin ? <Link to="/settings/server#g-two-factor">{t("twofactor.change_policy")}</Link> : t("twofactor.ask_admin")}
              </span>
            ) : (
              <span>{t("twofactor.turn_off_explain")}</span>
            )}
          </div>
          <button
            type="button"
            className={`${f.secondary} ${fs.danger}`}
            disabled={busy || d.required}
            aria-describedby={d.required ? "two-factor-required-reason" : undefined}
            onClick={() => setTurningOff(true)}
          >
            {t("twofactor.turn_off")}
          </button>
        </div>
      </div>
      {error && (
        <p className={f.error} role="alert">
          {error}
        </p>
      )}
      <Confirm
        open={turningOff}
        title={t("twofactor.turn_off_title")}
        consequences={[t("twofactor.turn_off_password_only"), t("twofactor.turn_off_sessions")]}
        action={t("twofactor.turn_off")}
        danger
        busy={busy}
        error={turningOff && error ? error : null}
        onCancel={() => setTurningOff(false)}
        onConfirm={() =>
          void act(async () => {
            const a = await post<{ csrf_token: string }>("/me/two-factor/disable");
            setCsrf(a.csrf_token);
            setTurningOff(false); // closed once it worked: while it runs the dialog shows busy, and a failure shows in it
            await refresh();
          })
        }
      />
    </div>
  );
}

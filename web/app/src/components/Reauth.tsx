// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Dialog from "@radix-ui/react-dialog";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, onReauthRequired } from "../api/client";
import { reauthenticate, useMe } from "../api/session";
import { Field } from "./Field";
import { codeOf, CodeField } from "./SecondFactor";
import f from "../routes/Form.module.css";
import s from "../forms/Forms.module.css";

// Reauth is the one dialog any screen raises when the API answers reauth_required (spec 089,
// US4): the password again and, with two-factor, a code. Confirmed, the API client sends the
// original request again; cancelled, the action stays undone.
export function Reauth() {
  const { t } = useTranslation();
  const me = useMe().data;
  const [open, setOpen] = useState(false);
  const [recovery, setRecovery] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const settle = useRef<((ok: boolean) => void) | null>(null);

  useEffect(() => {
    onReauthRequired(
      () =>
        new Promise<boolean>((resolve) => {
          settle.current?.(false); // a second request while one asks: the first one gives up
          settle.current = resolve;
          setError("");
          setRecovery(false);
          setOpen(true);
        }),
    );
    return () => {
      settle.current?.(false); // gone while it asks: the request that waits gives up instead of hanging
      settle.current = null;
      onReauthRequired(null);
    };
  }, []);

  const close = (ok: boolean) => {
    setOpen(false);
    settle.current?.(ok);
    settle.current = null;
  };

  const submit = async (ev: FormEvent<HTMLFormElement>) => {
    ev.preventDefault();
    const form = new FormData(ev.currentTarget);
    setBusy(true);
    setError("");
    try {
      await reauthenticate(String(form.get("password")), me?.two_factor ? codeOf(form) : {});
      close(true);
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog.Root open={open} onOpenChange={(o) => !o && close(false)}>
      <Dialog.Portal>
        <Dialog.Overlay data-motion="fade" className={s.overlay} />
        <Dialog.Content className={s.dialog} aria-describedby="reauth-why">
          <Dialog.Title asChild>
            <h2>{t("reauth.title")}</h2>
          </Dialog.Title>
          <p id="reauth-why">{t("reauth.explain")}</p>
          <form className={f.form} onSubmit={submit}>
            <Field label={t("login.password")} name="password" type="password" autoComplete="current-password" required autoFocus />
            {me?.two_factor && <CodeField recovery={recovery} onRecovery={setRecovery} />}
            {error && (
              <p className={f.error} role="alert">
                {error}
              </p>
            )}
            <div className={s.buttons}>
              <button type="button" className={f.secondary} onClick={() => close(false)}>
                {t("common.cancel")}
              </button>
              <button className={f.primary} aria-busy={busy} disabled={busy}>
                {t("reauth.confirm")}
              </button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

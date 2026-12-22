// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate, useSearchParams } from "react-router";
import { safeNext } from "../api/client";
import { meKey, useLogout } from "../api/session";
import { BrandBand } from "../components/Brand";
import { SetUp } from "../components/TwoFactor";
import s from "../components/Page.module.css";

// TwoFactorRequired is the only screen of a user whom the policy requires to sign in with
// two-factor and who has not set it up (spec 089, US5): the set-up, or signing out.
export default function TwoFactorRequired() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const logout = useLogout();
  const [logoutFailed, setLogoutFailed] = useState(false);
  const [params] = useSearchParams();
  const next = safeNext(params.get("next"));
  return (
    <main className={s.center}>
      <div className={s.card}>
        <BrandBand />
        <div className={s.form}>
          <h1>{t("twofactor.required_heading")}</h1>
          <p className={s.muted}>{t("twofactor.required_screen_explain")}</p>
          <SetUp
            onDone={async () => {
              await qc.invalidateQueries({ queryKey: meKey });
              navigate(next, { replace: true });
            }}
          />
          <button
            type="button"
            className={s.secondary}
            onClick={async () => {
              setLogoutFailed(false);
              try {
                await logout();
              } catch {
                setLogoutFailed(true);
                return;
              }
              navigate("/login", { replace: true });
            }}
          >
            {t("nav.logout")}
          </button>
          {logoutFailed && (
            <p role="alert" className={s.error}>
              {t("nav.logout_failed")}
            </p>
          )}
        </div>
      </div>
    </main>
  );
}

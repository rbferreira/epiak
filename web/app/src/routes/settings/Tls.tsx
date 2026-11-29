// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, get, post, put } from "../../api/client";
import { formatTime, useTimeZone } from "../../components/Time";
import { Confirm } from "../../forms/Confirm";
import { SettingsFrame } from "../../components/SettingsFrame";
import f from "../Form.module.css";
import h from "../Host.module.css";
import c from "./Settings.module.css";

interface Info {
  subject: string;
  dns_names: string[];
  not_after: string;
  self_signed: boolean;
  fingerprint_sha256: string;
}

// Tls is the certificate Epiak serves (spec 006 story 4, AS4): the current one, and a new pair
// checked first (it must parse, match and be valid now) and shown before switching to it.
export default function Tls() {
  const { t } = useTranslation();
  const id = useId();
  const current = useQuery({ queryKey: ["tls"], queryFn: () => get<Info>("/tls") });
  const [pair, setPair] = useState({ certificate_pem: "", key_pem: "" });
  const [checked, setChecked] = useState<Info | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [installed, setInstalled] = useState(false);

  const readFile = (k: keyof typeof pair) => async (file: File | undefined) => {
    if (!file) return;
    setChecked(null);
    setPair((p) => ({ ...p, [k]: "" }));
    const text = await file.text();
    setPair((p) => ({ ...p, [k]: text }));
  };
  const check = async (ev: FormEvent) => {
    ev.preventDefault();
    setError(null);
    try {
      setChecked(await post<Info>("/tls/check", pair));
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  const install = async () => {
    try {
      await put("/tls", pair);
      setInstalled(true);
      setConfirming(false);
      setPair({ certificate_pem: "", key_pem: "" });
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
      setConfirming(false);
    }
  };

  return (
    <SettingsFrame area="tls">
      <div className={f.sections}>
        <section className={f.section} aria-labelledby={id + "-now"}>
          <div className={f.about}>
            <h2 id={id + "-now"}>{t("tls.current")}</h2>
            <p>{t("tls.current_explain")}</p>
          </div>
          {current.data && <Describe info={current.data} />}
        </section>
        <section className={f.section} aria-labelledby={id + "-new"}>
          <div className={f.about}>
            <h2 id={id + "-new"}>{t("tls.new")}</h2>
            <p>{t("tls.new_explain")}</p>
          </div>
          <form className={`${f.form} ${f.box}`} onSubmit={check} aria-label={t("tls.new")}>
            <div className={f.field}>
              <label htmlFor={id + "-cert"}>{t("tls.certificate")}</label>
              <input id={id + "-cert"} type="file" accept=".pem,.crt,.cer" onChange={(e) => void readFile("certificate_pem")(e.target.files?.[0])} />
            </div>
            <div className={f.field}>
              <label htmlFor={id + "-key"}>{t("tls.key")}</label>
              <input id={id + "-key"} type="file" accept=".pem,.key" onChange={(e) => void readFile("key_pem")(e.target.files?.[0])} />
              <p className={f.hint}>{t("tls.key_hint")}</p>
            </div>
            {error && (
              <p className={f.error} role="alert">
                {error}
              </p>
            )}
            {installed && (
              <p className={f.ok} role="status">
                {t("tls.installed")}
              </p>
            )}
            {checked && (
              <>
                <Describe info={checked} />
                <p className={f.hint}>{t("tls.sessions_end")}</p>
              </>
            )}
            <div className={f.buttons}>
              <button className={f.secondary} disabled={!pair.certificate_pem || !pair.key_pem}>
                {t("tls.check")}
              </button>
              {checked && (
                <button type="button" className={f.primary} onClick={() => setConfirming(true)}>
                  {t("tls.install")}
                </button>
              )}
            </div>
          </form>
        </section>
      </div>
      <Confirm
        open={confirming}
        title={t("tls.install_title")}
        consequences={[t("tls.sessions_end"), t("tls.agents_pin")]}
        action={t("tls.install")}
        onConfirm={install}
        onCancel={() => setConfirming(false)}
      />
    </SettingsFrame>
  );
}

function Describe({ info }: { info: Info }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  return (
    <dl className={h.facts}>
      <div>
        <dt>{t("tls.names")}</dt>
        <dd className={h.mono}>{info.dns_names.join(", ") || info.subject}</dd>
      </div>
      <div>
        <dt>{t("tls.expires")}</dt>
        <dd>{formatTime(info.not_after, i18n.language, tz)}</dd>
      </div>
      <div>
        <dt>{t("tls.issuer")}</dt>
        <dd>{info.self_signed ? t("tls.self_signed") : t("tls.ca_signed")}</dd>
      </div>
      <div>
        <dt>{t("tls.fingerprint")}</dt>
        <dd className={`${h.mono} ${c.wrap}`}>
          {info.fingerprint_sha256}
        </dd>
      </div>
    </dl>
  );
}

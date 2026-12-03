// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import { SettingsFrame } from "../components/SettingsFrame";
import { ApiError, post } from "../api/client";
import s from "./Form.module.css";

// What a test read found (internal/api/coolify.go: coolifyTest).
export interface CoolifyTest {
  version: string;
  servers: number;
  resources: number;
  skipped: number;
  would_add: string[];
  would_adopt: string[];
}

interface Input {
  name: string;
  url: string;
  secret: string;
  tls_fingerprint?: string;
}

// normalizeURL accepts "192.0.2.10" (Coolify's default is http on port 8000) or "coolify.example.com"
// (https), and writes the address the API needs; an address with a scheme is kept.
export function normalizeURL(raw: string): string {
  const u = raw.trim().replace(/\/+$/, "");
  if (!u || /^https?:\/\//i.test(u)) return u;
  if (/^\d{1,3}(\.\d{1,3}){3}(:\d+)?$/.test(u)) return "http://" + (u.includes(":") ? u : u + ":8000");
  return "https://" + u;
}

// NewCoolify adds a Coolify instance (spec 012): its address and a token that can only read, a
// first contact that shows the certificate to confirm when it is not trusted, a test that says what
// will be added and adopted, and only then the instance is saved.
export default function NewCoolify() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const ids = { name: useId(), url: useId(), secret: useId() };
  const cancel = () => {
    const st = window.history.state as { idx?: number } | null;
    if (typeof st?.idx === "number" && st.idx > 0) navigate(-1);
    else navigate("/settings/coolify");
  };
  const [input, setInput] = useState<Input>({ name: "", url: "", secret: "" });
  const [unknownFP, setUnknownFP] = useState("");
  const [found, setFound] = useState<CoolifyTest | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [done, setDone] = useState("");

  const edit = (k: keyof Input, v: string) => {
    setInput((p) => ({ ...p, [k]: v, ...(k === "url" ? { tls_fingerprint: undefined } : {}) }));
    setFound(null);
    setUnknownFP("");
  };
  const body = (i: Input) => ({ ...i, url: normalizeURL(i.url) });

  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await fn();
    } catch (e) {
      if (e instanceof ApiError && e.code === "coolify_tls_unknown" && typeof e.fields.fingerprint === "string") {
        setUnknownFP(e.fields.fingerprint);
      } else {
        setError(e instanceof ApiError ? e.message : t("common.network_error"));
      }
    } finally {
      setBusy(false);
    }
  };

  const test = (ev?: FormEvent<HTMLFormElement>, i: Input = input) => {
    ev?.preventDefault();
    return run(async () => {
      setFound(await post<CoolifyTest>("/coolify/test", body(i)));
      setUnknownFP("");
    });
  };

  const confirmCertificate = () => {
    const next = { ...input, tls_fingerprint: unknownFP };
    setInput(next);
    void test(undefined, next);
  };

  const add = () =>
    run(async () => {
      await post("/coolify/instances", body(input));
      void qc.invalidateQueries({ queryKey: ["overview"] });
      void qc.invalidateQueries({ queryKey: ["hosts"] });
      void qc.invalidateQueries({ queryKey: ["coolify"] });
      setDone(input.name);
    });

  if (done) {
    return (
      <SettingsFrame title={t("newcoolify.added", { name: done })} description={null} parent={{ to: "/settings/coolify", label: t("settings.area.coolify.title") }}>
        <p className={s.hint}>{t("newcoolify.reading")}</p>
        <div className={s.buttons}>
          <Link className={s.primary} to="/hosts">
            {t("newcluster.to_hosts")}
          </Link>
        </div>
      </SettingsFrame>
    );
  }

  return (
    <SettingsFrame title={t("newcoolify.heading")} description={null} parent={{ to: "/settings/coolify", label: t("settings.area.coolify.title") }}>
      <div className={s.sections}>
        <div className={s.section}>
          <div className={s.about}>
            <h2>{t("newcoolify.token_heading")}</h2>
            <p>{t("newcoolify.token_explain")}</p>
          </div>
          <div className={s.box}>
            <p className={s.hint}>{t("newcoolify.token_steps")}</p>
          </div>
        </div>
        <div className={s.section}>
          <div className={s.about}>
            <h2>{t("newcoolify.instance_heading")}</h2>
            <p>{t("newcoolify.instance_explain")}</p>
          </div>
          <form className={`${s.form} ${s.box}`} onSubmit={(ev) => void test(ev)}>
            <div className={s.field}>
              <label htmlFor={ids.name}>{t("newcluster.name")}</label>
              <input id={ids.name} value={input.name} onChange={(e) => edit("name", e.target.value)} required
                pattern="[a-z0-9][a-z0-9._\-]{0,62}" autoComplete="off" spellCheck={false} />
              <p className={s.hint}>{t("newcluster.name_hint")}</p>
            </div>
            <div className={s.field}>
              <label htmlFor={ids.url}>{t("newcluster.url")}</label>
              <input id={ids.url} value={input.url} onChange={(e) => edit("url", e.target.value)} required
                autoComplete="off" spellCheck={false} />
              <p className={s.hint}>{t("newcoolify.url_hint")}</p>
            </div>
            <div className={s.field}>
              <label htmlFor={ids.secret}>{t("newcoolify.secret")}</label>
              <input id={ids.secret} type="password" value={input.secret} onChange={(e) => edit("secret", e.target.value)} required
                autoComplete="off" spellCheck={false} />
              <p className={s.hint}>{t("newcoolify.secret_hint")}</p>
            </div>
            {unknownFP && (
              <div className={s.bad} role="alert">
                <p>{t("newcoolify.fingerprint_explain")}</p>
                <code className={s.fingerprint}>{unknownFP}</code>
                <div className={s.buttons}>
                  <button type="button" className={s.secondary} onClick={confirmCertificate} aria-busy={busy} disabled={busy}>
                    {t("newcoolify.fingerprint_confirm")}
                  </button>
                </div>
              </div>
            )}
            {error && (
              <p className={s.error} role="alert">
                {error}
              </p>
            )}
            {found && <CoolifyFound found={found} />}
            <div className={s.buttons}>
              {found && (
                <button type="button" className={s.primary} onClick={add} aria-busy={busy} disabled={busy}>
                  {t("newcoolify.add")}
                </button>
              )}
              <button className={s.secondary} aria-busy={busy} disabled={busy}>
                {t("newcluster.test")}
              </button>
              <button type="button" className={s.secondary} onClick={cancel}>
                {t("common.cancel")}
              </button>
            </div>
          </form>
        </div>
      </div>
    </SettingsFrame>
  );
}

// CoolifyFound says what the first read will do, before anything is saved.
export function CoolifyFound({ found }: { found: CoolifyTest }) {
  const { t } = useTranslation();
  return (
    <div className={s.ok} role="status">
      <p>{t("newcoolify.found", { version: found.version, servers: found.servers, resources: found.resources })}</p>
      {found.would_adopt.length > 0 && (
        <p>
          <strong>{t("newcluster.will_adopt", { count: found.would_adopt.length })}</strong>{" "}
          <span className={s.names}>{found.would_adopt.join(", ")}</span>
        </p>
      )}
      {found.would_add.length > 0 && (
        <p>
          <strong>{t("newcluster.will_add", { count: found.would_add.length })}</strong>{" "}
          <span className={s.names}>{found.would_add.join(", ")}</span>
        </p>
      )}
      <p className={s.hint}>{t("newcoolify.adopt_explain")}</p>
    </div>
  );
}

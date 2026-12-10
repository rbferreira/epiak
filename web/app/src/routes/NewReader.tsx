// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useId, useRef, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import { ApiError, post } from "../api/client";
import { Fingerprint } from "../components/Fingerprint";
import { SettingsFrame } from "../components/SettingsFrame";
import s from "./Form.module.css";

export interface ReaderFoundResult {
  would_add: string[];
  would_adopt: string[];
}

interface Input {
  name: string;
  url: string;
  token_id?: string;
  secret: string;
  tls_fingerprint?: string;
}

export interface NewReaderProps<TTest> {
  parent: { to: string; label: string };
  testPath: string;
  createPath: string;
  tlsUnknownCode: string;
  invalidate: readonly string[];
  normalizeURL: (raw: string) => string;
  tokenId?: { label: string; initial: string };
  tokenSection: { heading: string; explain: string; body: ReactNode };
  formSection: { heading: string; explain: string };
  labels: {
    heading: string;
    added: (name: string) => string;
    reading: string;
    urlHint: string;
    secret: string;
    secretHint: string;
    fingerprintExplain: string;
    fingerprintConfirm: string;
    add: string;
  };
  renderFound: (found: TTest) => ReactNode;
}

// NewReader is the shared add-a-reader flow for Proxmox VE clusters and Coolify instances:
// token instructions, connection fields, first-contact TLS fingerprint confirmation, test read
// preview, and creation.
export function NewReader<TTest>({
  parent,
  testPath,
  createPath,
  tlsUnknownCode,
  invalidate,
  normalizeURL,
  tokenId,
  tokenSection,
  formSection,
  labels,
  renderFound,
}: NewReaderProps<TTest>) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const ids = { name: useId(), url: useId(), token: useId(), secret: useId() };
  const cancel = () => {
    const st = window.history.state as { idx?: number } | null;
    if (typeof st?.idx === "number" && st.idx > 0) navigate(-1);
    else navigate(parent.to);
  };
  const [input, setInput] = useState<Input>({
    name: "",
    url: "",
    ...(tokenId ? { token_id: tokenId.initial } : {}),
    secret: "",
  });
  const [unknownFP, setUnknownFP] = useState("");
  const [found, setFound] = useState<TTest | null>(null);
  const [busy, setBusy] = useState(false);
  const busyRef = useRef(false);
  const [error, setError] = useState("");
  const [done, setDone] = useState("");

  const edit = (k: keyof Input, v: string) => {
    setInput((p) => ({ ...p, [k]: v, ...(k === "url" ? { tls_fingerprint: undefined } : {}) }));
    setFound(null);
    setUnknownFP("");
  };
  const body = (i: Input) => ({ ...i, url: normalizeURL(i.url) });

  const run = async (fn: () => Promise<void>) => {
    if (busyRef.current) return;
    busyRef.current = true;
    setBusy(true);
    setError("");
    try {
      await fn();
    } catch (e) {
      if (e instanceof ApiError && e.code === tlsUnknownCode && typeof e.fields.fingerprint === "string") {
        setUnknownFP(e.fields.fingerprint);
      } else {
        setError(e instanceof ApiError ? e.message : t("common.network_error"));
      }
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  };

  const test = (ev?: FormEvent<HTMLFormElement>, i: Input = input) => {
    ev?.preventDefault();
    return run(async () => {
      setFound(await post<TTest>(testPath, body(i)));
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
      await post(createPath, body(input));
      for (const k of invalidate) void qc.invalidateQueries({ queryKey: [k] });
      setDone(input.name);
    });

  if (done) {
    return (
      <SettingsFrame title={labels.added(done)} description={null} parent={parent}>
        <p className={s.hint}>{labels.reading}</p>
        <div className={s.buttons}>
          <Link className={s.primary} to="/hosts">
            {t("newcluster.to_hosts")}
          </Link>
        </div>
      </SettingsFrame>
    );
  }

  return (
    <SettingsFrame title={labels.heading} description={null} parent={parent}>
      <div className={s.sections}>
        <div className={s.section}>
          <div className={s.about}>
            <h2>{tokenSection.heading}</h2>
            <p>{tokenSection.explain}</p>
          </div>
          <div className={s.box}>{tokenSection.body}</div>
        </div>
        <div className={s.section}>
          <div className={s.about}>
            <h2>{formSection.heading}</h2>
            <p>{formSection.explain}</p>
          </div>
          <form className={`${s.form} ${s.box}`} onSubmit={(ev) => void test(ev)}>
            <div className={s.field}>
              <label htmlFor={ids.name}>{t("newcluster.name")}</label>
              <input
                id={ids.name}
                value={input.name}
                onChange={(e) => edit("name", e.target.value)}
                required
                pattern="[a-z0-9][a-z0-9._\-]{0,62}"
                autoComplete="off"
                spellCheck={false}
              />
              <p className={s.hint}>{t("newcluster.name_hint")}</p>
            </div>
            <div className={s.field}>
              <label htmlFor={ids.url}>{t("newcluster.url")}</label>
              <input id={ids.url} value={input.url} onChange={(e) => edit("url", e.target.value)} required autoComplete="off" spellCheck={false} />
              <p className={s.hint}>{labels.urlHint}</p>
            </div>
            {tokenId && (
              <div className={s.field}>
                <label htmlFor={ids.token}>{tokenId.label}</label>
                <input id={ids.token} value={input.token_id ?? ""} onChange={(e) => edit("token_id", e.target.value)} required autoComplete="off" spellCheck={false} />
              </div>
            )}
            <div className={s.field}>
              <label htmlFor={ids.secret}>{labels.secret}</label>
              <input id={ids.secret} type="password" value={input.secret} onChange={(e) => edit("secret", e.target.value)} required autoComplete="off" spellCheck={false} />
              <p className={s.hint}>{labels.secretHint}</p>
            </div>
            {unknownFP && (
              <div className={s.bad} role="alert">
                <p>{labels.fingerprintExplain}</p>
                <code className={s.fingerprint}>
                  <Fingerprint value={unknownFP} />
                </code>
                <div className={s.buttons}>
                  <button type="button" className={s.secondary} onClick={confirmCertificate} aria-busy={busy} disabled={busy}>
                    {labels.fingerprintConfirm}
                  </button>
                </div>
              </div>
            )}
            {error && (
              <p className={s.error} role="alert">
                {error}
              </p>
            )}
            {found && renderFound(found)}
            <div className={s.buttons}>
              {found && (
                <button type="button" className={s.primary} onClick={add} aria-busy={busy} disabled={busy}>
                  {labels.add}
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

// ReaderFound says what the first read will do, before anything is saved.
export function ReaderFound({ summary, explain, found }: { summary: string; explain: string; found: ReaderFoundResult }) {
  const { t } = useTranslation();
  return (
    <div className={s.ok} role="status">
      <p>{summary}</p>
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
      <p className={s.hint}>{explain}</p>
    </div>
  );
}

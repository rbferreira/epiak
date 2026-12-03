// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import { SettingsFrame } from "../components/SettingsFrame";
import { ApiError, post } from "../api/client";
import { CopyText } from "../components/CopyText";
import s from "./Form.module.css";

// What a test read found (contracts: ClusterTest).
export interface ClusterTest {
  version: string;
  nodes: number;
  guests: number;
  storages: number;
  would_add: string[];
  would_adopt: string[];
}

interface Input {
  name: string;
  url: string;
  token_id: string;
  secret: string;
  tls_fingerprint?: string;
}

// The commands that make a read-only token, as root on any node of the cluster.
export const tokenCommands = [
  "pveum user add epiak@pve --comment 'Epiak, read only'",
  "pveum acl modify / --users epiak@pve --roles PVEAuditor",
  "pveum user token add epiak@pve monitor --privsep 0",
].join("\n");

// normalizeURL accepts "192.0.2.10" or "pve1.lan:8006" and writes the address the API needs.
export function normalizeURL(raw: string): string {
  let u = raw.trim().replace(/\/+$/, "");
  if (!u) return u;
  if (!/^https?:\/\//i.test(u)) u = "https://" + u;
  if (!/:\d+$/.test(u.replace(/^https?:\/\//i, ""))) u += ":8006";
  return u;
}

// NewCluster adds a Proxmox VE cluster (spec 005, FR-008): its address and a read-only token, a
// first contact that shows the certificate to confirm, a test that says what will be added and
// adopted, and only then the cluster is saved.
export default function NewCluster() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const ids = { name: useId(), url: useId(), token: useId(), secret: useId() };
  const cancel = () => {
    const st = window.history.state as { idx?: number } | null;
    if (typeof st?.idx === "number" && st.idx > 0) navigate(-1);
    else navigate("/settings/clusters");
  };
  const [input, setInput] = useState<Input>({ name: "", url: "", token_id: "epiak@pve!monitor", secret: "" });
  const [unknownFP, setUnknownFP] = useState(""); // the certificate seen, to confirm
  const [found, setFound] = useState<ClusterTest | null>(null);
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
      if (e instanceof ApiError && e.code === "tls_unknown" && typeof e.fields.fingerprint === "string") {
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
      setFound(await post<ClusterTest>("/proxmox/test", body(i)));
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
      await post("/proxmox/clusters", body(input));
      void qc.invalidateQueries({ queryKey: ["overview"] });
      void qc.invalidateQueries({ queryKey: ["hosts"] });
      setDone(input.name);
    });

  if (done) {
    return (
      <SettingsFrame title={t("newcluster.added", { name: done })} description={null} parent={{ to: "/settings/clusters", label: t("settings.area.clusters.title") }}>
        <p className={s.hint}>{t("newcluster.reading")}</p>
        <div className={s.buttons}>
          <Link className={s.primary} to="/hosts">
            {t("newcluster.to_hosts")}
          </Link>
        </div>
      </SettingsFrame>
    );
  }

  return (
    <SettingsFrame title={t("newcluster.heading")} description={null} parent={{ to: "/settings/clusters", label: t("settings.area.clusters.title") }}>
      <div className={s.sections}>
        <div className={s.section}>
          <div className={s.about}>
            <h2>{t("newcluster.token_heading")}</h2>
            <p>{t("newcluster.token_explain")}</p>
          </div>
          <div className={s.box}>
            <p className={s.hint}>{t("newcluster.token_run")}</p>
            <CopyText text={tokenCommands} />
          </div>
        </div>
        <div className={s.section}>
          <div className={s.about}>
            <h2>{t("newcluster.cluster_heading")}</h2>
            <p>{t("newcluster.cluster_explain")}</p>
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
              <p className={s.hint}>{t("newcluster.url_hint")}</p>
            </div>
            <div className={s.field}>
              <label htmlFor={ids.token}>{t("newcluster.token_id")}</label>
              <input id={ids.token} value={input.token_id} onChange={(e) => edit("token_id", e.target.value)} required
                autoComplete="off" spellCheck={false} />
            </div>
            <div className={s.field}>
              <label htmlFor={ids.secret}>{t("newcluster.secret")}</label>
              <input id={ids.secret} type="password" value={input.secret} onChange={(e) => edit("secret", e.target.value)} required
                autoComplete="off" spellCheck={false} />
              <p className={s.hint}>{t("newcluster.secret_hint")}</p>
            </div>
            {unknownFP && (
              <div className={s.bad} role="alert">
                <p>{t("newcluster.fingerprint_explain")}</p>
                <code className={s.fingerprint}>{unknownFP}</code>
                <div className={s.buttons}>
                  <button type="button" className={s.secondary} onClick={confirmCertificate} aria-busy={busy} disabled={busy}>
                    {t("newcluster.fingerprint_confirm")}
                  </button>
                </div>
              </div>
            )}
            {error && (
              <p className={s.error} role="alert">
                {error}
              </p>
            )}
            {found && <Found found={found} />}
            <div className={s.buttons}>
              {found && (
                <button type="button" className={s.primary} onClick={add} aria-busy={busy} disabled={busy}>
                  {t("newcluster.add")}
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

// Found says what the first read will do, before anything is saved.
export function Found({ found }: { found: ClusterTest }) {
  const { t } = useTranslation();
  return (
    <div className={s.ok} role="status">
      <p>
        {t("newcluster.found", { version: found.version, nodes: found.nodes, guests: found.guests, storages: found.storages })}
      </p>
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
      <p className={s.hint}>{t("newcluster.adopt_explain")}</p>
    </div>
  );
}

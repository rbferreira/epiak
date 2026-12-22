// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { useGoBack } from "../components/useGoBack";
import { ApiError, post } from "../api/client";
import { CopyText } from "../components/CopyText";
import { SettingsFrame } from "../components/SettingsFrame";
import { LabelsInput } from "../forms/LabelsInput";
import s from "./Form.module.css";

type How = "ping" | "agent" | "exporter";

// NewHost adds a host the way the first five minutes need (US4): ping by default, or with the
// agent's install command, or with an exporter it already runs.
export default function NewHost() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const ids = { name: useId(), address: useId(), url: useId() };
  const [labels, setLabels] = useState<Record<string, string>>({});
  const [how, setHow] = useState<How>("ping");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  // failed is the second step's error: the host exists by then, so what is left to do is that step.
  const [done, setDone] = useState<{ name: string; url: string; command?: string; failed?: string } | null>(null);
  const back = { to: "/hosts", label: t("rail.hosts") };

  const cancel = useGoBack("/hosts");

  // The step after the host exists: the agent's install command, or the exporter as a target.
  const second = async (name: string, url: string) => {
    try {
      let command: string | undefined;
      if (how === "agent") command = (await post<{ command: string }>(`/hosts/${encodeURIComponent(name)}/agent/install`)).command;
      else if (how === "exporter") await post("/targets", { name: name + "-node", url, host: name });
      setDone({ name, url, command });
    } catch (e) {
      setDone({ name, url, failed: e instanceof ApiError ? e.message : t("common.network_error") });
    }
  };

  const retry = async (name: string, url: string) => {
    setBusy(true);
    await second(name, url);
    setBusy(false);
  };

  const submit = async (ev: FormEvent<HTMLFormElement>) => {
    ev.preventDefault();
    const f = new FormData(ev.currentTarget);
    const name = String(f.get("name")).trim();
    setBusy(true);
    setError("");
    try {
      await post("/hosts", { name, address: String(f.get("address")).trim(), labels, ping: true });
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
      setBusy(false);
      return;
    }
    void qc.invalidateQueries({ queryKey: ["overview"] });
    await second(name, String(f.get("url") ?? "").trim());
    setBusy(false);
  };

  if (done) {
    return (
      <SettingsFrame back={back} title={t("newhost.added", { name: done.name })} description={null}>
        {done.failed ? (
          <p className={s.error} role="alert">
            {t("newhost.second_failed", { name: done.name, error: done.failed })}
          </p>
        ) : done.command ? (
          <div className={s.done}>
            <p className={s.hint}>{t("newhost.run_command")}</p>
            <CopyText text={done.command} />
          </div>
        ) : (
          <p className={s.hint}>{t("newhost.pinging")}</p>
        )}
        <div className={s.buttons}>
          {done.failed && (
            <button type="button" className={s.primary} aria-busy={busy} disabled={busy} onClick={() => void retry(done.name, done.url)}>
              {t("newhost.retry")}
            </button>
          )}
          <Link className={done.failed ? s.secondary : s.primary} to={`/hosts/${encodeURIComponent(done.name)}`}>
            {t("newhost.open")}
          </Link>
          <button type="button" className={s.secondary} onClick={() => setDone(null)}>
            {t("newhost.another")}
          </button>
        </div>
      </SettingsFrame>
    );
  }

  return (
    <SettingsFrame back={back} title={t("newhost.heading")} description={t("newhost.explain")}>
      <form className={s.form} onSubmit={submit}>
        <div className={s.field}>
          <label htmlFor={ids.name}>{t("newhost.name")}</label>
          <input id={ids.name} name="name" required autoComplete="off" spellCheck={false} />
        </div>
        <div className={s.field}>
          <label htmlFor={ids.address}>{t("newhost.address")}</label>
          <input id={ids.address} name="address" required autoComplete="off" spellCheck={false} />
          <p className={s.hint}>{t("newhost.address_hint")}</p>
        </div>
        <fieldset className={s.choices}>
          <legend className={s.legend}>{t("newhost.how")}</legend>
          {(["ping", "agent", "exporter"] as const).map((h) => (
            <label key={h} className={s.choice}>
              <input type="radio" name="how" value={h} checked={how === h} onChange={() => setHow(h)} />
              <strong>{t("newhost.how_" + h)}</strong>
              <span>{t("newhost.how_" + h + "_explain")}</span>
            </label>
          ))}
        </fieldset>
        {how === "exporter" && (
          <div className={s.field}>
            <label htmlFor={ids.url}>{t("newhost.exporter_url")}</label>
            <input id={ids.url} name="url" type="url" required spellCheck={false} />
          </div>
        )}
        <LabelsInput label={t("newhost.labels")} hint={t("newhost.labels_hint")} value={labels} onChange={setLabels} />
        {error && (
          <p className={s.error} role="alert">
            {error}
          </p>
        )}
        <div className={s.buttons}>
          <button className={s.primary} aria-busy={busy} disabled={busy}>
            {t("newhost.submit")}
          </button>
          <button type="button" className={s.secondary} onClick={cancel}>
            {t("common.cancel")}
          </button>
        </div>
      </form>
    </SettingsFrame>
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, patch } from "../api/client";
import sw from "../components/Switch.module.css";
import { Confirm } from "../forms/Confirm";
import f from "./Form.module.css";
import s from "./Host.module.css";

// What the two switches need of a host (spec 020).
export interface Switchable {
  name: string;
  version: number;
  disabled: boolean;
  stopped_normal: boolean;
  host_check?: string | null;
  proxmox?: object | null;
  coolify?: object | null;
  plugin?: object | null;
}

// useSwitch sends one flag of the host with the version the page shows, and refreshes what shows it.
function useSwitch(host: Switchable) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const send = async (field: "disabled" | "stopped_normal", on: boolean): Promise<boolean> => {
    setBusy(true);
    setError(null);
    try {
      await patch(`/hosts/${encodeURIComponent(host.name)}`, { [field]: on }, { ifMatch: host.version });
      await qc.invalidateQueries();
      return true;
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
      return false;
    } finally {
      setBusy(false);
    }
  };
  return { busy, error, send };
}

// DisableHost is the host's own switch (spec 020): Disable asks first, saying what it does; Enable
// just does it. A disabled host is kept, with its history, but nothing about it is monitored.
export function DisableHost({ host }: { host: Switchable }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const { busy, error, send } = useSwitch(host);
  if (host.disabled) {
    return (
      <>
        <button type="button" className={f.secondary} aria-busy={busy} disabled={busy} onClick={() => void send("disabled", false)}>
          {t("hostswitch.enable")}
        </button>
        {error && (
          <p className={s.error} role="alert">
            {error}
          </p>
        )}
      </>
    );
  }
  return (
    <>
      <button type="button" className={f.secondary} onClick={() => setOpen(true)}>
        {t("hostswitch.disable")}
      </button>
      <Confirm
        open={open}
        title={t("hostswitch.disable_title", { name: host.name })}
        consequences={[t("hostswitch.disable_stops"), t("hostswitch.disable_incidents"), t("hostswitch.disable_kept"), t("hostswitch.disable_reader")]}
        action={t("hostswitch.disable")}
        busy={busy}
        error={error}
        onConfirm={async () => {
          if (await send("disabled", true)) setOpen(false);
        }}
        onCancel={() => setOpen(false)}
      />
    </>
  );
}

// StoppedNormal says a machine is normally off (it starts on demand): while it is off nothing
// alerts, while it is on everything is monitored as usual. Without a reader (Proxmox VE, Coolify
// or a plugin), "off" means its host check does not answer, so a host with no host check cannot
// use it.
export function StoppedNormal({ host }: { host: Switchable }) {
  const { t } = useTranslation();
  const { busy, error, send } = useSwitch(host);
  const hasReader = Boolean(host.proxmox || host.coolify || host.plugin);
  const noCheck = !hasReader && !host.host_check;
  return (
    <div className={s.switch}>
      <label>
        <input
          type="checkbox"
          className={sw.switch}
          checked={host.stopped_normal}
          disabled={busy || (noCheck && !host.stopped_normal)}
          onChange={(e) => void send("stopped_normal", e.target.checked)}
        />
        {t("hostswitch.stopped_normal")}
      </label>
      <p className={s.muted}>
        {hasReader
          ? t("hostswitch.stopped_normal_hint")
          : noCheck && !host.stopped_normal
            ? t("hostswitch.stopped_normal_no_check")
            : t("hostswitch.stopped_normal_hint_no_reader")}
      </p>
      {error && (
        <p className={s.error} role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

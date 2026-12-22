// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { post } from "../api/client";
import { Confirm } from "../forms/Confirm";
import s from "../forms/Forms.module.css";
import f from "../routes/Form.module.css";
import { CopyText } from "./CopyText";
import { MANUAL_UNINSTALL, removeMode, type AgentState } from "./AgentUninstall.logic";

// AgentUninstall removes a host's agent (spec 059, #82): the agent is asked to uninstall itself over
// its connection and its certificate is revoked once it answers; "Revoke only" revokes at once. An
// agent that cannot be asked gets the manual command beside "Revoke only". Shown in the host's page,
// for administrators, inside the agent's own section.
export function AgentUninstall({ host, agent }: { host: string; agent: AgentState }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const mode = removeMode(agent);
  const enc = encodeURIComponent(host);

  const send = async (revokeOnly: boolean) => {
    setBusy(true);
    setError(null);
    try {
      await post(`/hosts/${enc}/agent/uninstall`, { revoke_only: revokeOnly });
      setOpen(false);
      await Promise.all([
        qc.invalidateQueries({ queryKey: ["host", host] }),
        qc.invalidateQueries({ queryKey: ["agents"] }),
        qc.invalidateQueries({ queryKey: ["hosts"] }),
      ]);
    } catch (e) {
      setError(e instanceof Error ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };

  const revokeOnly = () => void send(true);
  const uninstall = () => void send(false);

  const body =
    mode === "uninstall" ? (busy ? t("agentremove.waiting") : t("agentremove.explain")) : mode === "offline" ? t("agentremove.offline") : t("agentremove.too_old");

  return (
    <>
      <button type="button" className={`${f.secondary} ${s.danger}`} onClick={() => {
          setError(null); // a refusal of an earlier try is not about this one
          setOpen(true);
        }}>
        {t("agentremove.button")}
      </button>
      <Confirm
        open={open}
        title={t("agentremove.title", { host })}
        body={body}
        consequences={mode === "uninstall" && !busy ? [t("agentremove.stops"), t("agentremove.keeps"), t("agentremove.revokes")] : undefined}
        action={mode === "uninstall" ? t("agentremove.uninstall") : t("agentremove.revoke_only")}
        danger
        busy={busy}
        error={error}
        extra={
          mode === "uninstall" ? (
            <p>
              {t("agentremove.revoke_instead")}{" "}
              <button type="button" className={f.secondary} aria-busy={busy} disabled={busy} onClick={revokeOnly}>
                {t("agentremove.revoke_only")}
              </button>
            </p>
          ) : (
            <>
              <p>{t("agentremove.manual")}</p>
              <CopyText text={MANUAL_UNINSTALL} />
            </>
          )
        }
        onConfirm={mode === "uninstall" ? uninstall : revokeOnly}
        onCancel={() => setOpen(false)}
      />
    </>
  );
}

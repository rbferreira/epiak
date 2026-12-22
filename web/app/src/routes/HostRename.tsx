// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { ApiError, get, patch } from "../api/client";
import { Confirm } from "../forms/Confirm";
import { TextField } from "../forms/fields";
import f from "./Form.module.css";

// What GET /hosts/{name}/rename-preview answers (spec 036, FR-002).
interface Preview {
  owner?: "proxmox" | "coolify";
  counts: Record<string, number | boolean>;
  references: { kind: "pinned_chart" | "panel_chart" | "threshold"; id: number; title: string; panel?: string }[];
}

// The counts the dialog names, in the order it names them; zero ones are left out.
const counted = ["dependents", "checks", "windows", "overrides", "incidents", "knowledge", "pinned_charts", "panel_charts", "history"] as const;

// The host-name rule of FR-003, so the button waits for a name the server can take.
const hostName = /^[a-z0-9][a-z0-9._-]{0,62}$/;

// RenameHost is "Rename" on the host's page (spec 036, user story 2): the new name, what moves with
// it according to the server, and what keeps the old name. No confirmation phrase: renaming back
// undoes it. After the rename the page opens under the new address.
export function RenameHost({ host, version }: { host: string; version: number }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const nav = useNavigate();
  const [open, setOpen] = useState(false);
  const [name, setName] = useState(host);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const preview = useQuery({
    queryKey: ["rename-preview", host],
    queryFn: () => get<Preview>(`/hosts/${encodeURIComponent(host)}/rename-preview`),
    enabled: open,
  });
  const pv = preview.data;
  const to = name.trim();
  const valid = hostName.test(to) && to !== host;

  const close = () => {
    setOpen(false);
    setName(host);
    setError(null);
  };
  const rename = async () => {
    if (busy || !valid || pv?.owner) return;
    setBusy(true);
    setError(null);
    try {
      await patch(`/hosts/${encodeURIComponent(host)}`, { name: to }, { ifMatch: version });
      setOpen(false);
      await nav(`/hosts/${encodeURIComponent(to)}`, { replace: true });
      await qc.invalidateQueries();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };

  const moves: string[] = [];
  if (pv && !pv.owner) {
    for (const k of counted) {
      const n = Number(pv.counts[k] ?? 0);
      if (n > 0) moves.push(t("hostrename.count." + k, { count: n, open: Number(pv.counts.open_incidents ?? 0) }));
    }
    if (pv.counts.agent) moves.push(t("hostrename.agent"));
    if (pv.counts.vantage) moves.push(t("hostrename.vantage"));
    moves.push(t("hostrename.history"));
  }

  return (
    <>
      <button type="button" className={f.secondary} onClick={() => setOpen(true)}>
        {t("hostrename.button")}
      </button>
      <Confirm
        open={open}
        title={t("hostrename.title", { name: host })}
        body={pv?.owner ? t("hostrename.owned_" + pv.owner) : preview.isLoading ? t("common.loading") : moves.length > 0 ? t("hostrename.moves") : undefined}
        consequences={moves}
        action={t("hostrename.action")}
        busy={busy || !valid || !pv || !!pv.owner}
        error={error ?? (preview.error instanceof ApiError ? preview.error.message : null)}
        extra={
          pv && !pv.owner ? (
            <>
              {pv.references.length > 0 && (
                <>
                  <p>{t("hostrename.references")}</p>
                  <ul>
                    {pv.references.map((r) => (
                      <li key={r.kind + r.id}>
                        {t("hostrename.ref." + r.kind, { panel: r.panel })}: {r.title}
                      </li>
                    ))}
                  </ul>
                </>
              )}
              <TextField
                label={t("hostrename.new_name")}
                hint={t("hostrename.name_hint")}
                value={name}
                onChange={setName}
                spellCheck={false}
                autoFocus
                onKeyDown={(e) => {
                  if (e.key === "Enter") void rename();
                }}
              />
            </>
          ) : undefined
        }
        onConfirm={() => void rename()}
        onCancel={close}
      />
    </>
  );
}

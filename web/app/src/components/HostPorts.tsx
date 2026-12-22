// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The ports and firewall of a host (spec 087, part 2): which ports it listens on, which of them the
// server could connect to, the ones that are new and the firewall's state. An operator disables any
// port so it never raises an alert, or enables it again (#418); that is the only write here.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { ApiError, get, put } from "../api/client";
import { refetchEvery, useLive } from "../api/live";
import f from "../routes/Form.module.css";
import { firewallText, portRows, summary, type PortsAnswer } from "../routes/hostPortsModel";
import s from "../routes/HostPorts.module.css";
import { LoadFailed } from "./LoadFailed";
import { Mark } from "./Mark";
import { useNow } from "./useNow";

export function HostPorts({ host, operator }: { host: string; operator: boolean }) {
  const { t } = useTranslation();
  const live = useLive();
  const now = useNow();
  const qc = useQueryClient();
  const enc = encodeURIComponent(host);
  const q = useQuery({
    queryKey: ["host", host, "ports"],
    queryFn: () => get<PortsAnswer>(`/hosts/${enc}/ports`),
    refetchInterval: refetchEvery(live),
    staleTime: 15_000,
    retry: 0,
  });
  const accept = useMutation({
    mutationFn: ({ proto, port, accepted }: { proto: string; port: number; accepted: boolean }) =>
      put(`/hosts/${enc}/ports/${proto}/${port}/accepted`, { accepted }),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ["host", host, "ports"] });
      void qc.invalidateQueries({ queryKey: ["host", host, "health"] });
    },
  });
  const a = q.data;
  // A read that failed is said, so it is not taken for a host that never reported.
  if (!a && q.isError) return <LoadFailed query={q} />;
  // A host whose agent never reported its ports or its firewall: no block, not an empty one.
  if (!a || (!a.has_report && !a.firewall)) return null;
  const rows = portRows(a, t, now);
  const fw = firewallText(a.firewall, t, now);
  return (
    <section id="ports" className={s.panel} aria-labelledby="host-ports">
      <div className={s.head}>
        <h2 id="host-ports" className={s.heading}>
          {t("ports.title")}
        </h2>
        {a.has_report && <p className={s.summary}>{summary(a, t)}</p>}
      </div>
      {a.has_report && rows.length === 0 && <p className={s.note}>{t("ports.none")}</p>}
      {rows.length > 0 && (
        <ul className={s.list} aria-label={t("ports.list")}>
          {rows.map((r) => (
            <li key={r.id} data-state={r.state} data-id={r.id}>
              <span className={s.name}>{r.name}</span>
              <span className={s.what}>
                <span>
                  {r.where} <span className={s.muted}>· {r.owner}</span>
                  {r.seen && <span className={s.muted}> · {r.seen}</span>}
                </span>
                <span className={s.small}>{r.reach}</span>
                {r.docker && (
                  <span className={s.small}>
                    {r.docker}
                    {r.container && ` · ${t("ports.container", { name: r.container })}`}
                  </span>
                )}
              </span>
              <span className={s.actions}>
                {(r.state === "exposed" || r.state === "new") && (
                  <Mark tone={r.state === "exposed" ? "medium" : "plain"} upper={r.state === "exposed"} data-state={r.state}>
                    {t("ports.state_" + r.state)}
                  </Mark>
                )}
                {r.disabled && <span className={s.word}>{t("ports.state_disabled")}</span>}
                {operator && (
                  <button
                    type="button"
                    className={f.secondary}
                    aria-busy={accept.isPending && accept.variables?.port === r.port && accept.variables?.proto === r.proto}
                    disabled={accept.isPending}
                    aria-label={t(r.action === "disable" ? "ports.disable_aria" : "ports.enable_aria", { port: r.name })}
                    onClick={() => accept.mutate({ proto: r.proto, port: r.port, accepted: r.action === "disable" })}
                  >
                    {t(r.action === "disable" ? "ports.disable" : "ports.enable")}
                  </button>
                )}
              </span>
            </li>
          ))}
        </ul>
      )}
      {accept.isError && (
        <p className={f.error} role="alert">
          {accept.error instanceof ApiError ? accept.error.message : t("ports.error")}
        </p>
      )}
      {a.firewall && (
        <div className={s.firewall} data-reduced={a.firewall.reduced.length > 0 ? "" : undefined}>
          <span className={s.label}>{t("ports.firewall")}</span>
          <span>
            {fw.state}
            {fw.notes.length > 0 && <span className={s.muted}> · {fw.notes.join(" · ")}</span>}
          </span>
        </div>
      )}
      <p className={s.note}>{t("ports.note")}</p>
    </section>
  );
}

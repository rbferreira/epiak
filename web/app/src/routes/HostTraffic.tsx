// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { ApiError, get, post } from "../api/client";
import { refetchEvery, useLive } from "../api/live";
import f from "./Form.module.css";
import s from "./Host.module.css";
import { usualPort } from "./portServices";

interface Suggestion {
  target: string;
  ports: number[];
  connections: number;
}

// HostTraffic offers the dependencies the host's agent saw in its traffic (spec 064): what the
// host was seen using on another host, the service that usually runs on that port, and, said once,
// what recording the dependency does (#409). Nothing is added without the click; an admin records
// it or dismisses the pair for good, and a reader only sees it.
export function HostTraffic({ name, admin }: { name: string; admin: boolean }) {
  const { t } = useTranslation();
  const live = useLive();
  const qc = useQueryClient();
  const enc = encodeURIComponent(name);
  const list = useQuery({
    queryKey: ["host", name, "suggestions"],
    queryFn: () => get<Suggestion[]>(`/hosts/${enc}/dependency-suggestions`),
    refetchInterval: refetchEvery(live),
  });
  const act = useMutation({
    mutationFn: ({ verb, target }: { verb: "accept" | "dismiss"; target: string }) =>
      post(`/hosts/${enc}/dependency-suggestions/${verb}`, { target }),
    onSettled: () => qc.invalidateQueries({ queryKey: ["host", name] }),
  });
  if (!list.data?.length) return null;
  return (
    <section className={`${s.suggestion} ${s.traffic}`} aria-labelledby="traffic-title">
      <p id="traffic-title" className={s.trafficTitle}>
        {t("host.traffic_title")}
      </p>
      <p className={s.trafficIntro}>{t("host.traffic_intro", { host: name })}</p>
      <ul className={s.trafficList}>
        {list.data.map((g) => {
          const known = usualPort(g.ports);
          const ports = g.ports.join(", ");
          return (
            <li key={g.target} className={s.trafficRow}>
              <div className={s.trafficText}>
                <p className={s.trafficWhat}>
                  {known !== undefined
                    ? t("host.traffic_uses", { service: t("port." + known + ".name"), target: g.target })
                    : t("host.traffic_connects", { target: g.target })}
                </p>
                <p className={s.trafficPort}>
                  {known !== undefined
                    ? t("host.traffic_port", { ports, what: t("port." + known + ".what"), count: g.ports.length })
                    : t("host.traffic_port_unknown", { ports, count: g.ports.length })}
                </p>
              </div>
              {admin && (
                <div className={s.trafficActions}>
                  <button
                    type="button"
                    className={f.secondary}
                    disabled={act.isPending}
                    aria-label={t("host.traffic_add_label", { host: name, target: g.target })}
                    onClick={() => act.mutate({ verb: "accept", target: g.target })}
                  >
                    {t("host.traffic_add")}
                  </button>
                  <button
                    type="button"
                    className={f.secondary}
                    disabled={act.isPending}
                    aria-label={t("host.traffic_dismiss_label", { target: g.target })}
                    onClick={() => act.mutate({ verb: "dismiss", target: g.target })}
                  >
                    {t("host.traffic_dismiss")}
                  </button>
                </div>
              )}
            </li>
          );
        })}
      </ul>
      {act.error && (
        <p className={s.error} role="alert">
          {act.error instanceof ApiError ? act.error.message : t("common.network_error")}
        </p>
      )}
    </section>
  );
}

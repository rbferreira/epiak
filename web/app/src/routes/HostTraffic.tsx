// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { ApiError, get, post } from "../api/client";
import { refetchEvery, useLive } from "../api/live";
import f from "./Form.module.css";
import s from "./Host.module.css";

interface Suggestion {
  target: string;
  ports: number[];
  connections: number;
}

// HostTraffic offers the dependencies the host's agent saw in its traffic (spec 064): "web-01 talks
// to db-01 on port 5432: add the dependency?". Nothing is added without the click; an admin adds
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
    <>
      {list.data.map((g) => (
        <div key={g.target} className={s.suggestion}>
          <p className={s.trafficText}>
            {t("host.traffic_talks", { host: name, target: g.target, ports: g.ports.join(", "), count: g.ports.length })}
          </p>
          {admin && (
            <div className={s.trafficActions}>
              <button
                type="button"
                className={f.secondary}
                disabled={act.isPending}
                onClick={() => act.mutate({ verb: "accept", target: g.target })}
              >
                {t("host.traffic_add")}
              </button>
              <button
                type="button"
                className={f.secondary}
                disabled={act.isPending}
                onClick={() => act.mutate({ verb: "dismiss", target: g.target })}
              >
                {t("host.traffic_dismiss")}
              </button>
            </div>
          )}
          {act.error && (
            <p className={s.error} role="alert">
              {act.error instanceof ApiError ? act.error.message : t("common.network_error")}
            </p>
          )}
        </div>
      ))}
    </>
  );
}

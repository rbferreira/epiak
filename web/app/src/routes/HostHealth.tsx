// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The health checks of a host (spec 087, part 3): a verdict and a list of facts in plain words,
// built by the server from the incidents and series the rest of the screen uses. Color only on what
// needs someone, with its word and a link to its incident; the rest is gray (DESIGN.md §2).
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { get } from "../api/client";
import { refetchEvery, useLive } from "../api/live";
import { SeverityBadge } from "../components/Status";
import { useNow } from "../components/useNow";
import { incidentLink, rows, verdictText, type Health } from "./hostHealthModel";
import s from "./HostHealth.module.css";

export function HostHealth({ host }: { host: string }) {
  const { t, i18n } = useTranslation();
  const live = useLive();
  const now = useNow();
  const q = useQuery({
    queryKey: ["host", host, "health"],
    queryFn: () => get<Health>(`/hosts/${encodeURIComponent(host)}/health`),
    refetchInterval: refetchEvery(live),
    staleTime: 15_000,
    retry: 0,
  });
  // Nothing to say (a host with no agent and no series), or the answer did not come: no block, not an empty one.
  if (!q.data || q.data.items.length === 0) return null;
  const verdict = verdictText(q.data, t);
  const list = rows(q.data, t, i18n.language, now);
  return (
    <section className={s.panel} aria-labelledby="health-checks">
      <div className={s.head}>
        <h2 id="health-checks" className={s.heading}>
          {t("health.title")}
        </h2>
        <p className={s.verdict} role="status">
          <strong data-attention={q.data.attention > 0 ? "" : undefined}>{verdict.main}</strong>
          {verdict.extra && <span className={s.muted}> · {verdict.extra}</span>}
        </p>
      </div>
      <ul className={s.list}>
        {list.map((r) => {
          const to = incidentLink(r);
          return (
            <li key={r.id} data-state={r.state} data-severity={r.state === "attention" ? r.severity : undefined} data-id={r.id}>
              <span className={s.label}>{r.label}</span>
              <span className={s.fact}>
                <span className={r.state === "unknown" ? s.muted : undefined}>{r.fact}</span>
                {r.note && <span className={s.muted}> · {r.note}</span>}
              </span>
              <span className={s.links}>
                {r.state === "attention" && r.severity && <SeverityBadge severity={r.severity} />}
                {to && <Link to={to}>{t("health.incident", { id: r.incident })}</Link>}
                {r.chart && <a href="#charts">{t("health.chart")}</a>}
                {r.section && <a href={"#" + r.section}>{t("health.section_" + r.section)}</a>}
              </span>
            </li>
          );
        })}
      </ul>
    </section>
  );
}

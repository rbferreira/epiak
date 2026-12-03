// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The health score (spec 076): one number for the network at the top of the overview, and one for a
// host on its page. A score that cannot be checked misleads, so both list every point lost and
// where it came from, each open incident that costs points among them (spec 100). The score is
// never colored: color is for what is open now (DESIGN.md §2), and a low number is not an alert.
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { get } from "../api/client";
import { lossKey, lossText, minus, type HealthScore, type HostScore, type Loss } from "./health-score";
import { Fact } from "./HostHeader";
import s from "./HealthScore.module.css";

export function useHealthScore() {
  return useQuery({
    queryKey: ["health-score"],
    queryFn: () => get<HealthScore>("/health-score"),
    refetchInterval: 30_000,
    staleTime: 15_000,
    retry: 0,
  });
}

// Losses lists each loss as "−19 availability 98.1% in 24 h"; an open incident is its title, a link
// to it: "−20 Low memory on web1". With none, "Nothing lost.": open incidents cost points (spec 100).
export function Losses({ losses }: { losses: Loss[] }) {
  const { t, i18n } = useTranslation();
  if (losses.length === 0) return <p className={s.none}>{t("healthscore.no_losses")}</p>;
  return (
    <ul className={s.losses}>
      {losses.map((l) => (
        <li key={lossKey(l)}>
          <span className={s.points}>{minus(l.points, i18n.language)}</span>{" "}
          {l.kind === "incident" && l.incident ? (
            <Link to={`/incidents/${l.incident}`} className={s.incident}>
              {lossText(t, l, i18n.language)}
            </Link>
          ) : (
            lossText(t, l, i18n.language)
          )}
        </li>
      ))}
    </ul>
  );
}

// NetworkScore is the panel under the counters of the overview.
export function NetworkScore() {
  const { t, i18n } = useTranslation();
  const q = useHealthScore();
  const n = q.data?.network;
  const partial = q.data?.partial ?? [];
  if (!n) return null; // a score that failed to load is left out, not shown as zero
  return (
    <section className={s.panel} aria-labelledby="health-title">
      <div className={s.head}>
        <h2 id="health-title">{t("healthscore.network")}</h2>
        {n.excluded > 0 && <span className={s.hint}>{t("healthscore.left_out", { count: n.excluded })}</span>}
        {n.score !== null && partial.length > 0 && <span className={s.hint}>{partial.map((p) => t("healthscore.partial_" + p)).join(" · ")}</span>}
      </div>
      <div className={s.body}>
        <p className={s.score} aria-label={n.score === null ? undefined : t("healthscore.aria", { score: n.score })}>
          <span className={n.score === null ? `${s.big} ${s.zero}` : s.big}>{n.score ?? "–"}</span>
          {n.score !== null && <span className={s.of}>{t("healthscore.out_of")}</span>}
        </p>
        <div className={s.why}>
          {n.score === null ? (
            <p className={s.none}>{t("healthscore.none")}</p>
          ) : n.worst.length === 0 ? (
            <p className={s.none}>{t("healthscore.network_clean")}</p>
          ) : (
            <>
              <h3>{t("healthscore.worst")}</h3>
              <ol className={s.worst}>
                {n.worst.map((c) => (
                  <li key={c.host}>
                    <span className={s.points}>{minus(c.lost, i18n.language)}</span>
                    <Link to={`/hosts/${encodeURIComponent(c.host)}`} className={s.host}>
                      {c.host}
                    </Link>
                    <span className={s.detail}>
                      {t("healthscore.host_score", { score: c.score })}
                      {c.top ? " · " + lossText(t, c.top, i18n.language) : ""}
                    </span>
                  </li>
                ))}
              </ol>
            </>
          )}
        </div>
      </div>
      <details className={s.how}>
        <summary>{t("healthscore.how")}</summary>
        <p>{t("healthscore.how_host")}</p>
        <p>{t("healthscore.how_network")}</p>
      </details>
    </section>
  );
}

// HostScoreFact is the "Health" cell of a host's page: its score and every loss.
export function HostScoreFact({ host }: { host: string }) {
  const { t } = useTranslation();
  const q = useHealthScore();
  const h: HostScore | undefined = q.data?.hosts.find((x) => x.host === host);
  const partial = q.data?.partial ?? [];
  if (!h) return null;
  return (
    <Fact label={t("healthscore.host")}>
      {h.score === null ? (
        <span className={s.muted}>{t("healthscore.excluded_" + (h.excluded ?? "unknown"))}</span>
      ) : (
        <div className={s.hostScore}>
          <span className={s.score} aria-label={t("healthscore.aria", { score: h.score })}>
            <span className={s.big}>{h.score}</span>
            <span className={s.of}>{t("healthscore.out_of")}</span>
          </span>
          <Losses losses={h.losses} />
          {partial.length > 0 && h.losses[0]?.kind !== "down" && <span className={s.muted}>{partial.map((p) => t("healthscore.partial_" + p)).join(" · ")}</span>}
        </div>
      )}
    </Fact>
  );
}

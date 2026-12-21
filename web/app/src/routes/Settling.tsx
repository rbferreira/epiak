// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { get } from "../api/client";
import { useTimeZone } from "../components/Time";
import { useNow } from "../components/useNow";
import { SETTLING_REFRESH_MS, restartKindOf, restartingLine, settlingWords, type Settling } from "./settlingModel";
import s from "./Overview.module.css";

// useSettling asks what GET /settling says: shared by the line below and by the badges that name
// a restart by its kind.
function useSettling() {
  return useQuery({
    queryKey: ["settling"],
    queryFn: () => get<Settling>("/settling"),
    // Asked again once a minute otherwise: a screen left open learns of the next outage.
    refetchInterval: (query) => (query.state.data?.settling || query.state.data?.restarting?.length ? SETTLING_REFRESH_MS : 60_000),
  });
}

// useRestartKind is the kind of the restart window that covers host (reboot, poweroff...), or
// undefined when there is none.
export function useRestartKind(host: string | undefined): string | undefined {
  return restartKindOf(useSettling().data, host);
}

// SettlingLine is the one line the Overview and the Incidents screen show while Epiak waits for
// things to come up after an outage (spec 101, FR-005), and the one that says which machines
// restart (spec 116, FR-020): words only, no colour, nothing to click.
export function SettlingLine() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const now = useNow();
  const q = useSettling();
  const words = settlingWords(q.data, now, i18n.language, tz);
  const restart = restartingLine(q.data, now, i18n.language, tz);
  if (!words && !restart) return null;
  return (
    <>
      {words && (
        <p className={s.review} role="status">
          {t("settling.line", words)}
        </p>
      )}
      {restart && (
        <p className={s.review} role="status">
          {t(restart.key, restart.params)}
        </p>
      )}
    </>
  );
}

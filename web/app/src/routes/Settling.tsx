// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { get } from "../api/client";
import { useTimeZone } from "../components/Time";
import { useNow } from "../components/useNow";
import { SETTLING_REFRESH_MS, settlingWords, type Settling } from "./settlingModel";
import s from "./Overview.module.css";

// SettlingLine is the one line the Overview and the Incidents screen show while Epiak waits for
// things to come up after an outage (spec 101, FR-005): words only, no colour, nothing to click.
export function SettlingLine() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const now = useNow();
  const q = useQuery({
    queryKey: ["settling"],
    queryFn: () => get<Settling>("/settling"),
    // Asked again once a minute otherwise: a screen left open learns of the next outage.
    refetchInterval: (query) => (query.state.data?.settling ? SETTLING_REFRESH_MS : 60_000),
  });
  const words = settlingWords(q.data, now, i18n.language, tz);
  if (!words) return null;
  return (
    <p className={s.review} role="status">
      {t("settling.line", words)}
    </p>
  );
}

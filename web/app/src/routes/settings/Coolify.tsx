// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import { CoolifyFound, type CoolifyTest } from "../NewCoolify";
import { ReaderList, type ReaderStatus } from "./ReaderList";

interface CoolifyStatus extends ReaderStatus {
  servers: number;
  resources: number;
}

// Coolify lists the Coolify instances Epiak reads (spec 012): how each read goes, and its address,
// token and certificate changed, tested or removed.
export default function Coolify() {
  const { t } = useTranslation();
  return (
    <ReaderList<CoolifyStatus, CoolifyTest>
      area="coolify"
      queryKey="coolify"
      apiPath="/coolify/instances"
      addTo="/coolify/new"
      addLabel={t("coolify.add")}
      emptyText={t("coolify.none")}
      urlExample="http://192.0.2.10:8000"
      secretLabel={t("coolify.field_secret")}
      fingerprintHint={t("coolify.fingerprint_hint")}
      removeLabel={t("coolify.remove")}
      readStatus={(st, when) => t("coolify.read", { when, servers: st.servers, resources: st.resources })}
      renderFound={(found) => <CoolifyFound found={found} />}
    />
  );
}

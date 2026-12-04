// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import { Found, type ClusterTest } from "../NewCluster";
import { ReaderList, type ReaderStatus } from "./ReaderList";

interface ClusterStatus extends ReaderStatus {
  nodes: number;
  guests: number;
}

// Clusters are the Proxmox VE clusters Epiak reads (spec 005, spec 006 story 6): how each read
// goes, and its address, token and certificate changed, tested or removed.
export default function Clusters() {
  const { t } = useTranslation();
  return (
    <ReaderList<ClusterStatus, ClusterTest>
      area="clusters"
      queryKey="clusters"
      apiPath="/proxmox/clusters"
      addTo="/proxmox/new"
      addLabel={t("overview.add_cluster")}
      emptyText={t("clusters.none")}
      urlExample="https://192.0.2.10:8006"
      tokenId={{ example: "epiak@pve!monitor" }}
      secretLabel={t("clusters.field_secret")}
      fingerprintHint={t("clusters.fingerprint_hint")}
      removeLabel={t("clusters.remove")}
      readStatus={(st, when) => t("clusters.read", { when, nodes: st.nodes, guests: st.guests })}
      renderFound={(found) => <Found found={found} />}
    />
  );
}

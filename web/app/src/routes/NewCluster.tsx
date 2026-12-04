// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import { CopyText } from "../components/CopyText";
import s from "./Form.module.css";
import { NewReader, ReaderFound } from "./NewReader";

// What a test read found (contracts: ClusterTest).
export interface ClusterTest {
  version: string;
  nodes: number;
  guests: number;
  storages: number;
  would_add: string[];
  would_adopt: string[];
}

// The commands that make a read-only token, as root on any node of the cluster.
export const tokenCommands = [
  "pveum user add epiak@pve --comment 'Epiak, read only'",
  "pveum acl modify / --users epiak@pve --roles PVEAuditor",
  "pveum user token add epiak@pve monitor --privsep 0",
].join("\n");

// normalizeURL accepts "192.0.2.10" or "pve1.lan:8006" and writes the address the API needs.
export function normalizeURL(raw: string): string {
  let u = raw.trim().replace(/\/+$/, "");
  if (!u) return u;
  if (!/^https?:\/\//i.test(u)) u = "https://" + u;
  if (!/:\d+$/.test(u.replace(/^https?:\/\//i, ""))) u += ":8006";
  return u;
}

// NewCluster adds a Proxmox VE cluster (spec 005, FR-008): its address and a read-only token, a
// first contact that shows the certificate to confirm, a test that says what will be added and
// adopted, and only then the cluster is saved.
export default function NewCluster() {
  const { t } = useTranslation();
  return (
    <NewReader<ClusterTest>
      parent={{ to: "/settings/clusters", label: t("settings.area.clusters.title") }}
      testPath="/proxmox/test"
      createPath="/proxmox/clusters"
      tlsUnknownCode="tls_unknown"
      invalidate={["overview", "hosts"]}
      normalizeURL={normalizeURL}
      tokenId={{ label: t("newcluster.token_id"), initial: "epiak@pve!monitor" }}
      tokenSection={{
        heading: t("newcluster.token_heading"),
        explain: t("newcluster.token_explain"),
        body: (
          <>
            <p className={s.hint}>{t("newcluster.token_run")}</p>
            <CopyText text={tokenCommands} />
          </>
        ),
      }}
      formSection={{ heading: t("newcluster.cluster_heading"), explain: t("newcluster.cluster_explain") }}
      labels={{
        heading: t("newcluster.heading"),
        added: (name) => t("newcluster.added", { name }),
        reading: t("newcluster.reading"),
        urlHint: t("newcluster.url_hint"),
        secret: t("newcluster.secret"),
        secretHint: t("newcluster.secret_hint"),
        fingerprintExplain: t("newcluster.fingerprint_explain"),
        fingerprintConfirm: t("newcluster.fingerprint_confirm"),
        add: t("newcluster.add"),
      }}
      renderFound={(found) => <Found found={found} />}
    />
  );
}

// Found says what the first read will do, before anything is saved.
export function Found({ found }: { found: ClusterTest }) {
  const { t } = useTranslation();
  return (
    <ReaderFound
      summary={t("newcluster.found", { version: found.version, nodes: found.nodes, guests: found.guests, storages: found.storages })}
      explain={t("newcluster.adopt_explain")}
      found={found}
    />
  );
}

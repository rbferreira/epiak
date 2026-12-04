// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import s from "./Form.module.css";
import { NewReader, ReaderFound } from "./NewReader";

// What a test read found (internal/api/coolify.go: coolifyTest).
export interface CoolifyTest {
  version: string;
  servers: number;
  resources: number;
  skipped: number;
  would_add: string[];
  would_adopt: string[];
}

// normalizeURL accepts "192.0.2.10" (Coolify's default is http on port 8000) or "coolify.example.com"
// (https), and writes the address the API needs; an address with a scheme is kept.
export function normalizeURL(raw: string): string {
  const u = raw.trim().replace(/\/+$/, "");
  if (!u || /^https?:\/\//i.test(u)) return u;
  if (/^\d{1,3}(\.\d{1,3}){3}(:\d+)?$/.test(u)) return "http://" + (u.includes(":") ? u : u + ":8000");
  return "https://" + u;
}

// NewCoolify adds a Coolify instance (spec 012): its address and a token that can only read, a
// first contact that shows the certificate to confirm when it is not trusted, a test that says what
// will be added and adopted, and only then the instance is saved.
export default function NewCoolify() {
  const { t } = useTranslation();
  return (
    <NewReader<CoolifyTest>
      parent={{ to: "/settings/coolify", label: t("settings.area.coolify.title") }}
      testPath="/coolify/test"
      createPath="/coolify/instances"
      tlsUnknownCode="coolify_tls_unknown"
      invalidate={["overview", "hosts", "coolify"]}
      normalizeURL={normalizeURL}
      tokenSection={{
        heading: t("newcoolify.token_heading"),
        explain: t("newcoolify.token_explain"),
        body: <p className={s.hint}>{t("newcoolify.token_steps")}</p>,
      }}
      formSection={{ heading: t("newcoolify.instance_heading"), explain: t("newcoolify.instance_explain") }}
      labels={{
        heading: t("newcoolify.heading"),
        added: (name) => t("newcoolify.added", { name }),
        reading: t("newcoolify.reading"),
        urlHint: t("newcoolify.url_hint"),
        secret: t("newcoolify.secret"),
        secretHint: t("newcoolify.secret_hint"),
        fingerprintExplain: t("newcoolify.fingerprint_explain"),
        fingerprintConfirm: t("newcoolify.fingerprint_confirm"),
        add: t("newcoolify.add"),
      }}
      renderFound={(found) => <CoolifyFound found={found} />}
    />
  );
}

// CoolifyFound says what the first read will do, before anything is saved.
export function CoolifyFound({ found }: { found: CoolifyTest }) {
  const { t } = useTranslation();
  return (
    <ReaderFound
      summary={t("newcoolify.found", { version: found.version, servers: found.servers, resources: found.resources })}
      explain={t("newcoolify.adopt_explain")}
      found={found}
    />
  );
}

// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import { Select, TextField } from "../../forms/fields";
import { SecretField } from "../../forms/SecretField";

// The channel kinds of spec 037, beside Telegram and webhook (spec 002).
export const moreKinds = ["email", "ntfy", "discord", "slack"] as const;
export type MoreKind = (typeof moreKinds)[number];
export const isMoreKind = (k: string): k is MoreKind => (moreKinds as readonly string[]).includes(k);

// What the form holds for them; `to` and `port` are text while typed.
export interface MoreFields {
  host: string;
  port: string;
  security: string;
  username: string;
  from: string;
  to: string;
  url: string;
  topic: string;
  secret?: string; // undefined: unchanged; "": removed (email and ntfy, where it is optional)
}

export const emptyMore: MoreFields = { host: "", port: "", security: "starttls", username: "", from: "", to: "", url: "", topic: "" };

// moreFrom reads a channel the API answered into the form.
export function moreFrom(c: { host?: string; port?: number; security?: string; username?: string; from?: string; to?: string[]; url?: string; topic?: string }): MoreFields {
  return {
    host: c.host ?? "",
    port: c.port ? String(c.port) : "",
    security: c.security || "starttls",
    username: c.username ?? "",
    from: c.from ?? "",
    to: (c.to ?? []).join(", "),
    url: c.url ?? "",
    topic: c.topic ?? "",
  };
}

// moreBody is what the API takes for a kind: only that kind's fields, the secret only when typed.
export function moreBody(kind: MoreKind, v: MoreFields): Record<string, unknown> {
  const body: Record<string, unknown> = {};
  if (kind === "email") {
    body.host = v.host.trim();
    // A port that is not a number goes as typed, for the server to refuse by name: Number() of it
    // would turn into null and the default.
    body.port = v.port.trim() === "" ? 0 : /^\d+$/.test(v.port.trim()) ? Number(v.port) : v.port.trim();
    body.security = v.security;
    body.username = v.username.trim();
    body.from = v.from.trim();
    body.to = v.to
      .split(/[,;\s]+/)
      .map((a) => a.trim())
      .filter(Boolean);
  } else if (kind === "ntfy") {
    body.url = v.url.trim();
    body.topic = v.topic.trim();
  }
  if (v.secret !== undefined) body.secret = v.secret.trim();
  return body;
}

interface Props {
  kind: MoreKind;
  value: MoreFields;
  set: <K extends keyof MoreFields>(k: K, v: MoreFields[K]) => void;
  errors?: Partial<Record<string, string>>;
  hasSecret?: boolean; // editing a channel: the secret is kept unless replaced
  creating?: boolean; // a new channel: the secret is a plain password field
}

// MoreChannelFields are the settings of an email, ntfy, Discord or Slack channel. Each secret (the
// SMTP password, the ntfy token, the Discord or Slack webhook address) is never shown back.
export function MoreChannelFields({ kind, value: v, set, errors = {}, hasSecret = false, creating = false }: Props) {
  const { t } = useTranslation();
  const secretLabel = t("channels.secret_" + kind);
  const secretHint = t("channels.secret_" + kind + "_hint");
  const secret = creating ? (
    <TextField
      label={secretLabel}
      hint={secretHint}
      value={v.secret ?? ""}
      onChange={(x) => set("secret", x === "" ? undefined : x)}
      error={errors.secret}
      type="password"
      autoComplete="new-password"
      spellCheck={false}
      required={kind === "discord" || kind === "slack"}
    />
  ) : (
    <SecretField
      label={secretLabel}
      hint={secretHint}
      hasSecret={hasSecret}
      value={v.secret}
      onChange={(x) => set("secret", x)}
      error={errors.secret}
      removable={kind === "email" || kind === "ntfy"}
    />
  );
  if (kind === "email") {
    return (
      <>
        <TextField label={t("channels.field_host")} example="smtp.example.com" value={v.host} onChange={(x) => set("host", x)} error={errors.host} required spellCheck={false} />
        <Select
          label={t("channels.field_security")}
          hint={t("channels.security_hint")}
          value={v.security}
          onChange={(x) => set("security", x)}
          error={errors.security}
          options={["starttls", "tls", "none"].map((x) => ({ value: x, label: t("channels.security_" + x) }))}
        />
        <TextField label={t("channels.field_port")} hint={t("channels.port_hint")} example="587" value={v.port} onChange={(x) => set("port", x)} error={errors.port} inputMode="numeric" />
        <TextField label={t("channels.field_username")} hint={t("channels.username_hint")} value={v.username} onChange={(x) => set("username", x)} error={errors.username} autoComplete="off" spellCheck={false} />
        {secret}
        <TextField label={t("channels.field_from")} example="epiak@example.com" value={v.from} onChange={(x) => set("from", x)} error={errors.from} required type="email" />
        <TextField label={t("channels.field_to")} hint={t("channels.to_hint")} example="ops@example.com, me@example.com" value={v.to} onChange={(x) => set("to", x)} error={errors.to} required />
      </>
    );
  }
  if (kind === "ntfy") {
    return (
      <>
        <TextField label={t("channels.field_server")} hint={t("channels.server_hint")} example="https://ntfy.sh" value={v.url} onChange={(x) => set("url", x)} error={errors.url} type="url" spellCheck={false} />
        <TextField label={t("channels.field_topic")} hint={t("channels.topic_hint")} example="homelab-alerts" value={v.topic} onChange={(x) => set("topic", x)} error={errors.topic} required spellCheck={false} />
        {secret}
      </>
    );
  }
  return secret;
}

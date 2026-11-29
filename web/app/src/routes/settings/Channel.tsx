// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams } from "react-router";
import { ApiError, del, get, patch, post } from "../../api/client";
import { SettingsFrame } from "../../components/SettingsFrame";
import { CopyText } from "../../components/CopyText";
import { Confirm } from "../../forms/Confirm";
import { Conflict } from "../../forms/Conflict";
import { Select, TextField, Toggle } from "../../forms/fields";
import { SecretField } from "../../forms/SecretField";
import { useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import f from "../Form.module.css";
import s from "../../forms/Forms.module.css";
import type { Channel as ChannelView } from "./Channels";
import { isMoreKind, moreBody, moreFrom, MoreChannelFields, type MoreFields } from "./ChannelKinds";
import { TemplateEditor } from "./Templates";
import { QuietHoursFields } from "./QuietHours";
import { quietBody, quietFrom, quietValid, type Quiet } from "./quietModel";

type Draft = Pick<ChannelView, "id" | "name" | "kind" | "language" | "chat_id" | "has_secret" | "enabled" | "version"> & MoreFields & { quiet: Quiet | null };

const toDraft = (c: ChannelView): Draft => ({
  ...moreFrom(c),
  id: c.id,
  name: c.name,
  kind: c.kind,
  language: c.language,
  chat_id: c.chat_id ?? "",
  url: c.url ?? "",
  has_secret: c.has_secret,
  enabled: c.enabled,
  version: c.version,
  quiet: quietFrom(c.quiet_hours),
});

// Channel is one channel's page (spec 006 story 2): what it is, a test, its messages, removal.
export default function Channel() {
  const { id = "" } = useParams();
  const { t } = useTranslation();
  const q = useQuery({ queryKey: ["channel", id], queryFn: () => get<ChannelView>(`/channels/${id}`) });
  // A webhook's new secret outlives the form, which starts again at each new version.
  const [secretOnce, setSecretOnce] = useState<string | null>(null);
  const parent = { to: "/settings/channels", label: t("settings.area.channels.title") };
  if (q.isPending) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  if (!q.data) {
    return (
      <SettingsFrame title={t("channels.not_found")} description={null} parent={parent}>
        <Link to="/settings/channels">{t("channels.back")}</Link>
      </SettingsFrame>
    );
  }
  return (
    <SettingsFrame title={q.data.name} description={t("channels.detail_explain", { kind: t("channels.kind_" + q.data.kind) })} parent={parent}>
      <div className={f.sections}>
        <ChannelForm channel={q.data} secretOnce={secretOnce} onSecret={setSecretOnce} />
        {q.data.kind !== "webhook" ? (
          <TemplateEditor channel={q.data} />
        ) : (
          <section className={f.section} aria-labelledby="payload">
            <div className={f.about}>
              <h2 id="payload">{t("templates.title")}</h2>
              <p>{t("channels.webhook_payload")}</p>
            </div>
          </section>
        )}
      </div>
    </SettingsFrame>
  );
}

function ChannelForm({ channel, secretOnce, onSecret }: { channel: ChannelView; secretOnce: string | null; onSecret: (s: string | null) => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const form = useForm(toDraft(channel), async () => toDraft(await get<ChannelView>(`/channels/${channel.id}`)), t("common.network_error"));
  const leave = useUnsaved(form.dirty);
  const [test, setTest] = useState<{ ok: boolean; error?: string } | null>(null);
  const [removing, setRemoving] = useState(false);
  const [removeError, setRemoveError] = useState<string | null>(null);
  const d = form.draft;
  const telegram = d.kind === "telegram";
  const more = isMoreKind(d.kind) ? d.kind : null;
  // A save elsewhere on the page (the messages) makes a new version: follow it unless editing.
  const { dirty, reset } = form;
  useEffect(() => {
    if (!dirty) reset(toDraft(channel));
  }, [channel, dirty, reset]);

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    await form.submit(async (draft) => {
      const body: Record<string, unknown> = { name: draft.name.trim(), language: draft.language, enabled: draft.enabled, quiet_hours: quietBody(draft.quiet) };
      if (more) Object.assign(body, moreBody(more, draft));
      else if (telegram) body.chat_id = draft.chat_id?.trim();
      else body.url = draft.url?.trim();
      if (!more && draft.secret !== undefined) body.secret = draft.secret;
      const out = await patch<ChannelView>(`/channels/${channel.id}`, body, { ifMatch: draft.version });
      await qc.invalidateQueries({ queryKey: ["channels"] });
      await qc.invalidateQueries({ queryKey: ["channel", String(channel.id)] });
      return toDraft(out);
    });
  };
  const regenerate = async () => {
    try {
      const out = await patch<ChannelView>(`/channels/${channel.id}`, { regenerate_secret: true }, { ifMatch: d.version });
      onSecret(out.secret_once ?? null);
      await qc.invalidateQueries({ queryKey: ["channel", String(channel.id)] });
    } catch (e) {
      setTest({ ok: false, error: e instanceof ApiError ? e.message : t("common.network_error") });
    }
  };
  const sendTest = async () => {
    setTest(null);
    try {
      setTest(await post<{ ok: boolean; error?: string }>(`/channels/${channel.id}/test`));
    } catch (e) {
      setTest({ ok: false, error: e instanceof ApiError ? e.message : t("common.network_error") });
    }
  };
  const remove = async () => {
    try {
      await del(`/channels/${channel.id}`, { ifMatch: d.version });
      await qc.invalidateQueries({ queryKey: ["channels"] });
      navigate("/settings/channels");
    } catch (e) {
      setRemoveError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };

  return (
    <section className={f.section} aria-labelledby="channel-what">
      <div className={f.about}>
        <h2 id="channel-what">{t("channels.kind_" + d.kind)}</h2>
        <p>{t("channels." + d.kind + "_explain")}</p>
      </div>
      <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={t("channels.edit")}>
        {form.conflict && <Conflict mine={d} theirs={form.conflict} label={(k) => t("channels.field_" + k)} onReload={form.takeTheirs} onOverwrite={form.keepMine} />}
        <TextField label={t("channels.field_name")} value={d.name} onChange={(v) => form.set("name", v)} error={form.errors.name} required />
        <Select
          label={t("channels.field_language")}
          hint={t("channels.language_hint")}
          value={d.language}
          onChange={(v) => form.set("language", v)}
          error={form.errors.language}
          options={["en", "pt-BR"].map((l) => ({ value: l, label: t("language." + l) }))}
        />
        {more ? (
          <MoreChannelFields kind={more} value={d} set={(k, v) => form.set(k, v as Draft[typeof k])} errors={form.errors} hasSecret={d.has_secret} />
        ) : telegram ? (
          <>
            <TextField label={t("newchannel.chat")} hint={t("newchannel.chat_hint")} value={d.chat_id ?? ""} onChange={(v) => form.set("chat_id", v)} error={form.errors.chat_id} inputMode="numeric" />
            <SecretField label={t("newchannel.token")} hint={t("newchannel.token_hint")} hasSecret={d.has_secret} value={d.secret} onChange={(v) => form.set("secret", v)} error={form.errors.secret} />
          </>
        ) : (
          <>
            {channel.url_has_credentials && (
              <p className={f.bad} role="alert">
                {t("channels.url_credentials")}
              </p>
            )}
            <TextField label={t("channels.field_url")} example="https://hooks.example.com/epiak" value={d.url ?? ""} onChange={(v) => form.set("url", v)} error={form.errors.url} type="url" />
            <div className={f.field}>
              <span className={f.legend}>{t("channels.signing_secret")}</span>
              <p className={f.hint}>{t("channels.signing_secret_hint")}</p>
              {secretOnce ? (
                <div className={f.done}>
                  <CopyText text={secretOnce} />
                  <p className={f.hint}>{t("channels.secret_once")}</p>
                </div>
              ) : (
                <span>
                  <button type="button" className={f.secondary} onClick={regenerate}>
                    {t("channels.regenerate")}
                  </button>
                </span>
              )}
            </div>
          </>
        )}
        <QuietHoursFields value={d.quiet} onChange={(q) => form.set("quiet", q)} errors={form.errors} held={channel.status?.held} />
        <div className={f.rows}>
          <Toggle label={t("channels.field_enabled")} hint={t("channels.enabled_hint")} checked={d.enabled} onChange={(v) => form.set("enabled", v)} />
        </div>
        {form.formError && (
          <p className={f.error} role="alert">
            {form.formError}
          </p>
        )}
        {test &&
          (test.ok ? (
            <p className={f.ok} role="status">
              {t(telegram ? "newchannel.test_ok" : "newchannel.test_ok_other")}
            </p>
          ) : (
            <p className={f.bad} role="alert">
              {t("newchannel.test_failed", { error: test.error ?? "" })}
            </p>
          ))}
        <div className={f.buttons}>
          <button className={f.primary} aria-busy={form.saving} disabled={form.saving || !form.dirty || (d.quiet !== null && !quietValid(d.quiet))}>
            {t("form.save")}
          </button>
          <button type="button" className={f.secondary} onClick={form.revert} aria-busy={form.saving} disabled={form.saving || !form.dirty}>
            {t("common.cancel")}
          </button>
          <button type="button" className={f.secondary} onClick={sendTest} disabled={form.dirty}>
            {t("newchannel.test")}
          </button>
          <button type="button" className={`${f.secondary} ${s.danger}`} onClick={() => setRemoving(true)}>
            {t("channels.remove")}
          </button>
        </div>
        <Confirm
          open={removing}
          title={t("channels.remove_title", { name: channel.name })}
          consequences={[t("channels.remove_pending"), t("channels.remove_history")]}
          action={t("channels.remove")}
          danger
          error={removeError}
          onConfirm={remove}
          onCancel={() => setRemoving(false)}
        />
        {leave}
      </form>
    </section>
  );
}

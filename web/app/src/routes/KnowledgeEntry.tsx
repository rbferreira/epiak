// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Fragment, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams } from "react-router";
import { ApiError, del, get, post, put } from "../api/client";
import { fieldsOf, missing, subjectLink, subjectWords, toInput, type Entry, type EntryInput } from "../api/knowledge";
import { can, useMe } from "../api/session";
import { useAiStatus } from "../api/ai";
import { BackLink } from "../components/BackLink";
import { EntryForm } from "../components/EntryForm";
import { Mark } from "../components/Mark";
import { Rewrite } from "../components/Rewrite";
import { useNow } from "../components/useNow";
import { When } from "../components/When";
import { kindTone } from "./knowledgeModel";
import s from "../components/Knowledge.module.css";

// KnowledgeEntry is one entry (spec 009, US3; reorganised by spec 023): the content first, and
// beside it what it is about and where it came from. A draft says so at the top and offers the
// three things to do with it: confirm, edit, discard. A save over someone else's change is
// refused and keeps what was typed.
export default function KnowledgeEntry() {
  const { id } = useParams();
  const { t } = useTranslation();
  const now = useNow();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const operator = can(useMe().data, "operator");
  const [editing, setEditing] = useState(false);
  const [asking, setAsking] = useState(false);
  const [lacking, setLacking] = useState<string[]>([]);
  const ai = useAiStatus();
  const q = useQuery({
    queryKey: ["knowledge", "entry", id],
    queryFn: () => get<Entry>(`/knowledge/${id}`),
    retry: (n, e) => !(e instanceof ApiError && e.status === 404) && n < 1,
  });
  const refresh = () => void qc.invalidateQueries({ queryKey: ["knowledge"] });
  const save = useMutation({
    mutationFn: ({ input, confirm }: { input: EntryInput; confirm: boolean }) =>
      confirm ? post<Entry>(`/knowledge/${id}/confirm`, input, { ifMatch: q.data?.version }) : put<Entry>(`/knowledge/${id}`, input, { ifMatch: q.data?.version }),
    onSuccess: () => {
      setEditing(false);
      setLacking([]);
      refresh();
    },
  });
  const status = useMutation({
    mutationFn: (action: "archive" | "restore") => post<Entry>(`/knowledge/${id}/${action}`, undefined, { ifMatch: q.data?.version }),
    onSuccess: refresh,
  });
  const discard = useMutation({
    mutationFn: () => del(`/knowledge/${id}`, { ifMatch: q.data?.version }),
    onSuccess: () => {
      refresh();
      navigate("/knowledge?view=drafts");
    },
  });

  if (q.isPending) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  if (q.isError || !q.data) {
    return (
      <section className={s.page}>
        <BackLink to="/knowledge" label={t("knowledge.back_library")} />
        <h1>{t("knowledge.not_found")}</h1>
      </section>
    );
  }
  const e = q.data;
  const draft = e.status === "draft";
  const gone = new Set(e.subjects_gone ?? []);
  const goneIncidents = new Set(e.incidents_gone ?? []);
  const err = (save.error ?? status.error ?? discard.error) as Error | null;
  const who = e.origin === "ai" ? t("knowledge.origin.ai", { model: e.model }) : e.origin === "mechanical" ? t("knowledge.origin.mechanical") : e.created_by;

  // Confirm: when the draft already has all it needs, one click; otherwise the form opens and says
  // what is still missing (a resolution needs the fix that Epiak cannot know).
  const confirm = () => {
    const input = toInput(e);
    const lack = missing(input, true);
    if (lack.length === 0) {
      save.mutate({ input, confirm: true });
    } else {
      setLacking(lack);
      setEditing(true);
    }
  };

  return (
    <article className={s.page}>
      <BackLink to={draft ? "/knowledge?view=drafts" : "/knowledge"} label={draft ? t("knowledge.back_queue") : t("knowledge.back_library")} />
      <header className={s.entryTitleRow}>
        <h1>{e.title}</h1>
        <Mark tone={kindTone(e.type)} data-kind={e.type}>
          {t("knowledge.kind_short." + e.type)}
        </Mark>
        {e.status === "draft" && (
          <Mark tone="medium" dot data-state="draft">
            {t("knowledge.state_short.draft")}
          </Mark>
        )}
        {e.status === "archived" && (
          <Mark data-state="archived">
            {t("knowledge.state_short.archived")}
          </Mark>
        )}
        {e.expired && <Mark>{t("knowledge.expired")}</Mark>}
      </header>
      {err && (
        <p className={s.error} role="alert">
          {err instanceof ApiError && err.code === "version_conflict" ? t("knowledge.conflict") : err.message}
        </p>
      )}
      {draft && (
        <section className={s.draftBar} aria-label={t("knowledge.status.draft")}>
          <p>{operator ? t("knowledge.draft_bar", { who }) : t("knowledge.draft_waiting_viewer")}</p>
          {operator && !editing && (
            <div className={s.buttons}>
              <button type="button" className={s.primary} onClick={confirm} disabled={save.isPending}>
                {t("knowledge.confirm")}
              </button>
              <button type="button" className={s.secondary} onClick={() => setEditing(true)}>
                {t("knowledge.edit")}
              </button>
              {asking ? (
                <span className={s.ask} role="group" aria-label={t("knowledge.discard_ask")}>
                  <span>{t("knowledge.discard_ask")}</span>
                  <button type="button" className={s.secondary} onClick={() => discard.mutate()} disabled={discard.isPending}>
                    {t("knowledge.discard_yes")}
                  </button>
                  <button type="button" className={s.plain} onClick={() => setAsking(false)}>
                    {t("knowledge.discard_no")}
                  </button>
                </span>
              ) : (
                <button type="button" className={s.secondary} onClick={() => setAsking(true)}>
                  {t("knowledge.discard")}
                </button>
              )}
            </div>
          )}
        </section>
      )}
      <div className={s.entryGrid}>
        <div className={s.main}>
          <section className={s.panel} aria-labelledby="entry">
            <div className={s.head}>
              <h2 id="entry">{t("knowledge.entry")}</h2>
              {operator && !editing && !draft && (
                <div className={s.tools}>
                  <button type="button" className={s.secondary} onClick={() => setEditing(true)}>
                    {t("knowledge.edit")}
                  </button>
                  {e.status === "confirmed" && (
                    <button type="button" className={s.secondary} onClick={() => status.mutate("archive")} disabled={status.isPending}>
                      {t("knowledge.archive")}
                    </button>
                  )}
                  {e.status === "archived" && (
                    <button type="button" className={s.secondary} onClick={() => status.mutate("restore")} disabled={status.isPending}>
                      {t("knowledge.restore")}
                    </button>
                  )}
                </div>
              )}
            </div>
            {editing ? (
              <>
                {lacking.length > 0 && (
                  <p className={s.status} role="status">
                    {t("knowledge.form.missing", { fields: lacking.map((k) => t(k === "title" ? "knowledge.form.title" : k === "subjects" ? "knowledge.form.subjects" : "knowledge.field." + k)).join(", ") })}
                  </p>
                )}
                <EntryForm
                  initial={toInput(e)}
                  offered={e.subjects}
                  confirming={e.status !== "archived"}
                  submitLabel={draft ? t("knowledge.confirm") : t("knowledge.save")}
                  busy={save.isPending}
                  onSubmit={(input) => save.mutate({ input, confirm: draft })}
                  onCancel={() => {
                    setEditing(false);
                    setLacking([]);
                    save.reset();
                  }}
                />
              </>
            ) : (
              <>
                {fieldsOf[e.type].some((k) => e.fields[k]) && (
                  <dl className={s.dl}>
                    {fieldsOf[e.type]
                      .filter((k) => e.fields[k])
                      .map((k) => (
                        <Fragment key={k}>
                          <dt>{t("knowledge.field." + k)}</dt>
                          <dd>
                            {k === "url" ? (
                              <a href={e.fields[k]} target="_blank" rel="noreferrer noopener">
                                {e.fields[k]}
                              </a>
                            ) : (
                              <span className={s.text}>{e.fields[k]}</span>
                            )}
                          </dd>
                        </Fragment>
                      ))}
                  </dl>
                )}
                {e.body && <p className={s.form + " " + s.text}>{e.body}</p>}
              </>
            )}
          </section>
          {draft && operator && !editing && ai.data?.draft_rewrite && <Rewrite key={e.version} entry={e} />}
        </div>
        <aside className={s.panel} aria-labelledby="about">
          <div className={s.head}>
            <h2 id="about">{t("knowledge.about")}</h2>
          </div>
          <dl className={s.side}>
            <dt>{t("knowledge.form.subjects")}</dt>
            <dd>
              <ul className={s.plainList}>
                {e.subjects.map((sub) => {
                  const link = subjectLink(sub);
                  return (
                    <li key={sub} title={sub}>
                      {link && !gone.has(sub) ? <Link to={link}>{subjectWords(t, sub)}</Link> : subjectWords(t, sub)}
                      {gone.has(sub) && ` (${t("knowledge.gone")})`}
                    </li>
                  );
                })}
              </ul>
            </dd>
            {e.incidents.length > 0 && (
              <>
                <dt>{t("knowledge.incidents")}</dt>
                <dd className={s.mono}>
                  {e.incidents.map((n, i) => (
                    <span key={n}>
                      {i > 0 && " · "}
                      {goneIncidents.has(n) ? `#${n} (${t("knowledge.not_in_history")})` : <Link to={`/incidents/${n}`}>#{n}</Link>}
                    </span>
                  ))}
                </dd>
              </>
            )}
            <dt>{t("knowledge.written_by")}</dt>
            <dd>
              {who}
              <br />
              <When at={e.created_at} now={now} exact align="left" />
            </dd>
            {e.confirmed_by && (
              <>
                <dt>{t("knowledge.confirmed_by")}</dt>
                <dd>
                  {e.confirmed_by}
                  {e.confirmed_at && (
                    <>
                      <br />
                      <When at={e.confirmed_at} now={now} exact align="left" />
                    </>
                  )}
                </dd>
              </>
            )}
            {e.updated_by && (
              <>
                <dt>{t("knowledge.updated_by")}</dt>
                <dd>
                  {e.updated_by}
                  {e.updated_at && (
                    <>
                      <br />
                      <When at={e.updated_at} now={now} exact align="left" />
                    </>
                  )}
                </dd>
              </>
            )}
          </dl>
        </aside>
      </div>
    </article>
  );
}

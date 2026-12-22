// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Menu from "@radix-ui/react-dropdown-menu";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, NavLink, useLocation, useNavigate, useParams } from "react-router";
import { useAgent, type AgentInfo, type Conversation, type ConversationView } from "../api/agent";
import { ApiError, del, get, post } from "../api/client";
import { BackLink } from "../components/BackLink";
import { Empty } from "../components/Empty";
import { Icon } from "../components/Icon";
import { LoadFailed } from "../components/LoadFailed";
import { lastPage } from "../components/lastPage";
import { useTimeZone } from "../components/Time";
import { useNow } from "../components/useNow";
import { Confirm } from "../forms/Confirm";
import { Turns } from "./AgentTurn";
import { canSend, doingText, groupConversations, mayText, subjectOf, tokensOf, turnsOf } from "./agentModel";
import { EpibotTabs } from "./EpibotTabs";
import NotFound from "./NotFound";
import s from "./Agent.module.css";

const listKey = ["conversations"] as const;

// Agent is the place of the agent plugin (spec 109): the person's conversations at the left, one
// conversation at the right. Without an agent on, there is no such place: it is the not-found
// screen, as any address that is nothing.
export default function Agent() {
  const { t } = useTranslation();
  const info = useAgent();
  const { id } = useParams();
  if (info.isPending) return <p role="status">{t("common.loading")}</p>;
  // Not "no such place": the answer did not come.
  if (info.isError && info.data === undefined)
    return (
      <section>
        <LoadFailed query={info} />
        <button type="button" className={s.secondary} onClick={() => void info.refetch()}>
          {t("common.retry")}
        </button>
      </section>
    );
  if (!info.data?.on) return <NotFound />;
  const n = id === undefined ? null : Number(id);
  if (n !== null && !(Number.isInteger(n) && n > 0)) return <NotFound />;
  return <Chat key={n} info={info.data} id={n} />;
}

function Chat({ info, id }: { info: AgentInfo; id: number | null }) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const location = useLocation();
  const tz = useTimeZone();
  const now = useNow();
  const name = info.name || "Epibot";
  const subject = useMemo(() => subjectOf(location.search), [location.search]);
  const fresh = id === null;
  const [text, setText] = useState("");
  const [sendError, setSendError] = useState<string | null>(null);
  const [toDelete, setToDelete] = useState<Conversation | null>(null);
  const field = useRef<HTMLTextAreaElement>(null);
  const end = useRef<HTMLDivElement>(null);

  const list = useQuery({ queryKey: listKey, queryFn: () => get<Conversation[]>("/conversations") });
  // The screen reads the conversation again every second while a step runs, and stops when it is idle.
  const view = useQuery({
    queryKey: ["conversation", id],
    queryFn: () => get<ConversationView>(`/conversations/${id}`),
    enabled: id !== null,
    refetchInterval: (q) => (q.state.data?.conversation.state === "working" ? 1000 : false),
  });
  const conv = view.data?.conversation;
  const entries = useMemo(() => view.data?.entries ?? [], [view.data]);
  const turns = useMemo(() => turnsOf(entries), [entries]);
  const working = conv?.state === "working";

  // A step that has just ended: the list (titles, order) and the field take it from here. The field
  // takes the keyboard only from where it was left (the page, or the field itself, now disabled), not
  // from a card or a button the person is on.
  const was = useRef(false);
  useEffect(() => {
    if (was.current && !working) {
      void qc.invalidateQueries({ queryKey: listKey });
      const on = document.activeElement;
      if (!on || on === document.body || field.current?.form?.contains(on)) field.current?.focus();
    }
    was.current = working;
  }, [working, qc]);
  useEffect(() => {
    if (fresh) field.current?.focus();
  }, [fresh, id]);
  useEffect(() => {
    end.current?.scrollIntoView?.({ block: "end" });
  }, [entries.length, working]);

  // A message's answer moves to the new conversation only while this chat is still on screen.
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  const send = useMutation({
    mutationFn: async (override?: string) => {
      const content = (override ?? text).trim();
      const page = lastPage();
      const body = { text: content, ...(page ? { page } : {}) };
      if (id === null) return post<Conversation>("/conversations", { ...body, ...subject });
      await post(`/conversations/${id}/messages`, body);
      return null;
    },
    onSuccess: async (created, override) => {
      if (override === undefined) setText("");
      setSendError(null);
      await qc.invalidateQueries({ queryKey: listKey });
      // Not if the person has gone to another conversation while this was on its way.
      if (created) {
        if (alive.current) navigate(`/conversations/${created.id}`, { replace: true });
      } else await qc.invalidateQueries({ queryKey: ["conversation", id] });
    },
    onError: (e) => {
      setSendError(e.message);
      if (e instanceof ApiError && e.code === "conversation_busy") void qc.invalidateQueries({ queryKey: ["conversation", id] });
    },
  });
  const decide = useMutation({
    mutationFn: ({ seq, what }: { seq: number; what: "approve" | "reject" }) => post(`/conversations/${id}/proposals/${seq}/${what}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["conversation", id] }),
    // The card was decided, or expired, since the screen read it: read it again, so it says so.
    onError: (e) => {
      if (e instanceof ApiError && e.status === 409) void qc.invalidateQueries({ queryKey: ["conversation", id] });
    },
  });
  const remove = useMutation({
    mutationFn: (c: Conversation) => del(`/conversations/${c.id}`),
    onSuccess: async (_, c) => {
      setToDelete(null);
      await qc.invalidateQueries({ queryKey: listKey });
      if (c.id === id) navigate("/conversations");
    },
  });

  const submit = (e?: FormEvent) => {
    e?.preventDefault();
    if (canSend(text, working || send.isPending)) send.mutate(undefined);
  };
  const choose = (choice: string) => {
    if (canSend(choice, working || send.isPending)) send.mutate(choice);
  };
  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      submit();
    }
  };

  if (view.error instanceof ApiError && view.error.status === 404) return <NotFound />;

  const groups = groupConversations(list.data ?? [], now, tz);
  const inTalk = id !== null || !!subject.incident || !!subject.host || new URLSearchParams(location.search).has("new");
  const incident = conv ? conv.subject_incident : subject.incident;
  const host = conv ? conv.subject_host : subject.host;
  const tokens = tokensOf(entries);
  const agentName = conv?.agent || name;
  const empty = entries.length === 0 && !working;
  const fmt = new Intl.NumberFormat(i18n.language);

  return (
    <div className={s.page}>
      <EpibotTabs tab="conversations" />
      <div className={s.chat} data-view={inTalk ? "talk" : "list"}>
        <nav className={s.convs} aria-label={t("agent.list")}>
          <Link to="/conversations?new=1" className={`${s.secondary} ${s.new}`}>
            {t("agent.new")}
          </Link>
          {groups.map((g) => (
            <div key={g.key}>
              <h2>{t("agent.group_" + g.key)}</h2>
              <ul>
                {g.items.map((c) => (
                  <li key={c.id} className={s.row}>
                    <NavLink to={`/conversations/${c.id}`} className={s.rowLink} title={c.title}>
                      {c.title}
                    </NavLink>
                    <Menu.Root>
                      <Menu.Trigger className={s.menuButton} aria-label={t("agent.row_menu", { title: c.title })}>
                        <Icon name="more" size={16} />
                      </Menu.Trigger>
                      <Menu.Portal>
                        <Menu.Content className={s.menu} align="end" sideOffset={4}>
                          <Menu.Item className={s.menuItem} onSelect={() => setToDelete(c)}>
                            {t("agent.delete")}
                          </Menu.Item>
                        </Menu.Content>
                      </Menu.Portal>
                    </Menu.Root>
                  </li>
                ))}
              </ul>
            </div>
          ))}
          {groups.length === 0 && !list.isPending && <p className={s.none}>{t("agent.empty_list")}</p>}
        </nav>

        <section className={s.talk} aria-labelledby="agent-title">
          <div className={s.phoneBack}>
            <BackLink to="/conversations" label={t("agent.list")} />
          </div>
          <div className={s.talkHead}>
            <h1 id="agent-title">{conv?.title || t("agent.new")}</h1>
            {(incident || host) && (
              <span className={s.subject}>
                {incident && <Link to={`/incidents/${incident}`}>{t("agent.about_incident", { id: incident })}</Link>}
                {host && <Link to={`/hosts/${encodeURIComponent(host)}`}>{t("agent.about_host", { name: host })}</Link>}
              </span>
            )}
          </div>
          <div className={s.msgs} role="log" aria-label={t("agent.log")} aria-relevant="additions">
            {!fresh && view.isPending && <p role="status">{t("common.loading")}</p>}
            {view.isError && <p className={s.error}>{t("agent.load_error")}</p>}
            {empty && (fresh || !view.isPending) && (
              <Empty inPanel className={s.empty}>
                {t("agent.empty_talk", { name: agentName })}
              </Empty>
            )}
            <Turns
              turns={turns}
              name={agentName}
              canRun={!!info.can_run}
              onDecide={(seq, what) => decide.mutate({ seq, what })}
              deciding={{ seq: decide.variables?.seq ?? null, pending: decide.isPending, error: decide.error ? decide.error.message : null }}
              onChoose={choose}
              busy={working || send.isPending}
            />
            {working && (
              <p className={s.doing} role="status">
                {(() => {
                  const d = doingText(view.data?.doing);
                  return t(d.key, d.values);
                })()}
              </p>
            )}
            <div ref={end} />
          </div>
          <form className={s.compose} onSubmit={submit}>
            {empty && (info.suggestions?.length ?? 0) > 0 && (
              <div className={s.sugg} role="group" aria-label={t("agent.suggestions")}>
                {info.suggestions?.map((q) => (
                  <button
                    key={q}
                    type="button"
                    className={`${s.quiet} ${s.suggest}`}
                    onClick={() => {
                      setText(q);
                      field.current?.focus();
                    }}
                  >
                    {q}
                  </button>
                ))}
              </div>
            )}
            <div className={s.box}>
              <textarea
                ref={field}
                value={text}
                rows={Math.min(6, Math.max(1, text.split("\n").length))}
                placeholder={t("agent.placeholder")}
                aria-label={t("agent.ask_field", { name: agentName })}
                disabled={working || send.isPending}
                maxLength={4000}
                onChange={(e) => setText(e.target.value)}
                onKeyDown={onKey}
              />
              <button type="submit" className={s.primary} disabled={!canSend(text, working || send.isPending)} aria-busy={send.isPending}>
                {t("agent.ask")}
              </button>
            </div>
            {sendError && (
              <p className={s.error} role="alert">
                {sendError}
              </p>
            )}
            <p className={s.foot}>
              {tokens > 0 && `${t("agent.tokens", { count: tokens, n: fmt.format(tokens) })}. `}
              {t("agent.limit_set", { where: `${t("nav.settings")} › ${t("settings.area.ai.title")}` })}{" "}
              {(() => {
                const m = mayText(info);
                return t(m.key, { ...m.values, name: agentName });
              })()}
            </p>
          </form>
        </section>
      </div>
      <Confirm
        open={toDelete !== null}
        title={t("agent.delete_title", { title: toDelete?.title ?? "" })}
        consequences={[t("agent.delete_gone"), t("agent.delete_audit")]}
        action={t("agent.delete")}
        danger
        busy={remove.isPending}
        error={remove.error ? remove.error.message : null}
        onConfirm={() => toDelete && remove.mutate(toDelete)}
        onCancel={() => {
          remove.reset();
          setToDelete(null);
        }}
      />
    </div>
  );
}

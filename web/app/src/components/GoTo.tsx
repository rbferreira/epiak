// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Dialog from "@radix-ui/react-dialog";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { useAgent } from "../api/agent";
import { href, type Overview } from "../routes/overview-data";
import g from "./Glide.module.css";
import { aliasOf, goToItems, matches, screensInPlaces, settingPath, type GoToItem } from "./goto-data";
import { Icon } from "./Icon";
import { places, placeText, shownPlaces } from "./places";
import { sections } from "../routes/settings/sections";
import { CHORD_MS, chordStep, goKeys, isTyping, shortcutRows } from "./shortcuts";
import { useGlide } from "./useGlide";
import s from "./GoTo.module.css";

// Items listed at most, so the list stays fast at 500 hosts.
const MAX = 12;

// useGoToShortcut opens the go-to list with Ctrl K (Cmd K) anywhere, or "/" outside a text field.
export function useGoToShortcut(open: () => void): void {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const typing = e.target instanceof HTMLElement && e.target.closest("input, textarea, select, [contenteditable]");
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        open();
      } else if (e.key === "/" && !typing && !e.ctrlKey && !e.metaKey && !e.altKey) {
        e.preventDefault();
        open();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open]);
}

// useGoKeys is spec 083's "G" and then a key: it goes to the place of that key, unless the person is
// typing, a dialog or a menu is open, or a modifier is held.
export function useGoKeys(go: (to: string) => void): void {
  useEffect(() => {
    const keys = goKeys(places);
    let pendingAt: number | null = null;
    const onKey = (e: KeyboardEvent) => {
      const blocked = document.querySelector('[role="dialog"], [role="alertdialog"], [role="menu"]') !== null;
      const r = chordStep(pendingAt, e, e.timeStamp, { typing: isTyping(e.target), blocked }, keys);
      pendingAt = r.pendingAt;
      if (r.consume) e.preventDefault();
      if (r.to) go(r.to);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [go]);
}

// GoTo is the search of the top bar (spec 007, FR-009): it goes somewhere, a host, a check, an open
// incident or a screen, and never filters the screen behind it.
export function GoTo({
  open,
  onOpenChange,
  overview,
  admin,
  operator,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  overview: Overview | undefined;
  admin: boolean;
  operator: boolean;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const agent = useAgent().data;
  const agentName = agent?.on ? agent.name || "Epibot" : undefined;
  const [text, setText] = useState("");
  const [at, setAt] = useState(0);
  const [keyboard, setKeyboard] = useState(false);
  // The chosen line's highlight glides to the next one, by the arrows or the mouse (DESIGN.md §10).
  const glide = useGlide<HTMLUListElement>({ items: '[role="option"]', current: '[aria-selected="true"]' });

  const all = useMemo(() => {
    const screens: { name: string; to: string; detail?: string; words?: string; quiet?: boolean }[] = shownPlaces(admin, agentName).map((p) => ({ name: placeText(p, p.title, t), to: p.to, detail: aliasOf(placeText(p, p.title, t), placeText(p, p.label, t)) }));
    screens.push({ name: t("nav.explore"), to: "/explore" });
    // What lives inside a place: found by its own name, with the place it is in.
    for (const x of screensInPlaces(admin)) screens.push({ name: t(x.title), to: x.to, detail: t(x.place), words: t(`goto.words.${x.key}`), quiet: true });
    // Every screen of Settings, as the index lists it, found by its name or by a few more words.
    const settings = sections
      .filter((x) => (!x.admin || admin) && (!x.operator || operator))
      .map((x) => ({
        name: t(`settings.area.${x.key}.title`),
        to: x.to,
        words: t(`goto.words.${x.key}`),
        detail: settingPath(t("nav.settings"), x.group ? t(`settings.group.${x.group}`) : undefined),
      }));
    return goToItems(overview, screens, href, settings);
  }, [overview, admin, operator, t, agentName]);
  const found = useMemo(() => matches(all, text).slice(0, MAX), [all, text]);

  useEffect(() => {
    if (!open) {
      setText("");
      setAt(0);
      setKeyboard(false);
    }
  }, [open]);

  const go = (item: GoToItem | undefined) => {
    if (!item) return;
    onOpenChange(false);
    navigate(item.to);
  };

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay data-motion="fade" className={s.overlay} />
        <Dialog.Content className={s.box} aria-describedby={undefined}>
          <Dialog.Title className="visually-hidden">{t("goto.title")}</Dialog.Title>
          <div className={s.field}>
            <Icon name="search" size={16} />
            <input
              autoFocus
              type="search"
              role="combobox"
              aria-autocomplete="list"
              aria-expanded={!keyboard && found.length > 0}
              aria-controls={!keyboard && found.length > 0 ? "goto-list" : undefined}
              aria-activedescendant={!keyboard && found[at] ? `goto-${at}` : undefined}
              aria-label={t("goto.title")}
              placeholder={t("goto.placeholder")}
              value={text}
              onChange={(e) => {
                setText(e.target.value);
                setAt(0);
                setKeyboard(false); // typing is a search again
              }}
              onKeyDown={(e) => {
                if (keyboard) return; // the shortcut list is on show: no result is there to move to or open
                if (e.key === "ArrowDown") {
                  e.preventDefault();
                  setAt((i) => Math.min(i + 1, found.length - 1));
                } else if (e.key === "ArrowUp") {
                  e.preventDefault();
                  setAt((i) => Math.max(i - 1, 0));
                } else if (e.key === "Enter") {
                  e.preventDefault();
                  go(found[at]);
                }
              }}
            />
            <kbd className={s.esc}>{t("goto.esc")}</kbd>
          </div>
          {/* What the typing found, said without moving the focus off the field. */}
          <span className="visually-hidden" role="status">
            {keyboard || text.trim() === "" ? "" : found.length === 0 ? t("goto.none") : t("goto.found", { count: found.length })}
          </span>
          {keyboard ? (
            <Keyboard />
          ) : found.length === 0 ? (
            <p className={s.none}>{t("goto.none")}</p>
          ) : (
            <ul id="goto-list" role="listbox" className={s.list} ref={glide.box} aria-label={t("goto.title")}>
              <li ref={glide.mark} className={`${g.follow} ${s.optionMark}`} role="presentation" aria-hidden="true" />
              {found.map((item, i) => (
                <li
                  key={item.kind + item.to}
                  id={`goto-${i}`}
                  role="option"
                  aria-selected={i === at}
                  className={s.option}
                  onMouseEnter={() => setAt(i)}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    go(item);
                  }}
                >
                  <span className={s.kind}>{t("goto.kind." + item.kind)}</span>
                  <span className={s.name}>{item.name}</span>
                  {item.detail && <span className={s.detail}>{item.detail}</span>}
                </li>
              ))}
            </ul>
          )}
          <div className={s.foot}>
            <button type="button" className={s.keys} aria-expanded={keyboard} onClick={() => setKeyboard(!keyboard)}>
              {keyboard ? t("goto.back") : t("goto.keyboard")}
            </button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

// Keyboard is the list of the shortcuts, reached from the go-to's foot (spec 083).
function Keyboard() {
  const { t, i18n } = useTranslation();
  return (
    <div className={s.shortcutsBox}>
    <dl className={s.shortcuts} aria-label={t("goto.keyboard")}>
      {shortcutRows(places).map((r) => (
        <div key={r.keys.join("+") + r.label}>
          <dt>
            {r.keys.map((k, i) => (
              <span key={k}>
                {i > 0 && <span className={s.then}>{r.then ? t("goto.then") : "+"}</span>}
                <kbd className={s.esc}>{k}</kbd>
              </span>
            ))}
          </dt>
          <dd>
            {t(r.label)}
            {r.alias && aliasOf(t(r.label), t(r.alias)) && <span className={s.alias}> · {t(r.alias)}</span>}
          </dd>
        </div>
      ))}
    </dl>
    <p className={s.chordHint}>{t("goto.chord_hint", { seconds: new Intl.NumberFormat(i18n.language).format(CHORD_MS / 1000) })}</p>
    </div>
  );
}

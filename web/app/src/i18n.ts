// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Languages of the UI (Principle IX, research R12). Only the active catalog is loaded.
import i18next from "i18next";
import { initReactI18next } from "react-i18next";

export const languages = ["en", "pt-BR"] as const;
export type Language = (typeof languages)[number];

const catalogs = import.meta.glob<{ default: Record<string, string> }>("./locales/*.json");

// pickLanguage chooses the user's language when they have one, else the browser's if it is one of
// ours, else English (FR-031).
export function pickLanguage(preferred: string | undefined, browser: readonly string[]): Language {
  for (const want of [preferred, ...browser]) {
    if (!want) continue;
    const exact = languages.find((l) => l.toLowerCase() === want.toLowerCase());
    if (exact) return exact;
    const prefix = languages.find((l) => l.split("-")[0] === want.toLowerCase().split("-")[0]);
    if (prefix) return prefix;
  }
  return "en";
}

export async function setLanguage(lang: Language): Promise<void> {
  if (!i18next.hasResourceBundle(lang, "translation")) {
    const load = catalogs[`./locales/${lang}.json`];
    if (load) i18next.addResourceBundle(lang, "translation", (await load()).default);
  }
  await i18next.changeLanguage(lang);
  document.documentElement.lang = lang;
}

export async function initI18n(lang: Language): Promise<void> {
  await i18next.use(initReactI18next).init({
    lng: lang,
    fallbackLng: false,
    resources: {},
    keySeparator: false,
    nsSeparator: false,
    interpolation: { escapeValue: false }, // React escapes
    returnNull: false,
  });
  await setLanguage(lang);
}

export default i18next;

import { useSyncExternalStore } from "react";

export const supportedLanguages = ["fr", "en"] as const;
export type Language = (typeof supportedLanguages)[number];
export const languageStorageKey = "openbastion.user-portal.language.v1";
const listeners = new Set<() => void>();

export function isLanguage(value: unknown): value is Language {
  return value === "fr" || value === "en";
}

export function readLanguage(storage?: Pick<Storage, "getItem">): Language {
  try {
    const target = storage ?? (typeof window !== "undefined" ? window.localStorage : undefined);
    const stored = target?.getItem(languageStorageKey);
    return isLanguage(stored) ? stored : "fr";
  } catch {
    return "fr";
  }
}

let language: Language = readLanguage();
function applyDocumentLanguage(value: Language) {
  if (typeof document !== "undefined") document.documentElement.lang = value;
}
applyDocumentLanguage(language);

export function currentLanguage(): Language {
  return language;
}

export function localeCode(): "fr-FR" | "en-GB" {
  return language === "en" ? "en-GB" : "fr-FR";
}

export function changeLanguage(next: Language, storage?: Pick<Storage, "setItem">): void {
  if (!isLanguage(next)) return;
  language = next;
  applyDocumentLanguage(next);
  try {
    const target = storage ?? (typeof window !== "undefined" ? window.localStorage : undefined);
    target?.setItem(languageStorageKey, next);
  } catch {
    // Language remains usable for this page even when browser storage is unavailable.
  }
  listeners.forEach((listener) => listener());
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useLanguage(): Language {
  return useSyncExternalStore(subscribe, currentLanguage, () => "fr");
}

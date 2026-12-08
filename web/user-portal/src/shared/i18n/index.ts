import fr from "./locales/fr";
import { en, dynamic } from "./locales/en";
import { currentLanguage } from "./language";

// English UI strings are keyed by their French source phrase. Keeping the source catalogue as the
// typed reference makes untranslated additions visible to the parity test instead of silently
// falling back to French in English mode.

function translated(value: string): string {
  return en[value] ?? value;
}

function wrap<T>(value: T, path = ""): T {
  if (Array.isArray(value)) {
    return new Proxy(value, {
      get(target, key, receiver) {
        if (key === "map") return (callback: (item: unknown, index: number, array: unknown[]) => unknown) => target.map((item, index) => callback(wrap(item, `${path}.${index}`), index, receiver as unknown[]));
        if (key === "join") return (separator?: string) => target.map((item) => typeof item === "string" && currentLanguage() === "en" ? translated(item) : item).join(separator);
        if (key === Symbol.iterator) return function* () { for (const [index, item] of target.entries()) yield wrap(item, `${path}.${index}`); };
        return Reflect.get(target, key, receiver);
      },
    }) as T;
  }
  if (value && typeof value === "object") {
    return new Proxy(value as object, {
      get(target, key, receiver) {
        const nextPath = path ? `${path}.${String(key)}` : String(key);
        return wrap(Reflect.get(target, key, receiver), nextPath);
      },
    }) as T;
  }
  if (typeof value === "string") return (currentLanguage() === "en" ? translated(value) : value) as T;
  if (typeof value === "function") return ((...args: unknown[]) => {
    const result = (value as (...values: unknown[]) => unknown)(...args);
    return currentLanguage() === "en" ? dynamic[path]?.(args, result) ?? (typeof result === "string" ? translated(result) : result) : result;
  }) as T;
  return value;
}

export const text = wrap(fr);

// Used by the locale parity test: every static French phrase must have an English counterpart.
export function missingEnglishTranslations(): string[] {
  const missing = new Set<string>();
  const visit = (value: unknown) => {
    if (typeof value === "string") { if (!en[value] && value !== "OpenBastion") missing.add(value); return; }
    if (Array.isArray(value)) { value.forEach(visit); return; }
    if (value && typeof value === "object") Object.values(value).forEach(visit);
  };
  visit(fr);
  return [...missing].sort();
}

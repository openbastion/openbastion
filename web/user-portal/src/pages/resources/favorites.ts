import { useCallback, useEffect, useMemo, useRef, useState } from "react";

const VERSION = 1;
const PREFIX = `openbastion.portal.favorites.v${VERSION}:`;
const memory = new Map<string, string[]>();

export type FavoriteState = { ids: ReadonlySet<string>; persistent: boolean; toggle: (id: string) => void; reconcile: (catalogueIds: ReadonlySet<string>, complete: boolean) => void };

function keyFor(subject: string): string {
  return `${PREFIX}${encodeURIComponent(subject)}`;
}

function read(subject: string): string[] {
  const key = keyFor(subject);
  try {
    const raw = window.localStorage.getItem(key);
    if (raw === null) return memory.get(key) ?? [];
    const value: unknown = JSON.parse(raw);
    if (!Array.isArray(value) || value.length > 500 || value.some((v) => typeof v !== "string" || v.length === 0 || v.length > 256)) return [];
    return [...new Set(value)];
  } catch {
    return memory.get(key) ?? [];
  }
}

export function useFavorites(subject: string): FavoriteState {
  const key = useMemo(() => keyFor(subject), [subject]);
  const [ids, setIds] = useState<Set<string>>(() => new Set(read(subject)));
  const idsRef = useRef(ids);
  const [persistent, setPersistent] = useState(true);

  useEffect(() => {
    const initial = new Set(read(subject));
    idsRef.current = initial;
    setIds(initial);
    try {
      const probe = `${key}.probe`;
      window.localStorage.setItem(probe, "1");
      window.localStorage.removeItem(probe);
      setPersistent(true);
    } catch {
      setPersistent(false);
    }
  }, [key, subject]);

  const commit = useCallback((next: Set<string>) => {
    idsRef.current = next;
    setIds(next);
    const values = [...next].sort();
    memory.set(key, values);
    try {
      window.localStorage.setItem(key, JSON.stringify(values));
      setPersistent(true);
    } catch {
      setPersistent(false);
    }
  }, [key]);

  const toggle = useCallback((id: string) => {
    if (!id || id.length > 256) return;
    const next = new Set(idsRef.current);
    if (next.has(id)) next.delete(id);
    else if (next.size < 500) next.add(id);
    commit(next);
  }, [commit]);

  const reconcile = useCallback((catalogueIds: ReadonlySet<string>, complete: boolean) => {
    if (!complete) return;
    const current = idsRef.current;
    const next = new Set([...current].filter((id) => catalogueIds.has(id)));
    if (next.size !== current.size) commit(next);
  }, [commit]);

  return { ids, persistent, toggle, reconcile };
}

export function reconcileFavorites(ids: ReadonlySet<string>, catalogueIds: ReadonlySet<string>, complete: boolean): Set<string> {
  return complete ? new Set([...ids].filter((id) => catalogueIds.has(id))) : new Set(ids);
}

import { useEffect, useState } from "react";
import { useSignedIn } from "../../shared/session";

type DirectoryUsersResponse = { users?: unknown };
type ResolvedNames = { key: string; names: Record<string, string> };

// Resolve only the IDs currently rendered by a session page/drawer. The key binds the result to
// that exact page and refresh generation, so a failed lookup never leaves an older name visible.
export function useDirectoryDisplayNames(requestedIDs: string[], refreshKey: number | string = 0): (id: string) => string {
  const { api } = useSignedIn();
  const ids = [...new Set(requestedIDs.filter((id) => typeof id === "string" && id.length > 0))].slice(0, 50);
  const idsKey = JSON.stringify(ids);
  const key = `${idsKey}:${refreshKey}`;
  const [resolved, setResolved] = useState<ResolvedNames>({ key: "", names: {} });

  useEffect(() => {
    let current = true;
    setResolved({ key, names: {} });
    if (ids.length === 0) return () => { current = false; };

    const params = new URLSearchParams();
    for (const id of ids) params.append("ids", id);
    api.request<DirectoryUsersResponse>("GET", `/directory/users?${params.toString()}`)
      .then((response) => {
        if (!current) return;
        if (!response || !Array.isArray(response.users)) {
          setResolved({ key, names: {} });
          return;
        }
        const requested = new Set(ids);
        const names: Record<string, string> = {};
        for (const entry of response.users) {
          if (!entry || typeof entry !== "object") continue;
          const user = entry as { id?: unknown; displayName?: unknown };
          if (typeof user.id !== "string" || !requested.has(user.id) || typeof user.displayName !== "string") continue;
          const name = user.displayName.trim();
          if (!name || name.length > 1024 || /[\u0000-\u001f\u007f]/.test(name) || names[user.id]) continue;
          names[user.id] = name;
        }
        setResolved({ key, names });
      })
      .catch(() => {
        if (current) setResolved({ key, names: {} });
      });

    return () => { current = false; };
  }, [api, key]);

  return (id: string) => resolved.key === key ? resolved.names[id] ?? id : id;
}

import { useEffect, useState } from "react";
import { Api } from "../../shared/api";

// A directory of the organisation (ADR-0061), named by its id (ADR-0076): never its URL nor its base.
export type Directory = { id: string; label: string };

// The directories GET /auth/ldap lists, as the Admin UI reads them. Unknown — the route refused,
// or an answer outside the contract — leaves the local account alone, as before.
export function useDirectories(api: Api): Directory[] {
  const [directories, setDirectories] = useState<Directory[]>([]);
  useEffect(() => {
    let live = true;
    api
      .request<{ enabled?: unknown; directories?: unknown }>("GET", "/auth/ldap")
      .then((r) => {
        if (!live || r?.enabled !== true) return;
        // An older Gateway says enabled without the list: its one directory, of id "".
        if (!Array.isArray(r.directories)) return setDirectories([{ id: "", label: "" }]);
        setDirectories(r.directories.filter((d): d is Directory => typeof d?.id === "string" && typeof d?.label === "string"));
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [api]);
  return directories;
}

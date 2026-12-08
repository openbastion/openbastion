import { useCallback, useEffect, useRef, useState } from "react";
import type { Api } from "../../shared/api";
import { loadCatalogue, type Catalogue } from "./catalogue";

const loading: Catalogue = { status: "loading" };

// useCatalogue reads the catalogue once per sign-in and on demand. What it holds is tied to the
// token it was read with: under another token — or none — it is "loading", from the very first
// render, so nothing of one user is ever rendered for the next (ADR-0075 § 6). A newer read and a
// sign-out cancel the read in flight, and an answer that arrives anyway is dropped (§ 8).
export function useCatalogue(api: Api, token: string | null): { catalogue: Catalogue; reload: () => void } {
  const [held, setHeld] = useState<{ token: string | null; catalogue: Catalogue }>({ token: null, catalogue: loading });
  const inFlight = useRef<AbortController | null>(null);

  const reload = useCallback(() => {
    inFlight.current?.abort();
    if (!token) return;
    const ctl = new AbortController();
    inFlight.current = ctl;
    setHeld({ token, catalogue: loading });
    void loadCatalogue(api, token, ctl.signal).then((catalogue) => {
      if (!ctl.signal.aborted) setHeld({ token, catalogue });
    });
  }, [api, token]);

  useEffect(() => {
    reload();
    return () => inFlight.current?.abort();
  }, [reload]);

  return { catalogue: held.token === token && token ? held.catalogue : loading, reload };
}

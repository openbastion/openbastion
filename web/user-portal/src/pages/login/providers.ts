import { useEffect, useState } from "react";
import { Api } from "../../shared/api";

// A federated provider (OIDC, ADR-0035; SAML, ADR-0243), named by its id (ADR-0076): never its issuer.
export type Protocol = "oidc" | "saml";
export type Provider = { id: string; label: string };

// The providers GET /auth/oidc or /auth/saml offers to the portal (ADR-0169): those whose `applications` name
// user-portal, that is those with a portal return URL. An entry without the field — an older
// server — or any answer outside the contract offers nothing: fail-closed, the local account and
// the directories stay.
export function useProviders(api: Api, protocol: Protocol): Provider[] {
  const [providers, setProviders] = useState<Provider[]>([]);
  useEffect(() => {
    let live = true;
    api
      .request<{ enabled?: unknown; providers?: unknown }>("GET", `/auth/${protocol}`)
      .then((r) => {
        if (!live || r?.enabled !== true || !Array.isArray(r.providers)) return;
        setProviders(
          r.providers
            .filter((p) => typeof p?.id === "string" && typeof p?.label === "string" && Array.isArray(p?.applications) && p.applications.includes("user-portal"))
            .map((p) => ({ id: p.id, label: p.label })),
        );
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [api, protocol]);
  return providers;
}

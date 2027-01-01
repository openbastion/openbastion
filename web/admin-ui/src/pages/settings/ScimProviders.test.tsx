import { describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { SignedInContext } from "../../shared/session";
import { CapabilitiesContext, capabilitiesFrom, type CapabilityStatus } from "../../shared/capabilities";
import { fakeApi } from "../../test-helpers";
import { ScimProviders } from "./ScimProviders";
import { readScimProviders, scimState, secretEndsSoon, type ScimProvider } from "./scimStatus";

const day = 24 * 60 * 60 * 1000;
const inDays = (n: number) => new Date(Date.now() + n * day).toISOString();
const entra: ScimProvider = { id: "corp", label: "Entra corp", source: "oidc", requireProvisioned: true, lastRequestAt: "2026-12-30T10:00:00Z", activePersons: 41, inactivePersons: 7, groups: 5, secretExpiresAt: inDays(200) };
const okta: ScimProvider = { id: "partner", label: "", source: "saml", requireProvisioned: false, activePersons: 0, inactivePersons: 0, groups: 0 };

function show(answer: { status?: number; body?: unknown }, granted = true, status: CapabilityStatus = "ready") {
  const routes = { "GET /directory/scim": answer };
  const { api, calls } = fakeApi(routes);
  render(
    <SignedInContext.Provider value={{ api, who: null, signOut: () => {} }}>
      <CapabilitiesContext.Provider value={capabilitiesFrom(status, { "users.read": granted })}><ScimProviders /></CapabilitiesContext.Provider>
    </SignedInContext.Provider>,
  );
  return { calls, routes };
}

describe("where SCIM stands (ADR-0244)", () => {
  it("says of each provider when it last called and what it announces", async () => {
    show({ body: { providers: [entra, okta] } });
    const first = within(await screen.findByRole("group", { name: "Entra corp" }));
    expect(first.getByText("REÇOIT")).toBeTruthy();
    expect(first.getByText("41")).toBeTruthy();
    expect(first.getByText("7")).toBeTruthy();
    expect(first.getByText("refusée")).toBeTruthy();
    expect(screen.getAllByText((_, e) => e?.tagName === "TIME" && e.getAttribute("datetime") === entra.lastRequestAt)).toHaveLength(1);
    expect(first.queryByRole("alert")).toBeNull();
    const second = within(screen.getByRole("group", { name: "partner" }));
    expect(second.getByText("SANS SECRET")).toBeTruthy();
    expect(second.getByText("aucune")).toBeTruthy();
    expect(second.getByText("peut se connecter")).toBeTruthy();
  });

  it("puts first what stops a departure", () => {
    const held = { ...entra, heldSince: "2026-12-30T09:00:00Z" };
    expect(scimState(held)).toBe("held");
    expect(scimState({ ...held, heldSince: undefined, secretExpiresAt: undefined })).toBe("noSecret");
    expect(scimState({ ...entra, lastRequestAt: undefined })).toBe("never");
    expect(scimState(entra)).toBe("receiving");
    const silent = { ...entra, silentReason: "no_request" as const, silentSince: entra.lastRequestAt };
    expect(scimState(silent)).toBe("silent");
    expect(scimState({ ...silent, lastRequestAt: undefined })).toBe("silent");
    expect(scimState({ ...silent, heldSince: held.heldSince })).toBe("held");
    expect(scimState({ ...silent, silentReason: "no_secret", secretExpiresAt: undefined })).toBe("noSecret");
    expect(secretEndsSoon({ ...entra, secretExpiresAt: inDays(29) }, Date.now())).toBe(true);
    expect(secretEndsSoon({ ...entra, secretExpiresAt: inDays(31) }, Date.now())).toBe(false);
    expect(secretEndsSoon(okta, Date.now())).toBe(false);
  });

  it("gives the command that lets held departures through, and warns of a secret about to end", async () => {
    show({ body: { providers: [{ ...entra, heldSince: "2026-12-30T09:00:00Z", secretExpiresAt: inDays(3) }] } });
    expect(await screen.findByText("openbastion-cli scim confirm-departures -provider corp")).toBeTruthy();
    expect(screen.getByText("EN ATTENTE")).toBeTruthy();
    expect(screen.getByText(/Le dernier secret finit le/)).toBeTruthy();
  });

  it("no longer says that a silent provider is heard, and says what to do (ADR-0252)", async () => {
    show({ body: { providers: [{ ...entra, silentReason: "no_request", silentSince: entra.lastRequestAt }, { ...entra, id: "b", label: "B", silentReason: "secret_refused" }] } });
    const first = within(await screen.findByRole("group", { name: "Entra corp" }));
    expect(first.getByText("SILENCIEUX")).toBeTruthy();
    expect(first.queryByText("REÇOIT")).toBeNull();
    expect(first.getByText(/désactivez chez lui une personne d’essai/)).toBeTruthy();
    expect(within(screen.getByRole("group", { name: "B" })).getByText(/Un secret révoqué ou fini sert encore/)).toBeTruthy();
  });

  it("asks nothing without the right, nor before the rights are known", async () => {
    const without = show({ body: { providers: [entra] } }, false);
    expect(screen.getByText("Cet état demande le droit de lire les utilisateurs.")).toBeTruthy();
    expect(without.calls).toHaveLength(0);
    cleanup();
    const loading = show({ body: { providers: [entra] } }, true, "loading");
    expect(screen.queryByText("Cet état demande le droit de lire les utilisateurs.")).toBeNull();
    expect(loading.calls).toHaveLength(0);
  });

  it("says that none declares it, and that the state could not be read", async () => {
    show({ body: { providers: [] } });
    expect(await screen.findByText(/Aucun fournisseur ne déclare SCIM/)).toBeTruthy();
    cleanup();
    const { routes } = show({ status: 503, body: "users unavailable" });
    expect(await screen.findByText(/L’état SCIM n’a pas pu être lu/)).toBeTruthy();
    routes["GET /directory/scim"] = { body: { providers: [entra] } };
    fireEvent.click(screen.getByRole("button", { name: "Réessayer" }));
    expect(await screen.findByRole("group", { name: "Entra corp" })).toBeTruthy();
    expect(screen.queryByText(/L’état SCIM n’a pas pu être lu/)).toBeNull();
  });

  it("refuses an answer of another shape whole", async () => {
    show({ body: { providers: [entra, { ...okta, groups: -1 }] } });
    expect(await screen.findByText(/L’état SCIM n’a pas pu être lu/)).toBeTruthy();
    expect(screen.queryByRole("group")).toBeNull();
    expect(readScimProviders({ providers: [entra, okta] })).toHaveLength(2);
    for (const wrong of [undefined, null, {}, { providers: {} }, ...[{ id: "" }, { source: "ldap" }, { groups: -1 }, { activePersons: "4" }, { requireProvisioned: undefined }, { lastRequestAt: "yesterday" }, { heldSince: null }, { silentReason: "gone" }, { silentSince: 3 }].map((w) => ({ providers: [okta, { ...entra, ...w }] }))]) {
      expect(readScimProviders(wrong), JSON.stringify(wrong)).toBeUndefined();
    }
  });
});

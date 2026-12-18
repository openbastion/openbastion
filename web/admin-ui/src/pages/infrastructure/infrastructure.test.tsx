import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { Infrastructure } from "./Infrastructure";
import { SignedInContext } from "../../shared/session";
import { fakeApi, fakeToken } from "../../test-helpers";

function renderInfrastructure(routes: Parameters<typeof fakeApi>[0]) {
  const { api, calls } = fakeApi(routes);
  api.setToken(fakeToken("operator", ["platform-admin"]));
  const who = { sub: "user-1", username: "operator", roles: ["platform-admin"], exp: 9999999999 };
  render(<SignedInContext.Provider value={{ api, who, signOut: () => api.setToken(null) }}><Infrastructure /></SignedInContext.Provider>);
  return calls;
}

describe("Infrastructure — référence openbastion-infrastructure.svg", () => {
  it("shows the Vault's own resource count and leaves the figures no public route produces empty", async () => {
    renderInfrastructure({
      "GET /vault/accounts": { body: { page: 1, pageSize: 1, totalItems: 128, items: [] } },
    });
    expect((await screen.findByRole("group", { name: "Indicateurs d’infrastructure" })).getAttribute("data-slot")).toBe("reference-metrics");
    expect(await screen.findByText("128")).toBeTruthy();
    expect(screen.getByText("Comptes privilégiés du Password Vault")).toBeTruthy();
    expect(screen.getByText("Aucun contrat public de connecteurs")).toBeTruthy();
    expect(screen.getByText("Aucun contrat public de déploiement")).toBeTruthy();
    expect(screen.getByText("Aucune mesure publique sur 30 jours")).toBeTruthy();
    expect(screen.getByText("Topologie des accès")).toBeTruthy();
    expect(screen.getByText(/aucune répartition par plateforme/)).toBeTruthy();
    expect(screen.getByText("Santé du cluster")).toBeTruthy();
  });

  it("keeps the connector table's shape and says why it stays empty", async () => {
    const calls = renderInfrastructure({
      "GET /vault/accounts": { body: { page: 1, pageSize: 1, totalItems: 0, items: [] } },
    });
    expect(await screen.findByText("Aucun connecteur exposé par l’API publique")).toBeTruthy();
    for (const column of ["CONNECTEUR", "TYPE", "RESSOURCES", "DERNIÈRE SYNC.", "ÉTAT"]) {
      expect(screen.getByRole("columnheader", { name: column })).toBeTruthy();
    }
    expect(screen.queryByText("Configurer")).toBeNull();
    expect(calls.map((call) => call.path)).toEqual(["/vault/accounts?page=1&pageSize=1"]);
  });

  it("composes the connectors card, the latency fact and the bastion over the classes they replace (ADR-0167, family 32)", async () => {
    renderInfrastructure({ "GET /vault/accounts": { body: { page: 1, pageSize: 1, totalItems: 0, items: [] } } });
    await screen.findByText("Aucun connecteur exposé par l’API publique");
    const classes = (el: Element | null) => el?.getAttribute("class")?.split(" ") ?? [];
    // `.infrastructure-connectors { padding-inline: 0 }` won over the card's padding by the order: `cn` keeps the
    // card's top and bottom and drops its sides.
    const connectors = classes(screen.getByRole("region", { name: "Connecteurs & services" }));
    expect(connectors).toContain("[padding:1.35rem_0_0]");
    expect(connectors).not.toContain("[padding:1.35rem_var(--ob-reference-card-padding-x)_0]");
    // `.cluster-health-latency`'s margin won over the facts list's.
    const latency = classes(document.querySelector("dl"));
    expect(latency).toContain("[margin:1.25rem_0_0.5rem]");
    expect(latency).not.toContain("[margin:0.9rem_0_1.2rem]");
    // `.topology-node--bastion` won over `.topology-node` by the order.
    const bastion = classes(screen.getByText("OpenBastion").parentElement);
    for (const replaced of ["bg-surface-muted", "border-edge", "[&_strong]:text-fg", "[&_small]:text-fg-secondary"]) expect(bastion).not.toContain(replaced);
    for (const kept of ["bg-[var(--ob-color-chrome-card)]", "[&_strong]:text-chrome-fg", "[&_small]:text-chrome-accent"]) expect(bastion).toContain(kept);
  });

  it("shows an API refusal instead of a confident empty state", async () => {
    renderInfrastructure({ "GET /vault/accounts": { status: 403, body: "forbidden" } });
    expect(await screen.findByRole("alert")).toHaveProperty("textContent", expect.stringContaining("403 — forbidden"));
    expect(screen.getByText("Aucun connecteur exposé par l’API publique")).toBeTruthy();
  });
});

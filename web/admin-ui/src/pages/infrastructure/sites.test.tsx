import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Infrastructure } from "./Infrastructure";
import { OnboardAccount } from "../accounts/OnboardAccount";
import { AccountTable, type AccountActions } from "../accounts/AccountTable";
import { Account, RemoteAgent, RemoteSite } from "../../shared/api";
import { CapabilitiesContext, capabilitiesFrom } from "../../shared/capabilities";
import { SignedInContext } from "../../shared/session";
import { fakeApi, fakeToken } from "../../test-helpers";

const agent = (over: Partial<RemoteAgent>): RemoteAgent => ({ id: "agt_1", site: "paris", name: "one", status: "connected", createdBy: "u", createdAt: "2027-01-01T00:00:00Z", presence: [], ...over });
const site = (over: Partial<RemoteSite>): RemoteSite => ({ name: "paris", description: "", createdBy: "u", createdAt: "2027-01-01T00:00:00Z", agents: [], ...over });
const given = { agent: agent({ name: "two", status: "pending" }), enrollment: { server: "agents.example:8443", trustDomain: "openbastion", authority: "PEM", token: "oba_once", expiresAt: "2027-01-01T00:10:00Z" } };

function show(routes: Parameters<typeof fakeApi>[0], granted: Record<string, boolean> = { "sites.read": true, "sites.manage": true }, element = <Infrastructure view="sites" />) {
  const { api, calls } = fakeApi(routes);
  api.setToken(fakeToken("operator", []));
  const who = { sub: "u", username: "operator", roles: [], exp: 9999999999 };
  render(
    <SignedInContext.Provider value={{ api, who, signOut: () => undefined }}>
      <CapabilitiesContext.Provider value={capabilitiesFrom("ready", granted)}>{element}</CapabilitiesContext.Provider>
    </SignedInContext.Provider>,
  );
  return calls;
}

describe("Sites isolés (ADR-0250)", () => {
  it("says of each site whether it can be reached, and of each agent what it holds", async () => {
    show({
      "GET /sites": { body: { items: [
        site({ agents: [agent({ presence: [
          { instance: "a", waitingLinks: 4, tunnels: 2, version: "v1", arch: "linux/amd64", since: "" },
          { instance: "b", waitingLinks: 3, tunnels: 1, version: "v1", arch: "linux/amd64", since: "" }] }),
        agent({ id: "agt_0", name: "old", status: "revoked", revokedBy: "root", revokedAt: "2027-01-01T00:00:00Z" })] }),
        site({ name: "rome", unreachableSince: "2027-01-01T00:00:00Z", agents: [agent({ id: "agt_2", site: "rome", status: "disconnected" })] }),
        site({ name: "oslo", description: "<b>usine</b>" }),
      ] } },
    });
    const paris = within(await screen.findByRole("region", { name: "paris" }));
    expect(paris.getByText("Joignable")).toBeTruthy();
    expect(paris.getByText("3 en cours, 7 en attente, sur 2 instance(s)")).toBeTruthy();
    expect(paris.getByText("selon l’agent")).toBeTruthy();
    expect(paris.queryByText("old")).toBeNull();
    fireEvent.click(screen.getByLabelText("Afficher les agents révoqués"));
    expect(paris.getByText("old")).toBeTruthy();
    expect(paris.queryByRole("button", { name: "Révoquer paris/old" })).toBeNull();
    const rome = within(screen.getByRole("region", { name: "rome" }));
    expect(rome.getByText(/^Injoignable depuis le /)).toBeTruthy();
    const oslo = within(screen.getByRole("region", { name: "oslo" }));
    expect(oslo.getByText("Aucun agent enrôlé")).toBeTruthy();
    expect(oslo.getByText("<b>usine</b>")).toBeTruthy();
  });

  it("declares an agent, then shows its enrolment once", async () => {
    const calls = show({ "GET /sites": { body: { items: [site({})] } }, "POST /sites/paris/agents": { status: 201, body: given } });
    fireEvent.click(await screen.findByRole("button", { name: "Ajouter un agent au site paris" }));
    fireEvent.change(screen.getByLabelText(/Nom de l’agent/), { target: { value: "two" } });
    fireEvent.submit(screen.getByRole("form", { name: "Ajouter un agent" }));
    const text = await screen.findByLabelText<HTMLTextAreaElement>("Texte d’enrôlement");
    expect(JSON.parse(atob(text.value))).toEqual(given.enrollment);
    expect(Math.max(...text.value.split("\n").map((line) => line.length))).toBe(76);
    expect(calls.find((c) => c.method === "POST")?.body).toEqual({ name: "two" });
    const write = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText: write } });
    fireEvent.click(screen.getByRole("button", { name: "Copier le texte" }));
    await screen.findByText("Texte copié.");
    expect(write).toHaveBeenCalledWith(text.value);
    vi.unstubAllGlobals();
    fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" });
    await waitFor(() => expect(screen.queryByLabelText("Texte d’enrôlement")).toBeNull());
    expect(document.body.textContent).not.toContain(text.value);
  });

  it("revokes an agent after a confirmation, and shows a refusal as the server says it", async () => {
    const calls = show({ "GET /sites": { body: { items: [site({ agents: [agent({})] })] } }, "POST /sites/paris/agents/one/revocation": { status: 503, body: "the audit does not answer: nothing was done" } });
    fireEvent.click(await screen.findByRole("button", { name: "Révoquer paris/one" }));
    expect(calls.some((c) => c.method === "POST")).toBe(false);
    fireEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Révoquer" }));
    expect(await screen.findByText("503 — the audit does not answer: nothing was done")).toBeTruthy();
    expect(screen.queryByText("Agent paris/one révoqué.")).toBeNull();
  });

  it("gives a new token to an agent that has not enrolled, and creates a site", async () => {
    const calls = show({
      "GET /sites": { body: { items: [site({ agents: [agent({ status: "pending" })] })] } },
      "POST /sites/paris/agents/one/enrollment": { body: given },
      "POST /sites": { status: 409, body: "already exists" },
    });
    fireEvent.click(await screen.findByRole("button", { name: "Nouveau jeton pour paris/one" }));
    await screen.findByLabelText("Texte d’enrôlement");
    fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" });
    await waitFor(() => expect(screen.queryByLabelText("Texte d’enrôlement")).toBeNull());
    fireEvent.click(screen.getByRole("button", { name: "Déclarer un site" }));
    fireEvent.change(screen.getByLabelText(/^Nom/), { target: { value: "lyon" } });
    fireEvent.submit(screen.getByRole("form", { name: "Déclarer un site" }));
    expect(await screen.findByText("409 — already exists")).toBeTruthy();
    expect(calls.filter((c) => c.path === "/sites" && c.method === "POST")[0].body).toEqual({ name: "lyon", description: "" });
  });

  it("says when the installation has no sites, and greys what the caller may not do", async () => {
    show({ "GET /sites": { status: 501, body: "no" } });
    expect(await screen.findByText(/Agent Control n’y est pas activé/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Déclarer un site" })).toBeNull();
  });

  it("greys the changes for who may only read, and has no tab for who may not", async () => {
    show({ "GET /sites": { body: { items: [site({ agents: [agent({})] })] } } }, { "sites.read": true });
    expect((await screen.findByRole("button", { name: "Révoquer paris/one" })).getAttribute("aria-disabled") ?? (screen.getByRole("button", { name: "Révoquer paris/one" }) as HTMLButtonElement).disabled).toBeTruthy();
    expect(screen.getByRole("tab", { name: "Sites isolés" })).toBeTruthy();
  });

  it("has no tab for who may not read the sites", async () => {
    show({ "GET /vault/accounts": { body: { page: 1, pageSize: 1, totalItems: 0, items: [] } } }, {}, <Infrastructure />);
    expect(screen.getByRole("tab", { name: "Vue d’ensemble" })).toBeTruthy();
    expect(screen.queryByRole("tab", { name: "Sites isolés" })).toBeNull();
  });
});

describe("Le site d'un compte (ADR-0250)", () => {
  const fill = (label: RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
  async function register() {
    fill(/^Identifiant/, "acc");
    fill(/^Nom/, "n");
    fill(/^Cible \(hôte:port\)/, "10.0.0.5:22");
    fill(/^Utilisateur sur la cible/, "root");
    fireEvent.submit(screen.getByRole("form", { name: "Enregistrer un compte" }));
  }

  it.each([["paris", "paris"], ["", undefined]])("sends the chosen site %j, and nothing for none", async (chosen, sent) => {
    const calls = show({ "GET /sites": { body: { items: [site({})] } }, "POST /vault/accounts": { status: 201, body: {} } }, {}, <OnboardAccount onDone={() => undefined} />);
    fireEvent.change(await screen.findByLabelText(/^Site/), { target: { value: chosen } });
    await register();
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    const body = calls.find((c) => c.method === "POST")?.body as Record<string, unknown>;
    expect(body.site).toBe(sent);
    expect("site" in body).toBe(sent !== undefined);
  });

  it("keeps the site of an account that opens with a certificate", async () => {
    const calls = show({ "GET /sites": { body: { items: [site({})] } }, "POST /vault/accounts": { status: 201, body: {} } }, {}, <OnboardAccount onDone={() => undefined} />);
    fireEvent.change(await screen.findByLabelText(/^Site/), { target: { value: "paris" } });
    fireEvent.change(screen.getByDisplayValue(/mot de passe/i), { target: { value: "certificate" } });
    await register();
    await waitFor(() => expect(calls.find((c) => c.method === "POST")?.body).toMatchObject({ site: "paris", sshAuthentication: "certificate" }));
  });

  it("warns when the sites could not be read, and says nothing without sites", async () => {
    show({ "GET /sites": { status: 403, body: "no" } }, {}, <OnboardAccount onDone={() => undefined} />);
    expect(await screen.findByText(/ce compte serait joint directement/)).toBeTruthy();
  });

  it("says nothing where the installation has no sites", async () => {
    const calls = show({ "GET /sites": { status: 501, body: "no" } }, {}, <OnboardAccount onDone={() => undefined} />);
    await waitFor(() => expect(calls).toHaveLength(1));
    await new Promise((done) => setTimeout(done, 0));
    expect(screen.queryByText(/ce compte serait joint directement/)).toBeNull();
    expect(screen.queryByLabelText(/^Site/)).toBeNull();
  });

  it("shows the site next to the address", () => {
    const account = { id: "a", name: "a", username: "root", targetHost: "10.0.0.5:22", site: "paris", protocol: "ssh", rotationPolicy: "manual", createdAt: "2027-01-01T00:00:00Z" } as Account;
    show({}, {}, <AccountTable accounts={[account]} actions={{} as AccountActions} />);
    expect(screen.getByText("site paris")).toBeTruthy();
  });
});

import { describe, expect, it } from "vitest";
import { act, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../../shared/api";
import { App } from "../../app/App";
import { MaxCatalogue, validCatalogue, type Catalogue } from "./catalogue";
import { useCatalogue } from "./useCatalogue";

// UP-02 (ADR-0075): the home's summary and the resources page, read from GET /me/accounts
// (ADR-0161) alone. The portal shows the catalogue and decides nothing; an answer outside the
// contract is rejected whole, a refusal is said in the portal's words, and nothing of one user
// stays on screen for the next.

type Answer = { status?: number; body?: unknown };
// A handler marked late answers even after its request was cancelled: an answer already on its way.
type Handler = ((signal?: AbortSignal) => Promise<Answer> | Answer) & { late?: boolean };
type Call = { method: string; path: string; auth?: string; signal?: AbortSignal };

function fakeApi(routes: Record<string, Handler | Answer | (Handler | Answer)[]>) {
  const calls: Call[] = [];
  const api = new Api(async (input, init) => {
    const method = init?.method ?? "GET";
    const headers = (init?.headers ?? {}) as Record<string, string>;
    const signal = init?.signal ?? undefined;
    calls.push({ method, path: input, auth: headers["Authorization"], signal });
    const entry = routes[`${method} ${input}`];
    const h = Array.isArray(entry) ? entry.shift() : entry;
    if (!h) return new Response("not found", { status: 404 });
    const answer = typeof h === "function" ? h(signal) : h;
    const r = await new Promise<Answer>((resolve, reject) => {
      if (!(typeof h === "function" && h.late)) signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
      Promise.resolve(answer).then(resolve, reject);
    });
    return new Response(r.body === undefined ? "" : typeof r.body === "string" ? r.body : JSON.stringify(r.body), { status: r.status ?? 200 });
  });
  return { api, calls };
}

const enc = (o: unknown) => btoa(JSON.stringify(o)).replace(/=+$/, "").replace(/\+/g, "-").replace(/\//g, "_");
const tokenOf = (username: string) => `${enc({ alg: "HS256" })}.${enc({ sub: `u_${username}`, username, roles: ["dba"], exp: 9999999999 })}.sig`;

function signIn(username = "alice") {
  fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: username } });
  fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
  fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: `pw-${username}` } });
  fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
}

function late(h: Handler): Handler {
  h.late = true;
  return h;
}

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((r) => { resolve = r; });
  return { promise, resolve };
}

const acc = (id: string, name: string, protocol = "ssh", approvalRequired = false) => ({ id, name, protocol, approvalRequired });
const catalogue = {
  accounts: [
    acc("acc_db1", "Base de prod", "ssh", true),
    acc("acc_web", "Serveur web", "ssh"),
    acc("acc_win", "Poste d'admin", "rdp"),
  ],
  truncated: false,
};

const login = { "POST /auth/login": { body: { accessToken: tokenOf("alice") } } };
const openResources = () => fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Ressources"));
const rowNames = () => screen.getAllByRole("row").slice(1).map((r) => within(r).getAllByRole("cell")[0].textContent);

describe("User Portal — UP-02, home and resources", () => {
  it("summarises the catalogue on the home, lists it on the resources page, and searches only what it exposes", async () => {
    const { api, calls } = fakeApi({ ...login, "GET /me/accounts": { body: catalogue } });
    render(<App api={api} />);
    signIn();
    expect(await screen.findByText("3 comptes utilisables, dont 1 sur approbation.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Voir mes ressources" }));
    expect(await screen.findByRole("heading", { name: "Mes ressources" })).toBeTruthy();
    expect(rowNames()).toEqual(["Base de prod", "Serveur web", "Poste d'admin"]);
    const db = screen.getAllByRole("row")[1];
    expect(within(db).getByText("acc_db1")).toBeTruthy();
    expect(within(db).getByText("Requise")).toBeTruthy();
    expect(within(screen.getAllByRole("row")[2]).getByText("Non requise")).toBeTruthy();

    const search = screen.getByRole("searchbox", { name: "Rechercher un compte" });
    fireEvent.change(search, { target: { value: "  RDP " } });
    expect(rowNames()).toEqual(["Poste d'admin"]);
    expect(screen.getByText("1 compte affiché sur 3.")).toBeTruthy();
    fireEvent.change(search, { target: { value: "acc_w" } });
    expect(rowNames()).toEqual(["Serveur web", "Poste d'admin"]);
    fireEvent.change(search, { target: { value: "BASE" } });
    expect(rowNames()).toEqual(["Base de prod"]);
    fireEvent.change(search, { target: { value: "10.0.4.12" } });
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.getByText("Aucun compte ne correspond à la recherche.")).toBeTruthy();
    fireEvent.change(search, { target: { value: "" } });
    expect(rowNames()).toHaveLength(3);

    // One read for the home and the page together; the search sends nothing.
    expect(calls.filter((c) => c.path === "/me/accounts")).toHaveLength(1);
  });

  it("renders every value as text", async () => {
    const hostile = { accounts: [acc("acc_x", '<img src=x onerror="alert(1)">', "<b>ssh</b>")], truncated: false };
    const { api } = fakeApi({ ...login, "GET /me/accounts": { body: hostile } });
    const { container } = render(<App api={api} />);
    signIn();
    await screen.findByText(/1 compte utilisable/);
    openResources();
    expect(await screen.findByText('<img src=x onerror="alert(1)">')).toBeTruthy();
    expect(screen.getByText("<b>ssh</b>")).toBeTruthy();
    expect(container.querySelector("img, b")).toBeNull();
  });

  it("says an empty catalogue, and a truncated one, without inventing a figure", async () => {
    const { api } = fakeApi({ ...login, "GET /me/accounts": [{ body: { accounts: [], truncated: false } }, { body: { accounts: [acc("acc_a", "A")], truncated: true } }] });
    render(<App api={api} />);
    signIn();
    expect(await screen.findByText("Aucune politique ne vous autorise aujourd'hui à ouvrir une session sur un compte.")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Voir mes ressources" })).toBeTruthy();
    openResources();
    expect(screen.queryByRole("table")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Actualiser" }));
    expect(await screen.findByText(/La liste est tronquée/)).toBeTruthy();
    expect(rowNames()).toEqual(["A"]);
    fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Accueil"));
    expect(screen.getByText("Au moins 1 compte utilisable, dont 0 sur approbation.")).toBeTruthy();
  });

  it.each([
    ["a field the contract does not have", { ...catalogue, extra: 1 }],
    ["an account with a field the contract does not have", { accounts: [{ ...acc("acc_a", "A"), host: "10.0.4.12" }], truncated: false }],
    ["an account without approvalRequired", { accounts: [{ id: "acc_a", name: "A", protocol: "ssh" }], truncated: false }],
    ["an approvalRequired that is not a boolean", { accounts: [{ ...acc("acc_a", "A"), approvalRequired: "no" }], truncated: false }],
    ["an empty identifier", { accounts: [acc("", "A")], truncated: false }],
    ["the same identifier twice", { accounts: [acc("acc_a", "A"), acc("acc_a", "B")], truncated: false }],
    ["more accounts than the contract allows", { accounts: Array.from({ length: MaxCatalogue + 1 }, (_, i) => acc(`acc_${i}`, `n${i}`)), truncated: false }],
    ["no truncated flag", { accounts: [] }],
    ["an array", []],
    ["a string", "accounts"],
  ])("rejects whole an answer with %s: no partial list", async (_why, body) => {
    expect(validCatalogue(body)).toBeNull();
    const { api } = fakeApi({ ...login, "GET /me/accounts": { body } });
    render(<App api={api} />);
    signIn();
    expect((await screen.findByRole("alert")).textContent).toBe("Vos comptes ne peuvent pas être lus pour l'instant. Réessayez plus tard.");
    openResources();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("accepts exactly the contract's bound", () => {
    const bound = { accounts: Array.from({ length: MaxCatalogue }, (_, i) => acc(`acc_${i}`, `n${i}`)), truncated: true };
    expect(validCatalogue(bound)?.accounts).toHaveLength(MaxCatalogue);
  });

  it.each([
    [422, "too_many_accounts", /dépasse la taille que le serveur accepte/],
    [503, "vault unavailable at 10.0.0.7:8443", /ne peuvent pas être lus pour l'instant/],
    [500, "panic: nil map", /ne peuvent pas être lus pour l'instant/],
  ])("says a refusal %i in its own words", async (status, body, why) => {
    const { api } = fakeApi({ ...login, "GET /me/accounts": { status, body } });
    render(<App api={api} />);
    signIn();
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toMatch(why);
    expect(document.body.textContent).not.toMatch(/10\.0\.0\.7|panic|too_many_accounts/);
  });

  it("offers to sign in again when the token is no longer accepted, and forgets it", async () => {
    const { api, calls } = fakeApi({ ...login, "GET /me/accounts": { status: 401, body: "token expired" } });
    render(<App api={api} />);
    signIn();
    expect(await screen.findByText("Votre connexion a expiré.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Se reconnecter" }));
    expect(await screen.findByRole("heading", { name: "Connexion au portail" })).toBeTruthy();
    expect(calls.filter((c) => c.path !== "/auth/ldap" && c.path !== "/auth/oidc" && c.path !== "/auth/passkey" && c.path !== "/auth/me/login-approvals")).toHaveLength(2); // the page's directories and providers aside
  });

  it("reads again on demand, and shows nothing while it reads", async () => {
    const second = deferred<Answer>();
    const { api, calls } = fakeApi({ ...login, "GET /me/accounts": [{ body: catalogue }, () => second.promise] });
    render(<App api={api} />);
    signIn();
    await screen.findByText(/3 comptes utilisables/);
    openResources();
    fireEvent.click(screen.getByRole("button", { name: "Actualiser" }));
    expect(screen.getByText("Chargement de vos comptes…")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
    expect((screen.getByRole("button", { name: "Actualiser" }) as HTMLButtonElement).disabled).toBe(true);
    second.resolve({ body: { accounts: [acc("acc_new", "Nouveau")], truncated: false } });
    await waitFor(() => expect(rowNames()).toEqual(["Nouveau"]));
    expect(calls.filter((c) => c.path === "/me/accounts")).toHaveLength(2);
  });

  it("cancels a read on sign-out, and never shows one user's accounts to the next", async () => {
    const alices = deferred<Answer>();
    const { api, calls } = fakeApi({
      "POST /auth/login": [{ body: { accessToken: tokenOf("alice") } }, { body: { accessToken: tokenOf("bob") } }],
      "GET /me/accounts": [late(() => alices.promise), { body: { accounts: [acc("acc_bob", "Compte de Bob")], truncated: false } }],
    });
    render(<App api={api} />);
    signIn("alice");
    await screen.findByText("Chargement de vos comptes…");
    fireEvent.click(screen.getByRole("button", { name: "Se déconnecter" }));
    const aliceRead = calls.find((c) => c.path === "/me/accounts")!;
    expect(aliceRead.signal?.aborted).toBe(true);
    signIn("bob");
    await screen.findByText("1 compte utilisable, dont 0 sur approbation.");
    alices.resolve({ body: { accounts: [acc("acc_alice", "Compte d'Alice")], truncated: false } });
    await act(async () => { await alices.promise; await new Promise((r) => setTimeout(r, 0)); });
    openResources();
    expect(rowNames()).toEqual(["Compte de Bob"]);
    expect(document.body.textContent).not.toContain("Compte d'Alice");
    expect(calls.filter((c) => c.path === "/me/accounts").map((c) => c.auth)).toEqual([`Bearer ${tokenOf("alice")}`, `Bearer ${tokenOf("bob")}`]);
  });

  it("never renders, even once, the catalogue read under another token", async () => {
    const { api } = fakeApi({
      "GET /me/accounts": [{ body: { accounts: [acc("acc_alice", "Compte d'Alice")], truncated: false } }, () => new Promise<Answer>(() => {})],
    });
    const seen: { token: string | null; catalogue: Catalogue }[] = [];
    const { rerender } = renderHook(({ token }: { token: string | null }) => {
      const r = useCatalogue(api, token);
      seen.push({ token, catalogue: r.catalogue });
      return r;
    }, { initialProps: { token: tokenOf("alice") as string | null } });
    await waitFor(() => expect(seen.at(-1)?.catalogue.status).toBe("ready"));
    rerender({ token: null });
    rerender({ token: tokenOf("bob") });
    const notAlices = seen.filter((s) => s.token !== tokenOf("alice"));
    expect(notAlices.length).toBeGreaterThan(0);
    expect(notAlices.every((s) => s.catalogue.status === "loading")).toBe(true);
  });

  it("cancels the read in flight when the page goes away", async () => {
    const { api, calls } = fakeApi({ ...login, "GET /me/accounts": () => new Promise<Answer>(() => {}) });
    const { unmount } = render(<App api={api} />);
    signIn();
    await screen.findByText("Chargement de vos comptes…");
    unmount();
    expect(calls.find((c) => c.path === "/me/accounts")?.signal?.aborted).toBe(true);
  });
});

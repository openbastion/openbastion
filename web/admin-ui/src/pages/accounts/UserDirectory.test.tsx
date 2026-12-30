import { describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { Credentials } from "@openbastion/auth-ui";
import { Api } from "../../shared/api";
import { SignedInContext } from "../../shared/session";
import { CapabilitiesContext, capabilitiesFrom } from "../../shared/capabilities";
import { fakeApi } from "../../test-helpers";
import { UserDirectory } from "./UserDirectory";
import { readProofChallenge } from "../../shared/proofChallenge";
import { readRoles, validUser, validUserPage } from "./userAccounts";

const alice = { id: "user_a", username: "alice", displayName: "Alice Martin", identitySource: "local", roles: ["dba", "ops"], state: "active", revision: "r1" };
const bob = { id: "user_b", username: "ldap:corp:bob", displayName: "Bob", identitySource: "ldap", identityProvider: "corp", roles: ["ops"], state: "active", revision: "r2" };
const carol = { id: "user_c", username: "carol", displayName: "Carol", identitySource: "local", roles: [], state: "disabled", disabledAt: "2026-12-20T08:00:00Z", revision: "r3" };
const page = { page: 1, pageSize: 50, totalItems: 3, items: [alice, bob, carol] };
const search = "GET /directory/users/search?page=1";
const reason = "rejoint l'exploitation";
const code = { activationCode: "abcd2345efgh", expiresAt: "2026-12-25T08:00:00Z" };
const challenge = { challenge: "ch-1", expiresIn: 120, factors: ["totp", "webauthn"], webauthn: { publicKey: { challenge: "AQID" } } };
const every = ["read", "create", "update", "disable", "enable", "reset", "assignRoles"].map((name) => `users.${name}`);

type Routes = Parameters<typeof fakeApi>[0];

function show(api: Api, { granted = every, sub = "user_admin", credentials }: { granted?: string[]; sub?: string; credentials?: Credentials } = {}) {
  render(
    <SignedInContext.Provider value={{ api, who: { sub, username: "admin", roles: ["helpdesk"], exp: 9999999999 }, signOut: () => {} }}>
      <CapabilitiesContext.Provider value={capabilitiesFrom("ready", Object.fromEntries(granted.map((name) => [name, true])))}><UserDirectory credentials={credentials} /></CapabilitiesContext.Provider>
    </SignedInContext.Provider>,
  );
}

function mount(routes: Routes, options?: Parameters<typeof show>[1]) {
  const all: Routes = { [search]: { body: page }, "GET /directory/users/user_a": { body: alice }, "GET /directory/users/user_b": { body: bob }, "GET /directory/users/user_c": { body: carol }, ...routes };
  const { api, calls } = fakeApi(all);
  show(api, options);
  return { calls, routes: all };
}

const click = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const type = (label: string | RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const sent = (calls: { method: string; path: string; body?: unknown }[]) => calls.filter((c) => c.method !== "GET").map((c) => ({ method: c.method, path: c.path, body: c.body }));

async function manage(username: string, gesture?: string) {
  fireEvent.click(await screen.findByRole("button", { name: `Gérer ${username}` }));
  await screen.findByText("Identifiant technique");
  if (gesture) click(gesture);
}

describe("the users of OpenBastion (ADR-0229)", () => {
  it("reads one page when it opens, and shows the accounts as the server gives them", async () => {
    const { calls } = mount({});
    const rows = within(await screen.findByRole("table")).getAllByRole("row");
    expect(rows).toHaveLength(4);
    expect(rows[1].textContent).toContain("Alice Martin");
    expect(rows[1].textContent).toContain("dba, ops");
    expect(rows[1].textContent).toContain("actif");
    expect(rows[2].textContent).toContain("annuaire corp");
    expect(rows[3].textContent).toContain("désactivé");
    expect(rows[3].textContent).toContain("aucun");
    expect(calls.map((c) => c.path)).toEqual(["/directory/users/search?page=1"]);
  });

  it("says what a provider announces of the holder, and keeps it after a change (ADR-0244)", async () => {
    const eve = { ...bob, identitySource: "oidc", scim: { state: "not_announced" } };
    const routes = mount({ "GET /directory/users/user_b": { body: eve } }).routes;
    await manage("ldap:corp:bob");
    expect(screen.getByText("Chez son fournisseur")).toBeTruthy();
    expect(screen.getByText("non annoncée")).toBeTruthy();
    expect(screen.getByText(/son départ ne serait pas vu ici/)).toBeTruthy();
    routes["POST /directory/users/user_b/disable"] = { body: { ...bob, identitySource: "oidc", state: "disabled", disabledAt: "2026-12-30T10:00:00Z", revision: "r9" } };
    click("Désactiver");
    type(/Motif/, reason);
    click("Désactiver le compte");
    expect(await screen.findByText("Compte désactivé.")).toBeTruthy();
    expect(screen.getByText("non annoncée")).toBeTruthy();

    cleanup();
    mount({ "GET /directory/users/user_b": { body: { ...eve, scim: { state: "active", changedAt: "2026-12-30T10:00:00Z" } } } });
    await manage("ldap:corp:bob");
    expect(screen.getByText(/dernier changement le/)).toBeTruthy();
    expect(screen.queryByText(/users\.scim/)).toBeNull(); // nothing to say of an active one
    expect(screen.queryByText(/son départ ne serait pas vu ici/)).toBeNull();

    cleanup();
    mount({});
    await manage("alice");
    expect(screen.queryByText("Chez son fournisseur")).toBeNull();
    expect(validUser({ ...eve, scim: { state: "root" } })).toBe(false);
    expect(validUser({ ...eve, scim: { state: "active", changedAt: "hier" } })).toBe(false);
  });

  it("shows no account when the answer is about another one", async () => {
    mount({ "GET /directory/users/user_a": { body: { ...bob } } });
    fireEvent.click(await screen.findByRole("button", { name: "Gérer alice" }));
    expect((await screen.findByRole("alert")).textContent).toBeTruthy();
    expect(screen.queryByText("Identifiant technique")).toBeNull();
  });

  it("searches by text and state, and pages with the filters of the page shown", async () => {
    const many = { ...page, totalItems: 120 };
    const { calls } = mount({ [search]: { body: many }, "GET /directory/users/search?page=1&q=ali&state=active": { body: many }, "GET /directory/users/search?page=2&q=ali&state=active": { body: { ...many, page: 2 } } });
    await screen.findByRole("table");
    type("Nom", " ali ");
    type("État", "active");
    click("Rechercher");
    await waitFor(() => expect(calls).toHaveLength(2));
    await waitFor(() => expect((screen.getByRole("button", { name: "Rechercher" }) as HTMLButtonElement).disabled).toBe(false));
    type("Nom", "bob"); // typed, not searched
    click("Page 2");
    await waitFor(() => expect(screen.getByRole("button", { name: "Page 2" }).getAttribute("aria-current")).toBe("page"));
    expect(calls.map((c) => c.path)).toEqual(["/directory/users/search?page=1", "/directory/users/search?page=1&q=ali&state=active", "/directory/users/search?page=2&q=ali&state=active"]);
  });

  it("says a refused or unreadable search, and shows no account then", async () => {
    for (const [answer, words] of [
      [{ status: 403, body: "forbidden" }, "Vos droits ne permettent pas ce geste."],
      [{ status: 503, body: "users unavailable" }, "Le service des comptes ne répond pas. Réessayez."],
      [{ body: { ...page, items: [{ ...alice, state: "root" }] } }, "Le service des comptes ne répond pas. Réessayez."],
    ] as const) {
      mount({ [search]: answer });
      expect((await screen.findByRole("alert")).textContent).toBe(words);
      expect(screen.queryByRole("table")).toBeNull();
      cleanup();
    }
  });

  it("disables an account at the revision it read, without a second factor, then reads the list again", async () => {
    const disabled = { ...alice, state: "disabled", disabledAt: "2026-12-24T09:00:00Z", revision: "r9" };
    const { calls } = mount({ "POST /directory/users/user_a/disable": { body: disabled } });
    await manage("alice", "Désactiver");
    const confirm = screen.getByRole("button", { name: "Désactiver le compte" }) as HTMLButtonElement;
    type(/Motif/, "court");
    expect(confirm.disabled).toBe(true);
    type(/Motif/, "  a quitté l'entreprise ");
    fireEvent.click(confirm);
    expect(await screen.findByText("Compte désactivé.")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Réactiver" })).toBeTruthy();
    expect(sent(calls)).toEqual([{ method: "POST", path: "/directory/users/user_a/disable", body: { revision: "r1", reason: "a quitté l'entreprise" } }]);
    click("Fermer");
    await waitFor(() => expect(calls.filter((c) => c.path.includes("/search"))).toHaveLength(2));
  });

  it("closing without a change does not read the list again", async () => {
    const { calls } = mount({});
    await manage("alice");
    click("Fermer");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls.filter((c) => c.path.includes("/search"))).toHaveLength(1);
  });

  it("gives and takes roles in one list, and proves the very same request with a code", async () => {
    const { calls, routes } = mount({ "PUT /directory/users/user_a/roles": { status: 428, body: challenge } });
    await manage("alice", "Changer les rôles");
    const save = screen.getByRole("button", { name: "Enregistrer les rôles" }) as HTMLButtonElement;
    type(/Motif/, reason);
    expect(save.disabled).toBe(true); // nothing changes yet
    fireEvent.click(screen.getByLabelText("dba"));
    type("Rôles à ajouter", "net, Admin");
    expect(screen.getByText("« Admin » n’est pas un nom de rôle.")).toBeTruthy();
    expect(save.disabled).toBe(true);
    type("Rôles à ajouter", "net, ops net");
    expect(screen.getByText("Donnés à sa prochaine connexion : net. Retirés aussitôt : dba.")).toBeTruthy();
    fireEvent.click(save);
    fireEvent.change(await screen.findByLabelText(/Code de vérification/), { target: { value: "123456" } });
    routes["PUT /directory/users/user_a/roles"] = { body: { ...alice, roles: ["net", "ops"], revision: "r9" } };
    click("Vérifier et continuer");
    expect(await screen.findByText("Rôles enregistrés.")).toBeTruthy();
    const body = { revision: "r1", reason, roles: ["ops", "net"] };
    expect(sent(calls)).toEqual([
      { method: "PUT", path: "/directory/users/user_a/roles", body },
      { method: "PUT", path: "/directory/users/user_a/roles", body: { ...body, proof: { challenge: "ch-1", factor: "totp", code: "123456" } } },
    ]);
  });

  it("proves with a security key", async () => {
    const buf = (...b: number[]) => new Uint8Array(b).buffer;
    const get = vi.fn(async () => ({ id: "Cgs", rawId: buf(10, 11), type: "public-key", response: { clientDataJSON: buf(1), authenticatorData: buf(2), signature: buf(3), userHandle: buf(4) }, getClientExtensionResults: () => ({}) }) as unknown as Credential);
    const { calls, routes } = mount({ "POST /directory/users/user_c/enable": { status: 428, body: { ...challenge, factors: ["webauthn"] } } }, { credentials: { get, create: vi.fn() } });
    await manage("carol", "Réactiver");
    type(/Motif/, "retour de congé");
    click("Réactiver le compte");
    const key = await screen.findByRole("button", { name: "Utiliser ma clé de sécurité" });
    expect(screen.queryByLabelText(/Code de vérification/)).toBeNull();
    routes["POST /directory/users/user_c/enable"] = { body: { ...carol, state: "active", disabledAt: undefined, revision: "r9" } };
    fireEvent.click(key);
    expect(await screen.findByText("Compte réactivé.")).toBeTruthy();
    expect(sent(calls)[1].body).toMatchObject({ revision: "r3", reason: "retour de congé", proof: { challenge: "ch-1", factor: "webauthn", webauthn: { id: "Cgs", type: "public-key" } } });
  });

  it("a refused second factor leaves what was typed, and asks for a new challenge", async () => {
    const { calls, routes } = mount({ "POST /directory/users/user_a/activation-code": { status: 428, body: challenge } });
    await manage("alice", "Donner un code");
    type(/Motif/, "mot de passe oublié");
    click("Créer le code");
    await screen.findByLabelText(/Code de vérification/);
    routes["POST /directory/users/user_a/activation-code"] = { status: 403, body: "second_factor_refused" };
    type(/Code de vérification/, "000000");
    click("Vérifier et continuer");
    expect((await screen.findByRole("alert")).textContent).toBe("Second facteur refusé. Recommencez.");
    expect((screen.getByLabelText(/Motif/) as HTMLInputElement).value).toBe("mot de passe oublié");
    click("Créer le code");
    await waitFor(() => expect(sent(calls)).toHaveLength(3));
    expect(sent(calls)[2].body).toEqual({ revision: "r1", reason: "mot de passe oublié" });
  });

  it("does not send a proof after its challenge has expired", async () => {
    const { calls } = mount({ "POST /directory/users/user_a/activation-code": { status: 428, body: { ...challenge, expiresIn: 0 } } });
    await manage("alice", "Donner un code");
    type(/Motif/, "mot de passe oublié");
    click("Créer le code");
    fireEvent.change(await screen.findByLabelText(/Code de vérification/), { target: { value: "123456" } });
    click("Vérifier et continuer");
    expect((await screen.findByRole("alert")).textContent).toContain("a expiré");
    expect(sent(calls)).toHaveLength(1);
  });

  it("creates an account and shows its code until the administrator puts it away", async () => {
    const created = { id: "user_d", username: "dave", displayName: "Dave", identitySource: "local", roles: ["ops"], state: "pending", revision: "r1" };
    const { calls } = mount({ "POST /directory/users": { status: 201, body: { user: created, ...code } } });
    await screen.findByRole("table");
    click("Créer un utilisateur");
    type(/Nom d’utilisateur/, "dave");
    type(/Nom affiché/, "Dave");
    type("Rôles", "ops");
    type(/Motif/, reason);
    click("Créer le compte");
    expect((await screen.findByTestId("activation-code")).textContent).toBe("abcd2345efgh");
    expect(screen.getByText(/dave l’utilise avant le/)).toBeTruthy();
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(screen.getByTestId("activation-code")).toBeTruthy(); // Escape does not lose it
    click("J’ai remis le code");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.body.textContent).not.toContain("abcd2345efgh");
    expect(sent(calls)).toEqual([{ method: "POST", path: "/directory/users", body: { username: "dave", displayName: "Dave", roles: ["ops"], reason } }]);
    await waitFor(() => expect(calls.filter((c) => c.path.includes("/search"))).toHaveLength(2));
  });

  it("a new code for an account is shown, then gone, and the account is read again", async () => {
    const { calls } = mount({ "POST /directory/users/user_a/activation-code": { body: code } });
    await manage("alice", "Donner un code");
    type(/Motif/, "mot de passe oublié");
    click("Créer le code");
    await screen.findByTestId("activation-code");
    click("J’ai remis le code");
    await screen.findByText("Identifiant technique");
    expect(document.body.textContent).not.toContain("abcd2345efgh");
    expect(calls.filter((c) => c.path === "/directory/users/user_a")).toHaveLength(2);
  });

  it("reads the account again when it changed, or when nothing says whether the change was made", async () => {
    for (const [status, body, words] of [[409, "account_changed", "a changé depuis sa lecture"], [503, "users unavailable", "a peut-être été fait"]] as const) {
      const { calls } = mount({ "POST /directory/users/user_a/disable": { status, body } });
      await manage("alice", "Désactiver");
      type(/Motif/, "a quitté l'entreprise");
      click("Désactiver le compte");
      expect((await screen.findByRole("alert")).textContent).toContain(words);
      await screen.findByText("Identifiant technique");
      expect(calls.filter((c) => c.path === "/directory/users/user_a")).toHaveLength(2);
      click("Fermer");
      await waitFor(() => expect(calls.filter((c) => c.path.includes("/search"))).toHaveLength(2));
      cleanup();
    }
  });

  it("an answer that is not of this account is not a success", async () => {
    mount({ "POST /directory/users/user_a/disable": { body: { ...carol } } });
    await manage("alice", "Désactiver");
    type(/Motif/, "a quitté l'entreprise");
    click("Désactiver le compte");
    expect((await screen.findByRole("alert")).textContent).toContain("a peut-être été fait");
    expect(screen.queryByText("Compte désactivé.")).toBeNull();
  });

  it("says why the server refuses, in words, and how long to wait", async () => {
    for (const [status, body, words, wait] of [
      [403, "role_not_assignable", "donner ou de retirer un des rôles", ""], [403, "second_factor_unavailable", "Utilisez la ligne de commande", ""],
      [409, "username_taken", "déjà pris", ""], [400, "a display name is 1 to 256 bytes", "Refusé : 400 — a display name is 1 to 256 bytes", ""],
      [429, "second_factor_locked", "Trop de seconds facteurs refusés. Réessayez dans 40 s.", "40"], [429, "rate limited", "Trop de demandes. Réessayez dans 7 s.", "7"],
      [428, "{}", "que cette page ne sait pas présenter", ""], [500, "x", "le compte a peut-être été créé", ""],
    ] as const) {
      const api = new Api(async (_input, init) => init?.method === "POST"
        ? new Response(body, { status, headers: wait ? { "Retry-After": wait } : {} })
        : new Response(JSON.stringify(page)));
      show(api);
      await screen.findByRole("table");
      click("Créer un utilisateur");
      type(/Nom d’utilisateur/, "dave");
      type(/Nom affiché/, "Dave");
      type(/Motif/, reason);
      click("Créer le compte");
      expect((await screen.findByRole("alert")).textContent).toContain(words);
      expect((screen.getByLabelText(/Nom d’utilisateur/) as HTMLInputElement).value).toBe("dave");
      cleanup();
    }
  });

  it("offers nothing on one's own account, and neither roles nor code for a directory's", async () => {
    mount({}, { sub: "user_a" });
    await manage("alice");
    expect(screen.getByText(/Nul ne change son propre compte/)).toBeTruthy();
    for (const name of ["Désactiver", "Changer les rôles", "Donner un code"]) expect(screen.queryByRole("button", { name })).toBeNull();
    click("Fermer");
    await manage("ldap:corp:bob");
    expect(screen.queryByRole("button", { name: "Changer les rôles" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Donner un code" })).toBeNull();
    expect((screen.getByRole("button", { name: "Désactiver" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("greys each gesture on its own right, and on the right to give roles when the account has some", async () => {
    const enabled = (name: string) => screen.getByRole("button", { name }).getAttribute("data-capability-missing");
    mount({}, { granted: ["users.read", "users.update", "users.reset", "users.enable"] });
    expect(((await screen.findByRole("button", { name: "Créer un utilisateur" })).getAttribute("data-capability-missing"))).toBe("users.create");
    await manage("alice");
    expect(enabled("Changer les rôles")).toBe("users.assignRoles");
    expect(enabled("Donner un code")).toBe("users.assignRoles");
    expect(enabled("Désactiver")).toBe("users.disable");
    click("Fermer");
    await manage("carol"); // no role: nothing more is asked
    expect(enabled("Réactiver")).toBeNull();
    expect(screen.queryByRole("button", { name: "Donner un code" })).toBeNull(); // disabled
  });
});

describe("what the screen takes from an answer", () => {
  it("refuses an account or a page of another shape", () => {
    expect(validUser(alice)).toBe(true);
    for (const wrong of [{ id: "" }, { username: 3 }, { revision: undefined }, { displayName: null }, { identitySource: "x" }, { identityProvider: 1 }, { roles: "dba" }, { roles: [""] }, { state: "x" }, { disabledAt: "hier" }]) {
      expect(validUser({ ...alice, ...wrong })).toBe(false);
    }
    expect(validUserPage(page, 1)).toBe(true);
    expect(validUserPage(page, 2)).toBe(false);
    for (const wrong of [{ pageSize: 0 }, { totalItems: 2 }, { totalItems: -1 }, { items: null }, { items: [{}] }]) expect(validUserPage({ ...page, ...wrong }, 1)).toBe(false);
  });

  it("keeps the factors it can answer with, and each role once", () => {
    expect(readProofChallenge(challenge, 1000)).toEqual({ challenge: "ch-1", factors: ["totp", "webauthn"], webauthn: challenge.webauthn, expiresAt: 121_000 });
    expect(readProofChallenge({ ...challenge, webauthn: {} }, 0)?.factors).toEqual(["totp"]);
    for (const wrong of [{ factors: ["push"] }, { factors: "totp" }, { challenge: "" }, { expiresIn: "x" }]) expect(readProofChallenge({ ...challenge, ...wrong }, 0)).toBeUndefined();
    expect(readRoles(" dba,ops  dba,")).toEqual(["dba", "ops"]);
  });
});

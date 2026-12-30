import { afterEach, describe, expect, it } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../shared/api";
import { App, BrowserApp } from "./App";
import { changeLanguage } from "../shared/i18n/language";

// The User Portal's foundations (ADR-0075, UP-01): a login through the public API alone, the token
// in memory only, the shared shell with the portal's own destinations, and the theme as a local,
// non-sensitive preference.

type Route = { status?: number; body?: unknown };
type Call = { method: string; path: string; body?: unknown; auth?: string };

function fakeApi(routes: Record<string, Route | Route[]>) {
  const calls: Call[] = [];
  const api = new Api(async (input, init) => {
    const method = init?.method ?? "GET";
    const headers = (init?.headers ?? {}) as Record<string, string>;
    calls.push({ method, path: input, body: init?.body ? JSON.parse(String(init.body)) : undefined, auth: headers["Authorization"] });
    const entry = routes[`${method} ${input}`];
    const r = Array.isArray(entry) ? entry.shift() : entry;
    if (!r) return new Response("not found", { status: 404 });
    return new Response(r.body === undefined ? "" : typeof r.body === "string" ? r.body : JSON.stringify(r.body), { status: r.status ?? 200 });
  });
  return { api, calls };
}

const enc = (o: unknown) => btoa(JSON.stringify(o)).replace(/=+$/, "").replace(/\+/g, "-").replace(/\//g, "_");
const token = `${enc({ alg: "HS256" })}.${enc({ sub: "u_alice", username: "alice", roles: ["dba", "oncall"], exp: 9999999999 })}.sig`;

afterEach(() => {
  cleanup();
  changeLanguage("fr");
  window.localStorage.clear();
});

function signIn(username = "alice", password = "pw-alice") {
  fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: username } });
  fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
  fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: password } });
  fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
}

describe("User Portal — UP-01", () => {
  it("signs in through the public API, keeps the token in memory only, and shows the shell", async () => {
    const { api, calls } = fakeApi({ "POST /auth/login": { body: { accessToken: token } }, "GET /me/accounts": { body: { accounts: [], truncated: false } } });
    render(<App api={api} />);
    signIn();
    expect(await screen.findByRole("heading", { name: "Mon espace" })).toBeTruthy();
    await screen.findByText(/Aucune politique ne vous autorise/);
    expect(screen.getAllByText("alice").length).toBeGreaterThan(0);
    expect(screen.getByText("dba, oncall")).toBeTruthy();
    // The login page reads the directories anonymously (ADR-0168); never with a token.
    // The login page's readings (directories, providers) carry no token.
    expect(calls.filter((c) => c.path === "/auth/ldap" || c.path === "/auth/oidc" || c.path === "/auth/saml").every((c) => c.auth === undefined)).toBe(true);
    // The login carries no token; the one read that follows (the catalogue, UP-02) carries it.
    expect(calls.filter((c) => c.path !== "/auth/ldap" && c.path !== "/auth/oidc" && c.path !== "/auth/saml" && c.path !== "/auth/passkey" && c.path !== "/auth/me/login-approvals")).toEqual([
      { method: "POST", path: "/auth/login", body: { username: "alice", password: "pw-alice" }, auth: undefined },
      { method: "GET", path: "/me/accounts", body: undefined, auth: `Bearer ${token}` },
    ]);
    expect(calls.find((c) => c.path === "/auth/me/login-approvals")?.auth).toBe(`Bearer ${token}`);
    // Nothing of the token, nor of the password, in any storage of the browser.
    for (const store of [window.localStorage, window.sessionStorage]) {
      for (let i = 0; i < store.length; i++) {
        const value = store.getItem(store.key(i)!) ?? "";
        expect(value).not.toContain(token.split(".")[1]);
        expect(value).not.toContain("pw-alice");
      }
    }
    expect(document.cookie).toBe("");
    // The shell offers the portal's own destinations, and only those a lot delivered.
    const nav = screen.getByRole("navigation", { name: "Rubriques" });
    expect(nav.textContent).toContain("Accueil");
    expect(nav.textContent).toContain("Ressources");
    expect(nav.textContent).toContain("Sessions");
    expect(nav.textContent).toContain("Demandes");
    expect(nav.textContent).toContain("Approbations");
    // Delivered by ADR-0163 (a destination appears with the lot that delivers it, ADR-0075 § 9).
    expect(nav.textContent).toContain("Activité");
    expect(nav.textContent).toContain("Profil");
  });

  it("asks the one-time code a role requires, and sends it with the challenge", async () => {
    const { api, calls } = fakeApi({
      "POST /auth/login": { status: 401, body: { mfa: "required", challenge: "ch-1", factors: ["totp", "webauthn"] } },
      "POST /auth/mfa/verify": [{ status: 401, body: "invalid code" }, { body: { accessToken: token } }],
    });
    render(<App api={api} />);
    signIn();
    fireEvent.click(await screen.findByRole("tab", { name: "Code" })); // the key is offered first
    const code = await screen.findByLabelText("Code à usage unique");
    expect((screen.queryByLabelText("Mot de passe") as HTMLInputElement | null)).toBeNull();
    fireEvent.change(code, { target: { value: "000000" } });
    fireEvent.click(screen.getByRole("button", { name: "Valider" }));
    expect((await screen.findByRole("alert")).textContent).toBe("Second facteur refusé.");
    fireEvent.change(screen.getByLabelText("Code à usage unique"), { target: { value: "123456" } });
    fireEvent.click(screen.getByRole("button", { name: "Valider" }));
    expect(await screen.findByRole("heading", { name: "Mon espace" })).toBeTruthy();
    expect(calls.filter((c) => c.path === "/auth/mfa/verify").map((c) => c.body)).toEqual([
      { challenge: "ch-1", code: "000000" },
      { challenge: "ch-1", code: "123456" },
    ]);
  });

  it.each([
    [{ status: 401, body: { mfa: "required", challenge: "ch", factors: ["future-factor"] } }, /^Identifiant ou mot de passe refusé\.$/], // a factor no client knows
    [{ status: 401, body: "invalid credentials" }, /^Identifiant ou mot de passe refusé\.$/],
    [{ status: 429, body: "slow down" }, /Trop de tentatives/],
    [{ status: 502, body: "upstream unavailable at 10.0.0.3" }, /ne répond pas/],
  ])("says why a login did not succeed, in its own words: %j", async (answer, why) => {
    const { api } = fakeApi({ "POST /auth/login": answer });
    render(<App api={api} />);
    signIn();
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toMatch(why);
    expect(alert.textContent).not.toMatch(/10\.0\.0\.3|invalid credentials|slow down/);
    expect((screen.getByLabelText("Mot de passe") as HTMLInputElement).value).toBe("");
    expect(screen.queryByRole("heading", { name: "Mon espace" })).toBeNull();
  });

  it("signs out: the token leaves the client, and the next request carries none", async () => {
    const { api, calls } = fakeApi({ "POST /auth/login": [{ body: { accessToken: token } }, { status: 401, body: "no" }] });
    render(<App api={api} />);
    signIn();
    await screen.findByRole("heading", { name: "Mon espace" });
    fireEvent.click(screen.getByRole("button", { name: "Se déconnecter" }));
    expect(await screen.findByRole("heading", { name: "Connexion au portail" })).toBeTruthy();
    signIn();
    await screen.findByRole("alert");
    expect(calls.filter((c) => c.path === "/auth/login")[1].auth).toBeUndefined();
  });



  it("translates the sign-in flow before authentication", () => {
    const { api } = fakeApi({});
    render(<App api={api} />);
    expect(screen.getByRole("heading", { name: "Connexion au portail" })).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Langue"), { target: { value: "en" } });
    expect(screen.getByRole("heading", { name: "Sign in to the portal" })).toBeTruthy();
    expect(screen.getByLabelText("Username")).toBeTruthy();
    expect(screen.getByLabelText("Language")).toBeTruthy();
  });

  it("changes every visible portal label without reloading the authenticated route", async () => {
    const { api } = fakeApi({ "POST /auth/login": { body: { accessToken: token } }, "GET /me/accounts": { body: { accounts: [], truncated: false } } });
    render(<App api={api} />);
    signIn();
    await screen.findByRole("heading", { name: "Mon espace" });
    fireEvent.change(screen.getByLabelText("Langue"), { target: { value: "en" } });
    expect(await screen.findByRole("heading", { name: "My workspace", level: 1 })).toBeTruthy();
    expect(screen.getByRole("navigation", { name: "Sections" }).textContent).toContain("Resources");
    expect(screen.getByLabelText("Language")).toBeTruthy();
    expect(document.documentElement.lang).toBe("en");
    expect(window.localStorage.getItem("openbastion.user-portal.language.v1")).toBe("en");
  });

  it("uses real browser URLs for portal navigation", async () => {
    window.history.replaceState({}, "", "/portal/");
    const { api } = fakeApi({ "POST /auth/login": { body: { accessToken: token } }, "GET /me/accounts": { body: { accounts: [], truncated: false } } });
    render(<BrowserApp api={api} />);
    signIn();
    await screen.findByRole("heading", { name: "Mon espace" });
    fireEvent.click(screen.getByText("Ressources"));
    await screen.findByRole("heading", { name: "Mes ressources" });
    expect(window.location.pathname).toBe("/portal/resources");
    window.history.replaceState({}, "", "/portal/");
  });

  it("restores the address a visitor asked for once the sign-in form is done", async () => {
    // The token lives in memory only: a shared link always passes through the form, and the page
    // asked for is the one that opens (ADR-0137, ADR-0183).
    const { api } = fakeApi({
      "POST /auth/login": { body: { accessToken: token } },
      "GET /me/accounts": { body: { accounts: [], truncated: false } },
      "GET /me/sessions?limit=50&status=pending_approval": { body: { sessions: [], next: "" } },
      "GET /me/sessions?limit=50&status=active": { body: { sessions: [], next: "" } },
    });
    render(<App api={api} location={{ pathname: "/portal/notifications", search: "", hash: "" } as Location} />);
    signIn();
    expect(await screen.findByRole("heading", { name: "Notifications", level: 1 })).toBeTruthy();
  });

  it("applies the theme chosen, keeps only that preference, and follows the system by default", async () => {
    const { api } = fakeApi({ "POST /auth/login": { body: { accessToken: token } } });
    render(<App api={api} />);
    signIn();
    await screen.findByRole("heading", { name: "Mon espace" });
    expect(document.documentElement.dataset.theme).toBe("light"); // jsdom has no dark preference
    await act(async () => { fireEvent.change(screen.getByLabelText("Thème"), { target: { value: "dark" } }); });
    await waitFor(() => expect(document.documentElement.dataset.theme).toBe("dark"));
    expect(window.localStorage.getItem("openbastion.portal.theme")).toBe("dark");
    expect(window.localStorage.length).toBe(1);
  });

  it("opens the portal's navigation from the phone's bar, gives the focus back on Escape, and closes it on a destination", async () => {
    const { api } = fakeApi({ "POST /auth/login": { body: { accessToken: token } }, "GET /me/accounts": { body: { accounts: [], truncated: false } } });
    render(<App api={api} />);
    signIn();
    await screen.findByRole("heading", { name: "Mon espace" });
    // Below 761 px the shared sidebar is a drawer (AppSidebar): without this control the portal's
    // destinations cannot be reached at all on a phone.
    const open = screen.getByRole("button", { name: "Ouvrir la navigation" });
    expect(open.getAttribute("aria-expanded")).toBe("false");
    expect(open.getAttribute("aria-controls")).toBe("portal-navigation");
    fireEvent.click(open);
    const drawer = screen.getByRole("dialog", { name: "Navigation du portail" });
    expect(drawer.getAttribute("aria-modal")).toBe("true");
    // The focus moves in with the drawer (AppMobileNavigation), onto its first interactive control:
    // the first destination. The brand's collapse toggle is excluded from that cycle.
    const firstDestination = within(within(drawer).getByRole("navigation", { name: "Rubriques" })).getAllByRole("button")[0];
    expect(document.activeElement).toBe(firstDestination);
    expect(firstDestination.textContent).toContain("Accueil");
    expect(screen.getByRole("main").hasAttribute("inert")).toBe(true);
    expect(screen.getByRole("button", { name: "Fermer la navigation" }).getAttribute("aria-expanded")).toBe("true");
    fireEvent.keyDown(document, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.activeElement).toBe(open);
    // A destination closes the drawer and renders its screen.
    fireEvent.click(open);
    fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Ressources"));
    await screen.findByRole("heading", { name: "Mes ressources" });
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("offers the AGPL source and licence in the connected shell's footer (ADR-0167, family 19)", async () => {
    const { api } = fakeApi({ "POST /auth/login": { body: { accessToken: token } }, "GET /me/accounts": { body: { accounts: [], truncated: false } } });
    render(<App api={api} />);
    signIn();
    await screen.findByRole("heading", { name: "Mon espace" });
    // The Admin UI's footer (LegalNotice), in the portal's own words: a signed-in user reads the
    // offer of source where the Admin UI shows it, not only on the sign-in page's brand panel.
    const footer = screen.getByRole("contentinfo", { name: "Informations légales" });
    expect(footer.textContent).toContain("GNU Affero General Public License v3.0");
    expect(footer.parentElement?.getAttribute("data-slot")).toBe("app-workspace");
    expect(within(footer).getByRole("link", { name: /Code source/ }).getAttribute("href")).toContain("github.com/openbastion/openbastion");
    expect(within(footer).getByRole("link", { name: "Texte de la licence" }).getAttribute("href")).toContain("/LICENSE");
  });
});

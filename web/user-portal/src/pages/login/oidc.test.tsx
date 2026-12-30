import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { Api } from "../../shared/api";
import { Login } from "./Login";
import { FederatedCallback } from "./FederatedCallback";

// ADR-0169: the portal offers the providers that have a portal return URL, opens the attempt for
// the portal, and finishes it on its own return page.

type Route = { status?: number; body?: unknown };

function fakeApi(routes: Record<string, Route>) {
  const calls: { path: string; body?: unknown }[] = [];
  const api = new Api(async (input, init) => {
    if ((init?.method ?? "GET") !== "GET") calls.push({ path: input, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    const r = routes[`${init?.method ?? "GET"} ${input}`];
    if (!r) return new Response("not found", { status: 404 });
    return new Response(JSON.stringify(r.body ?? {}), { status: r.status ?? 200 });
  });
  return { api, calls };
}

// ADR-0243 rule 6: the secret this tab keeps, and what a start carries of it.
const tabKey = "openbastion.federated-login";
const challenge = expect.stringMatching(/^[A-Za-z0-9_-]{43}$/);
beforeEach(() => sessionStorage.setItem(tabKey, "tab-secret"));
afterEach(() => sessionStorage.clear());

const listing = {
  enabled: true,
  providers: [
    { id: "corp", label: "Corp", applications: ["admin-ui", "user-portal"] },
    { id: "partner", label: "Partner", applications: ["admin-ui"] },
    { id: "old", label: "Old" },
    { id: "odd", label: "Odd", applications: "user-portal" },
  ],
};

describe("portal federated login (ADR-0169)", () => {
  it("offers only the providers whose applications name the portal, and opens the attempt for the portal", async () => {
    const navigate = vi.fn();
    const { api, calls } = fakeApi({
      "GET /auth/oidc": { body: listing },
      "POST /auth/oidc/start": { body: { authorizationUrl: "https://idp.example/authorize?state=s" } },
    });
    render(<Login api={api} onToken={() => {}} navigate={navigate} />);
    const corp = await screen.findByRole("button", { name: "Se connecter avec Corp" });
    for (const name of ["Partner", "Old", "Odd"]) expect(screen.queryByRole("button", { name: `Se connecter avec ${name}` })).toBeNull();
    expect(screen.getByText("ou avec votre compte")).toBeTruthy();
    fireEvent.click(corp);
    await waitFor(() => expect(navigate).toHaveBeenCalledWith("https://idp.example/authorize?state=s"));
    expect(calls).toEqual([{ path: "/auth/oidc/start", body: { provider: "corp", application: "user-portal", browserChallenge: challenge } }]);
  });

  it("orients the identifier to the portal's provider of its domain, with a login hint (ADR-0180)", async () => {
    const navigate = vi.fn();
    const { api, calls } = fakeApi({
      "GET /auth/oidc": { body: listing },
      "POST /auth/discover": { body: { method: "oidc", provider: "corp" } },
      "POST /auth/oidc/start": { body: { authorizationUrl: "https://idp.example/authorize?state=s" } },
    });
    render(<Login api={api} onToken={() => {}} navigate={navigate} />);
    await screen.findByRole("button", { name: "Se connecter avec Corp" });
    fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice@example.com" } });
    fireEvent.click(screen.getByText("Continuer"));
    await waitFor(() => expect(navigate).toHaveBeenCalledWith("https://idp.example/authorize?state=s"));
    expect(calls).toEqual([
      { path: "/auth/discover", body: { identifier: "alice@example.com", application: "user-portal" } },
      { path: "/auth/oidc/start", body: { provider: "corp", application: "user-portal", loginHint: "alice@example.com", browserChallenge: challenge } },
    ]);
  });

  it("asks for the password when the domain is no provider's (ADR-0180)", async () => {
    const navigate = vi.fn();
    const { api, calls } = fakeApi({ "GET /auth/oidc": { body: listing }, "POST /auth/discover": { body: { method: "password" } } });
    render(<Login api={api} onToken={() => {}} navigate={navigate} />);
    await screen.findByRole("button", { name: "Se connecter avec Corp" });
    fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice@elsewhere.example" } });
    fireEvent.click(screen.getByText("Continuer"));
    expect(await screen.findByLabelText("Mot de passe")).toBeTruthy();
    expect(calls.map((c) => c.path)).toEqual(["/auth/discover"]);
    expect(navigate).not.toHaveBeenCalled();
  });

  it("offers nothing when the server does not list applications, or refuses the listing", async () => {
    const cases: Record<string, Route>[] = [{ "GET /auth/oidc": { body: { enabled: true, providers: [{ id: "corp", label: "Corp" }] } } }, { "GET /auth/oidc": { status: 503 } }, {}];
    for (const routes of cases) {
      const { api } = fakeApi({ ...routes, "GET /auth/ldap": { body: { enabled: false } } });
      const { unmount } = render(<Login api={api} onToken={() => {}} navigate={() => {}} />);
      await screen.findByLabelText("Identifiant");
      await new Promise((r) => setTimeout(r, 0));
      expect(screen.queryByRole("button", { name: /Se connecter avec/ })).toBeNull();
      unmount();
    }
  });

  it("says a refused start in the portal's words, and stays on the page", async () => {
    const navigate = vi.fn();
    const { api } = fakeApi({ "GET /auth/oidc": { body: listing }, "POST /auth/oidc/start": { status: 404, body: "not offered" } });
    render(<Login api={api} onToken={() => {}} navigate={navigate} />);
    fireEvent.click(await screen.findByRole("button", { name: "Se connecter avec Corp" }));
    expect((await screen.findByRole("alert")).textContent).toBe("Le fournisseur d'identité n'a pas pu être joint. Réessayez plus tard.");
    expect(navigate).not.toHaveBeenCalled();
  });
});

describe("portal OIDC return page (ADR-0169 § 4)", () => {
  const at = (search: string) => ({ pathname: "/portal/oidc/callback", search }) as Location;

  it("wipes code and state from the history first, then sends them once, for the portal", async () => {
    const replace = vi.spyOn(window.history, "replaceState");
    const onToken = vi.fn();
    const { api, calls } = fakeApi({ "POST /auth/oidc/callback": { body: { accessToken: "tok" } } });
    render(<FederatedCallback api={api} onToken={onToken} location={at("?code=c1&state=s1")} />);
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("tok"));
    expect(replace).toHaveBeenCalledWith(null, "", "/portal/");
    expect(replace.mock.invocationCallOrder[0]).toBeLessThan(Math.min(...onToken.mock.invocationCallOrder));
    expect(calls).toEqual([{ path: "/auth/oidc/callback", body: { code: "c1", state: "s1", application: "user-portal", browserSecret: "tab-secret" } }]);
    replace.mockRestore();
  });

  it("sends nothing for a login another tab, or another person, began (ADR-0243)", async () => {
    sessionStorage.clear();
    const onToken = vi.fn();
    const { api, calls } = fakeApi({ "POST /auth/oidc/callback": { body: { accessToken: "attacker" } } });
    render(<FederatedCallback api={api} onToken={onToken} location={at("?code=c1&state=s1")} />);
    expect((await screen.findByRole("alert")).textContent).toBe("Cette connexion n'a pas été commencée dans cet onglet. Recommencez ici.");
    expect(calls).toEqual([]);
    expect(onToken).not.toHaveBeenCalled();
  });

  it("sends nothing when the provider refused or the return is incomplete", async () => {
    for (const [search, said] of [
      ["?error=access_denied&state=s1", "Le fournisseur a refusé la connexion."],
      ["?code=c1", "Le retour du fournisseur est incomplet."],
    ]) {
      const { api, calls } = fakeApi({});
      const { unmount } = render(<FederatedCallback api={api} onToken={() => {}} location={at(search)} />);
      expect((await screen.findByRole("alert")).textContent).toBe(said);
      expect(calls).toEqual([]);
      unmount();
    }
  });

  it("says a refused callback without the API's detail, and offers to start again", async () => {
    const { api } = fakeApi({ "POST /auth/oidc/callback": { status: 401, body: "the attempt was started for admin-ui" } });
    render(<FederatedCallback api={api} onToken={() => {}} location={at("?code=c1&state=s1")} />);
    expect((await screen.findByRole("alert")).textContent).toBe("Connexion refusée. Recommencez depuis la page de connexion du portail.");
    expect(screen.getByRole("link", { name: "Recommencer" }).getAttribute("href")).toBe("/portal/");
  });
});

describe("the portal's routing of the return (ADR-0169)", () => {
  it("shows the return page at /portal/oidc/callback, the login elsewhere", async () => {
    const { App } = await import("../../app/App");
    const { api, calls } = fakeApi({ "POST /auth/oidc/callback": { status: 401 } });
    const { unmount } = render(<App api={api} location={{ pathname: "/portal/oidc/callback", search: "?code=c&state=s" } as Location} />);
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByLabelText("Identifiant")).toBeNull();
    expect(calls).toEqual([{ path: "/auth/oidc/callback", body: { code: "c", state: "s", application: "user-portal", browserSecret: "tab-secret" } }]);
    unmount();
    render(<App api={fakeApi({}).api} location={{ pathname: "/portal/", search: "?code=c&state=s" } as Location} />);
    expect(await screen.findByLabelText("Identifiant")).toBeTruthy();
  });
});

describe("a login with a SAML provider, from the portal (ADR-0243)", () => {
  const at = (search: string) => ({ pathname: "/portal/saml/callback", search }) as Location;

  it("offers only those of the portal, and opens the login for the portal", async () => {
    const navigate = vi.fn();
    const { api, calls } = fakeApi({ "GET /auth/saml": { body: listing }, "POST /auth/saml/start": { body: { authorizationUrl: "https://idp.example/sso" } } });
    render(<Login api={api} onToken={() => {}} navigate={navigate} />);
    fireEvent.click(await screen.findByRole("button", { name: "Se connecter avec Corp" }));
    expect(screen.queryByRole("button", { name: "Se connecter avec Partner" })).toBeNull();
    await waitFor(() => expect(navigate).toHaveBeenCalledWith("https://idp.example/sso"));
    expect(calls).toEqual([{ path: "/auth/saml/start", body: { provider: "corp", application: "user-portal", browserChallenge: challenge } }]);
  });

  it("finishes at /portal/saml/callback, for the portal, with the tab's secret", async () => {
    const { App } = await import("../../app/App");
    const { api, calls } = fakeApi({ "POST /auth/saml/finish": { status: 401 } });
    render(<App api={api} location={{ pathname: "/portal/saml/callback", search: "?code=c" } as Location} />);
    expect((await screen.findByRole("alert")).textContent).toContain("Connexion refusée");
    expect(calls).toEqual([{ path: "/auth/saml/finish", body: { code: "c", application: "user-portal", browserSecret: "tab-secret" } }]);
  });

  it.each([
    ["?error=no_role", "aucun de vos groupes"],
    ["?error=refused&code=c&state=s", "refusé la connexion"],
    ["?error=refused", "refusé la connexion"],
    ["", "incomplet"],
  ])("says why at %s, and sends nothing", async (search, says) => {
    const { api, calls } = fakeApi({});
    render(<FederatedCallback api={api} onToken={() => {}} location={at(search)} protocol="saml" />);
    expect((await screen.findByRole("alert")).textContent).toContain(says);
    expect(calls).toHaveLength(0);
  });

  it("says that the service is unavailable, not that the provider refused", async () => {
    const { api } = fakeApi({});
    render(<FederatedCallback api={api} onToken={() => {}} location={at("?error=unavailable")} protocol="saml" />);
    expect((await screen.findByRole("alert")).textContent).not.toContain("refusé");
  });

  it("sends nothing for a login another tab began", async () => {
    sessionStorage.clear();
    const { api, calls } = fakeApi({ "POST /auth/saml/finish": { body: { accessToken: "attacker" } } });
    render(<FederatedCallback api={api} onToken={() => {}} location={at("?code=c")} protocol="saml" />);
    expect((await screen.findByRole("alert")).textContent).toContain("pas été commencée dans cet onglet");
    expect(calls).toHaveLength(0);
  });
});

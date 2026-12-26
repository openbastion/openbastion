import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../shared/api";
import { App } from "../app/App";
import { changeLanguage } from "../shared/i18n/language";

// The portal's objects at their own addresses (ADR-0137, ADR-0183): a resource, a request, a
// session, the notifications and the two security screens. Each is opened by URL — the tests never
// click their way there — so a deep link is what is proven, not a rendering.

type Answer = { status?: number; body?: unknown };
type Call = { method: string; path: string; body?: unknown };

// The activity route carries a period in its query: it is matched by prefix, the others exactly.
function fakeApi(routes: Record<string, Answer>, prefixes: Record<string, Answer> = {}) {
  const calls: Call[] = [];
  const api = new Api(async (input, init) => {
    const method = init?.method ?? "GET";
    calls.push({ method, path: input, body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined });
    const exact = routes[`${method} ${input}`];
    const byPrefix = Object.entries(prefixes).find(([key]) => `${method} ${input}`.startsWith(key))?.[1];
    const r = exact ?? byPrefix;
    if (!r) return new Response("not found", { status: 404 });
    return new Response(r.body === undefined ? "" : typeof r.body === "string" ? r.body : JSON.stringify(r.body), { status: r.status ?? 200 });
  });
  return { api, calls };
}

const enc = (o: unknown) => btoa(JSON.stringify(o)).replace(/=+$/, "").replace(/\+/g, "-").replace(/\//g, "_");
const token = `${enc({ alg: "HS256" })}.${enc({ sub: "u_alice", username: "alice", roles: ["dba"], exp: 9999999999 })}.sig`;
const inAnHour = new Date(Date.now() + 3600_000).toISOString();
const inFiveMinutes = new Date(Date.now() + 300_000).toISOString();

const accounts = { accounts: [{ id: "acc_db", name: "Base de prod", protocol: "ssh", approvalRequired: false }], truncated: false };

const session = (over: Record<string, unknown> = {}) => ({
  id: "s1", status: "active", protocol: "ssh", requestedBy: "u_alice", privilegedAccountId: "acc_db",
  justification: "Migration de la base", breakGlass: false, approvalRequired: false,
  createdAt: "2026-12-20T09:00:00Z", expiresAt: inAnHour, ...over,
});

const profile = {
  id: "u_alice", username: "alice", displayName: "Alice A.", identitySource: "local", roles: ["dba"],
  mfa: { totp: true, securityKeys: [{ createdAt: "2026-10-01T09:00:00Z" }] },
};

function openAt(pathname: string, routes: Record<string, Answer>, prefixes: Record<string, Answer> = {}) {
  const fake = fakeApi({
    "POST /auth/login": { body: { accessToken: token } },
    "GET /me/accounts": { body: accounts },
    ...routes,
  }, prefixes);
  render(<App api={fake.api} location={{ pathname, search: "", hash: "" } as Location} />);
  fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice" } });
  fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
  fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
  fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
  return fake;
}

const noSessions = { body: { sessions: [], next: "" } };

afterEach(() => {
  cleanup();
  changeLanguage("fr");
  window.localStorage.clear();
});

describe("User Portal — one resource at its own address", () => {
  it("shows what the catalogue exposes, its conditions, and leads to the request", async () => {
    const { calls } = openAt("/portal/resources/acc_db", {
      "GET /me/sessions?limit=50&status=active": noSessions,
      "GET /me/sessions?limit=50&status=pending_approval": noSessions,
    });
    expect(await screen.findByRole("heading", { name: "Base de prod", level: 1 })).toBeTruthy();
    expect(screen.getByText("acc_db")).toBeTruthy();
    expect(screen.getByText("SSH")).toBeTruthy();
    expect(screen.getByText("Aucune")).toBeTruthy(); // no approval required, as the API said
    expect(screen.getByText(/Aucune approbation n'est demandée/)).toBeTruthy();
    // What the portal does not know is said, not guessed: no target, no policy detail.
    expect(screen.getByText(/décidées par le serveur à chaque demande/)).toBeTruthy();
    fireEvent.click(await screen.findByRole("button", { name: "Demander un accès" }));
    expect(await screen.findByRole("heading", { name: "Demander un accès", level: 1 })).toBeTruthy();
    expect((screen.getByLabelText("Compte") as HTMLSelectElement).value).toBe("acc_db");
    expect(calls.filter((c) => c.method !== "GET" && c.path !== "/auth/login")).toEqual([]);
  });

  it("does not describe a resource that is not in the catalogue", async () => {
    openAt("/portal/resources/acc_unknown", {});
    expect(await screen.findByText(/ne figure pas dans votre catalogue/)).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "acc_unknown", level: 1 })).toBeNull();
  });

  it("offers the session already open on the resource", async () => {
    openAt("/portal/resources/acc_db", {
      "GET /me/sessions?limit=50&status=active": { body: { sessions: [session()], next: "" } },
      "GET /me/sessions?limit=50&status=pending_approval": noSessions,
    });
    expect(await screen.findByText("Une session est ouverte sur cette ressource.")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Se connecter à la session sur Base de prod" })).toBeTruthy();
  });
});

describe("User Portal — one request at its own address", () => {
  it("reads the caller's own request and shows the steps the API returned", async () => {
    openAt("/portal/requests/req1", {
      "GET /sessions/req1": { body: session({ id: "req1", status: "pending_approval", approvalRequired: true, ticket: "CHG-42", decidedAt: undefined }) },
    });
    expect(await screen.findByRole("heading", { name: "Suivi de la demande", level: 1 })).toBeTruthy();
    expect(await screen.findByText("En attente d'approbation")).toBeTruthy();
    expect(screen.getByText("Migration de la base")).toBeTruthy();
    expect(screen.getByText("CHG-42")).toBeTruthy();
    const steps = screen.getByRole("list", { name: /Étapes de la demande req1/ });
    expect(within(steps).getByText("Demande enregistrée")).toBeTruthy();
    expect(within(steps).getByText(/En attente/)).toBeTruthy();
  });

  it("says who opened a session for the caller, on the request and on the session (ADR-0207)", async () => {
    for (const path of ["/portal/requests/s1", "/portal/sessions/s1"]) {
      for (const over of [{ requestedBy: "u_admin", onBehalfOf: "u_alice" }, {}]) {
        openAt(path, { "GET /sessions/s1": { body: session(over) } });
        expect(await screen.findByText("Migration de la base")).toBeTruthy();
        expect(Boolean(screen.queryByText("Ouverte par un administrateur"))).toBe("onBehalfOf" in over);
        expect(screen.queryByText("Ouverte pour vous par")?.nextElementSibling?.textContent).toBe("onBehalfOf" in over ? "u_admin" : undefined);
        cleanup();
      }
    }
  });

  it("refuses a request that belongs to someone else, even when the server answered", async () => {
    openAt("/portal/requests/req2", { "GET /sessions/req2": { body: session({ id: "req2", requestedBy: "u_bob" }) } });
    expect(await screen.findByText(/introuvable, ou ne vous appartient pas/)).toBeTruthy();
    expect(document.body.textContent).not.toContain("Migration de la base");
  });

  it("says nothing of a request the server refused (403)", async () => {
    openAt("/portal/requests/req3", { "GET /sessions/req3": { status: 403, body: "forbidden" } });
    expect(await screen.findByText(/introuvable, ou ne vous appartient pas/)).toBeTruthy();
  });
});

describe("User Portal — one session at its own address", () => {
  it("shows the session, its timeline, and only the caller's own audit events on it", async () => {
    openAt("/portal/sessions/s1", { "GET /sessions/s1": { body: session() } }, {
      "GET /me/activity": {
        body: {
          from: "2026-11-21T00:00:00Z", to: "2026-12-21T00:00:00Z", asOf: "2026-12-21T00:00:10Z", truncated: false,
          events: [
            { id: "e1", at: "2026-12-20T09:00:00Z", action: "session.create", result: "success", resourceType: "session", resourceId: "s1" },
            { id: "e2", at: "2026-12-20T08:00:00Z", action: "auth.login", result: "success", resourceType: "user", resourceId: "u_alice" },
          ],
        },
      },
    });
    expect(await screen.findByRole("heading", { name: "Détail de la session", level: 1 })).toBeTruthy();
    expect(await screen.findByText("Active")).toBeTruthy();
    expect(screen.getByText("Migration de la base")).toBeTruthy();
    const events = await screen.findByText("session.create");
    expect(events).toBeTruthy();
    expect(screen.queryByText("auth.login")).toBeNull(); // not an event of this session
    expect(await screen.findByText(/Relire l'enregistrement/)).toBeTruthy();
  });

  it("says the audit events are unreadable rather than showing a partial list", async () => {
    openAt("/portal/sessions/s1", { "GET /sessions/s1": { body: session() }, "GET /me/activity": { status: 503, body: "audit unavailable" } });
    expect(await screen.findByText("Vos événements d'audit ne peuvent pas être lus pour l'instant.")).toBeTruthy();
  });
});

describe("User Portal — notifications", () => {
  it("gathers pending requests, sessions ending soon and open sessions", async () => {
    openAt("/portal/notifications", {
      "GET /me/sessions?limit=50&status=pending_approval": { body: { sessions: [session({ id: "req1", status: "pending_approval" })], next: "" } },
      "GET /me/sessions?limit=50&status=active": { body: { sessions: [session({ id: "s1", expiresAt: inFiveMinutes }), session({ id: "s2", expiresAt: inAnHour })], next: "" } },
    });
    expect(await screen.findByRole("heading", { name: "Notifications", level: 1 })).toBeTruthy();
    expect(await screen.findByText("Sessions qui s'achèvent bientôt")).toBeTruthy();
    const soon = screen.getByText("Sessions qui s'achèvent bientôt").closest("div")!;
    expect(within(soon).getAllByRole("listitem")).toHaveLength(1); // only the session ending within 15 minutes
    expect(screen.getByText("Demandes en attente d'une décision")).toBeTruthy();
    expect(screen.getByText("Sessions en cours")).toBeTruthy();
    fireEvent.click(within(soon).getByRole("button", { name: "Base de prod" }));
    expect(await screen.findByRole("heading", { name: "Détail de la session", level: 1 })).toBeTruthy();
  });

  it("says when nothing needs attention", async () => {
    openAt("/portal/notifications", {
      "GET /me/sessions?limit=50&status=pending_approval": noSessions,
      "GET /me/sessions?limit=50&status=active": noSessions,
    });
    expect(await screen.findByText(/Rien ne demande votre attention/)).toBeTruthy();
  });
});

describe("User Portal — security at its own address", () => {
  it("shows the second factor, then its factors and its devices", async () => {
    openAt("/portal/security", { "GET /me/profile": { body: profile }, "GET /auth/me/devices": { body: { devices: [] } } });
    expect(await screen.findByRole("heading", { name: "Sécurité", level: 1 })).toBeTruthy();
    expect(await screen.findByText("Configurée")).toBeTruthy();
    fireEvent.click(await screen.findByRole("button", { name: "Voir mes facteurs" }));
    expect(await screen.findByRole("heading", { name: "MFA et second facteur", level: 1 })).toBeTruthy();
    expect(screen.getByText(/Un facteur s'enrôle avec le code/)).toBeTruthy();
    fireEvent.click(await screen.findByRole("button", { name: "Gérer mes appareils" }));
    expect(await screen.findByRole("heading", { name: "Appareils de confiance", level: 1 })).toBeTruthy();
  });

  it("offers the two account sections in the navigation, and only those the portal delivers", async () => {
    openAt("/portal/security", { "GET /me/profile": { body: profile }, "GET /auth/me/devices": { body: { devices: [] } } });
    await screen.findByRole("heading", { name: "Sécurité", level: 1 });
    const nav = screen.getByRole("navigation", { name: "Rubriques" });
    expect(nav.textContent).toContain("Espace personnel");
    expect(nav.textContent).toContain("Mon compte");
    expect(nav.textContent).toContain("Notifications");
    expect(nav.textContent).toContain("Sécurité");
    await waitFor(() => expect(screen.getByRole("navigation", { name: "Rubriques" }).textContent).toContain("Profil"));
  });
});

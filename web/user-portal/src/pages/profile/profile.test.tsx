import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../../shared/api";
import { App } from "../../app/App";
import { validProfile } from "./profile";
import { validDevices } from "./devices";

// UP-06, profile (ADR-0163 § 4): GET /me/profile, read strictly, read-only.

type Answer = { status?: number; body?: unknown; fail?: boolean };
type Call = { method: string; path: string; body?: unknown };

function fakeApi(routes: Record<string, Answer>) {
  const calls: Call[] = [];
  const api = new Api(async (input, init) => {
    const method = init?.method ?? "GET";
    calls.push({ method, path: input, body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined });
    const r = routes[`${method} ${input}`];
    if (!r) return new Response("not found", { status: 404 });
    if (r.fail) throw new TypeError("Failed to fetch");
    // A 204 carries no body at all: a Response refuses even an empty one.
    if (r.status === 204) return new Response(null, { status: 204 });
    return new Response(r.body === undefined ? "" : typeof r.body === "string" ? r.body : JSON.stringify(r.body), { status: r.status ?? 200 });
  });
  return { api, calls };
}

const enc = (o: unknown) => btoa(JSON.stringify(o)).replace(/=+$/, "").replace(/\+/g, "-").replace(/\//g, "_");
const token = `${enc({ alg: "HS256" })}.${enc({ sub: "u_alice", username: "alice", roles: ["dba"], exp: 9999999999 })}.sig`;

const profile = (over: Record<string, unknown> = {}) => ({
  id: "u_alice", username: "alice", displayName: "Alice A.", identitySource: "oidc", roles: ["dba", "auditor"],
  mfa: { totp: true, securityKeys: [{ createdAt: "2026-10-01T09:00:00Z", lastUsedAt: "2026-12-04T08:30:00Z" }, { createdAt: "2026-11-20T10:00:00Z" }] },
  ...over,
});

const keyA = "k_AAAAAAAAAAAAAAAAAAAAAA";
const keyB = "k_BBBBBBBBBBBBBBBBBBBBBB";
const devices = (first = "YubiKey du bureau") => ({
  devices: [
    { id: keyA, kind: "security-key", name: first, createdAt: "2026-10-01T09:00:00Z", lastUsedAt: "2026-12-04T08:30:00Z" },
    { id: keyB, kind: "security-key", name: "", createdAt: "2026-11-20T10:00:00Z" },
  ],
});

async function openProfile(answer: Answer, more: Record<string, Answer> = {}) {
  const fake = fakeApi({ "POST /auth/login": { body: { accessToken: token } }, "GET /me/accounts": { body: { accounts: [], truncated: false } }, "GET /me/profile": answer, "GET /auth/me/devices": { body: devices() }, ...more });
  render(<App api={fake.api} />);
  fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice" } });
  fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
  fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
  fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
  await screen.findByRole("heading", { name: "Mon espace" });
  fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Profil"));
  await screen.findByRole("heading", { name: "Mon profil" });
  return fake;
}

describe("User Portal — UP-06, profile", () => {
  it("shows the identity, the roles and the second factor, and offers no gesture but naming a key", async () => {
    const { calls } = await openProfile({ body: profile() });
    await screen.findByText("Alice A.");
    expect(screen.getByText("Fournisseur d'identité (OIDC)")).toBeTruthy();
    expect(screen.getByText("auditor")).toBeTruthy();
    expect(screen.getByText("Configurée")).toBeTruthy();
    expect(screen.getByText("2 clés")).toBeTruthy();
    const keyRows = within(await screen.findByRole("table")).getAllByRole("row").slice(1);
    expect(keyRows).toHaveLength(2);
    expect(keyRows[0].textContent).toContain("YubiKey du bureau");
    expect(keyRows[1].textContent).toContain("Clé 2"); // no name: the key's rank
    expect(keyRows[0].querySelectorAll("time")[1]?.getAttribute("dateTime")).toBe("2026-12-04T08:30:00Z");
    expect(keyRows[1].textContent).toContain("Jamais utilisée");
    expect(screen.getByText(/nommer vos clés/)).toBeTruthy();
    // No gesture on a factor but naming a key: « Actualiser », and « Renommer » for each key.
    const section = screen.getByRole("heading", { name: "Mon profil" }).closest("section")!;
    expect(within(section).getAllByRole("button").map((b) => b.textContent)).toEqual(["Actualiser", "Renommer", "Renommer"]);
    expect(calls.filter((c) => c.method !== "GET" && c.path !== "/auth/login")).toEqual([]);
    expect(calls.filter((c) => c.path === "/me/profile").map((c) => c.method)).toEqual(["GET"]);
  });

  it("says when no second factor protects the account", async () => {
    await openProfile({ body: profile({ identitySource: "local", roles: [], mfa: { totp: false, securityKeys: [] } }) });
    await screen.findByText("Non configurée");
    expect(screen.getByText("Aucune")).toBeTruthy();
    expect(screen.getByText("aucun")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("names a key: the name as typed goes to its own key, and the list is read again (ADR-0175)", async () => {
    const { calls } = await openProfile({ body: profile() }, { [`PATCH /auth/me/devices/${keyB}`]: { status: 204 } });
    fireEvent.click(await screen.findByRole("button", { name: "Renommer Clé 2" }));
    const field = screen.getByLabelText("Nouveau nom (64 caractères au plus)") as HTMLInputElement;
    expect(field.maxLength).toBe(64);
    fireEvent.change(field, { target: { value: " Clé de secours " } });
    fireEvent.click(screen.getByRole("button", { name: "Enregistrer" }));
    await waitFor(() => expect(calls.filter((c) => c.path === "/auth/me/devices")).toHaveLength(2));
    expect(calls.filter((c) => c.method === "PATCH")).toEqual([{ method: "PATCH", path: `/auth/me/devices/${keyB}`, body: { name: " Clé de secours " } }]);
  });

  it("a name is text: markup in it is shown, never interpreted", async () => {
    await openProfile({ body: profile() }, { "GET /auth/me/devices": { body: devices("<img src=x onerror=alert(1)>") } });
    expect(await screen.findByText("<img src=x onerror=alert(1)>")).toBeTruthy();
    expect(document.querySelector("img[src=x]")).toBeNull();
  });

  for (const [status, message] of [
    [400, /Ce nom n'est pas accepté/],
    [404, /Cette clé n'existe plus/],
    [503, /ne peut pas être renommée pour l'instant/],
  ] as const) {
    it(`says why a rename is refused (${status})`, async () => {
      await openProfile({ body: profile() }, { [`PATCH /auth/me/devices/${keyA}`]: { status, body: "refused" } });
      fireEvent.click(await screen.findByRole("button", { name: "Renommer YubiKey du bureau" }));
      fireEvent.change(screen.getByLabelText("Nouveau nom (64 caractères au plus)"), { target: { value: "x" } });
      fireEvent.click(screen.getByRole("button", { name: "Enregistrer" }));
      expect(await screen.findByText(message)).toBeTruthy();
    });
  }

  it("a list out of contract is not shown, and the profile stays", async () => {
    await openProfile({ body: profile() }, { "GET /auth/me/devices": { body: { devices: [{ id: "credential-1", kind: "security-key", name: "x", createdAt: "2026-10-01T09:00:00Z" }] } } });
    expect(await screen.findByText(/Vos clés ne peuvent pas être lues/)).toBeTruthy();
    expect(screen.getByText("Alice A.")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
  });

  for (const [name, answer, message] of [
    ["an expired token or a disabled account", { status: 401, body: "unauthorized" }, /Votre connexion a expiré/],
    ["an unavailable service", { status: 503, body: "profile unavailable" }, /ne peut pas être lu pour l'instant/],
    ["a network failure", { fail: true }, /ne peut pas être lu pour l'instant/],
    ["another user's profile", { body: profile({ id: "u_bob", username: "bob" }) }, /ne peut pas être lu pour l'instant/],
  ] as const) {
    it(`says what happened on ${name}, and shows no profile`, async () => {
      await openProfile(answer as Answer);
      expect(await screen.findByText(message)).toBeTruthy();
      await waitFor(() => expect(screen.queryByText("Identité")).toBeNull());
      expect(document.body.textContent).not.toContain("bob");
    });
  }
});

describe("validDevices", () => {
  it("accepts the contract", () => {
    expect(validDevices(devices())).toHaveLength(2);
    expect(validDevices({ devices: [] })).toEqual([]);
  });
  const d = (o: Record<string, unknown>) => ({ devices: [{ id: keyA, kind: "security-key", name: "", createdAt: "2026-10-01T09:00:00Z", ...o }] });
  const cases: Record<string, unknown> = {
    "an extra field": { ...devices(), userId: "u_bob" },
    "a credential identifier": d({ id: "Y3JlZGVudGlhbA" }),
    "a public key": d({ publicKey: "AAAA" }),
    "an unknown kind": d({ kind: "password" }),
    "no name": (({ name: _, ...r }) => ({ devices: [r] }))(d({}).devices[0]),
    "a name too long": d({ name: "é".repeat(65) }),
    "a bad date": d({ createdAt: "never" }),
    "the same key twice": { devices: [d({}).devices[0], d({}).devices[0]] },
    "33 keys": { devices: Array.from({ length: 33 }, (_, i) => d({ id: `k_${String(i).padStart(22, "A")}` }).devices[0]) },
  };
  for (const [name, v] of Object.entries(cases)) {
    it(`rejects ${name}`, () => expect(validDevices(v)).toBeNull());
  }
  it("64 characters are not 64 bytes", () => expect(validDevices(d({ name: "é".repeat(64) }))).toHaveLength(1));
});

describe("validProfile", () => {
  it("accepts the contract", () => {
    expect(validProfile(profile(), "u_alice")?.mfa.securityKeys).toHaveLength(2);
    expect(validProfile(profile({ displayName: "" }), "u_alice")?.displayName).toBe("");
  });
  const k = (o: Record<string, unknown>) => profile({ mfa: { totp: true, securityKeys: [o] } });
  const cases: Record<string, unknown> = {
    "another user": profile({ id: "u_bob" }),
    "an extra field": profile({ passwordHash: "x" }),
    "an odd source": profile({ identitySource: "saml" }),
    "an empty username": profile({ username: "" }),
    "an empty role": profile({ roles: [""] }),
    "roles not a list": profile({ roles: "dba" }),
    "no mfa": (({ mfa: _, ...r }) => r)(profile()),
    "totp not a boolean": profile({ mfa: { totp: "yes", securityKeys: [] } }),
    "an extra mfa field": profile({ mfa: { totp: true, securityKeys: [], secret: "x" } }),
    "a key identifier": k({ createdAt: "2026-10-01T09:00:00Z", keyId: "a2V5" }),
    "a key without a date": k({}),
    "a key with a bad last use": k({ createdAt: "2026-10-01T09:00:00Z", lastUsedAt: "never" }),
    "17 keys": profile({ mfa: { totp: false, securityKeys: Array.from({ length: 17 }, () => ({ createdAt: "2026-10-01T09:00:00Z" })) } }),
  };
  for (const [name, v] of Object.entries(cases)) {
    it(`rejects ${name}`, () => expect(validProfile(v, "u_alice")).toBeNull());
  }
});

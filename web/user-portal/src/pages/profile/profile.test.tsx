import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../../shared/api";
import { App } from "../../app/App";
import { validProfile } from "./profile";
import { readRecoveryCodes, validDevices } from "./devices";
import { validCodes, validProof } from "./recovery";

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
    { id: keyA, kind: "security-key", name: first, createdAt: "2026-10-01T09:00:00Z", lastUsedAt: "2026-12-04T08:30:00Z", backupEligible: false, backedUp: false },
    { id: keyB, kind: "security-key", name: "", createdAt: "2026-11-20T10:00:00Z", backupEligible: false, backedUp: false },
  ],
});

// The identity stays on "Profil"; the gestures on the second factor live under "Sécurité"
// (ADR-0137, ADR-0183), at their own addresses — the tests go there through the portal itself.
async function openProfile(answer: Answer, more: Record<string, Answer> = {}, at: "profile" | "devices" | "mfa" = "profile") {
  const fake = fakeApi({ "POST /auth/login": { body: { accessToken: token } }, "GET /me/accounts": { body: { accounts: [], truncated: false } }, "GET /me/profile": answer, "GET /auth/me/devices": { body: devices() }, ...more });
  render(<App api={fake.api} />);
  fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice" } });
  fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
  fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
  fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
  await screen.findByRole("heading", { name: "Mon espace" });
  fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Profil"));
  await screen.findByRole("heading", { name: "Mon profil" });
  if (at !== "profile") {
    fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Sécurité"));
    await screen.findByRole("heading", { name: "Sécurité" });
    fireEvent.click(screen.getByRole("button", { name: at === "devices" ? "Gérer mes appareils" : "Voir mes facteurs" }));
    await screen.findByRole("heading", { name: at === "devices" ? "Appareils de confiance" : "MFA et second facteur" });
  }
  return fake;
}

describe("User Portal — UP-06, profile", () => {
  it("shows the identity and the second factor, and opens the security screens that hold the gestures", async () => {
    const { calls } = await openProfile({ body: profile() });
    await screen.findByText("Alice A.");
    expect(screen.getByText("Fournisseur d'identité (OIDC)")).toBeTruthy();
    expect(screen.getByText("auditor")).toBeTruthy();
    expect(screen.getByText("Configurée")).toBeTruthy();
    expect(screen.getByText("2 clés")).toBeTruthy();
    expect(screen.getByText(/Nommer vos clés/)).toBeTruthy();
    // The profile carries no gesture on a factor: it names them and opens "Sécurité", where the
    // naming, the revocation and the recovery codes are (ADR-0137, ADR-0183).
    const section = screen.getByRole("heading", { name: "Mon profil" }).closest("section")!;
    expect(within(section).getAllByRole("button").map((b) => b.textContent)).toEqual(["Actualiser", "Gérer ma sécurité"]);
    fireEvent.click(screen.getByRole("button", { name: "Gérer ma sécurité" }));
    expect(await screen.findByRole("heading", { name: "Sécurité", level: 1 })).toBeTruthy();
    expect(calls.filter((c) => c.method !== "GET" && c.path !== "/auth/login")).toEqual([]);
    // One read on the profile, one on the security screen it opened.
    expect(calls.filter((c) => c.path === "/me/profile").map((c) => c.method)).toEqual(["GET", "GET"]);
  });

  it("shows a trusted browser's fixed expiry and lets the holder revoke it (ADR-0178)", async () => {
    const trustedID = "t_AAAAAAAAAAAAAAAAAAAAAA";
    const trusted = { id: trustedID, kind: "trusted-device", name: "Laptop du bureau", createdAt: "2026-12-01T09:00:00Z", lastUsedAt: "2026-12-08T08:30:00Z", expiresAt: "2026-12-15T09:00:00Z", backupEligible: false, backedUp: false };
    const { calls } = await openProfile({ body: profile() }, {
      "GET /auth/me/devices": { body: { devices: [trusted] } },
      [`DELETE /auth/me/devices/${trustedID}`]: { status: 204 },
    }, "devices");
    const row = within(await screen.findByRole("table")).getAllByRole("row")[1];
    expect(row.textContent).toContain("Appareil de confiance");
    expect(row.textContent).toContain("Laptop du bureau");
    expect(row.querySelectorAll("time")[2]?.getAttribute("dateTime")).toBe("2026-12-15T09:00:00Z");
    fireEvent.click(within(row).getByRole("button", { name: "Révoquer la confiance de Laptop du bureau" }));
    await waitFor(() => expect(calls.some((c) => c.method === "DELETE" && c.path === `/auth/me/devices/${trustedID}`)).toBe(true));
  });

  it("distinguishes a passkey from a security key and shows when the provider synchronized it", async () => {
    const passkey = { id: keyA, kind: "passkey", name: "iCloud", createdAt: "2026-10-01T09:00:00Z", backupEligible: true, backedUp: true };
    await openProfile({ body: profile() }, { "GET /auth/me/devices": { body: { devices: [passkey] } } }, "devices");
    const row = within(await screen.findByRole("table")).getAllByRole("row")[1];
    expect(row.textContent).toContain("iCloud");
    expect(row.textContent).toContain("Passkey");
    expect(row.textContent).toContain("Synchronisée");
  });

  it("says when no second factor protects the account", async () => {
    await openProfile({ body: profile({ identitySource: "local", roles: [], mfa: { totp: false, securityKeys: [] } }) });
    await screen.findByText("Non configurée");
    expect(screen.getByText("Aucune")).toBeTruthy();
    expect(screen.getByText("aucun")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("names a key: the name as typed goes to its own key, and the list is read again (ADR-0175)", async () => {
    const { calls } = await openProfile({ body: profile() }, { [`PATCH /auth/me/devices/${keyB}`]: { status: 204 } }, "devices");
    fireEvent.click(await screen.findByRole("button", { name: "Renommer Clé 2" }));
    const field = screen.getByLabelText("Nouveau nom (64 caractères au plus)") as HTMLInputElement;
    expect(field.maxLength).toBe(64);
    fireEvent.change(field, { target: { value: " Clé de secours " } });
    const before = calls.filter((c) => c.path === "/auth/me/devices").length;
    fireEvent.click(screen.getByRole("button", { name: "Enregistrer" }));
    await waitFor(() => expect(calls.filter((c) => c.path === "/auth/me/devices")).toHaveLength(before + 1));
    expect(calls.filter((c) => c.method === "PATCH")).toEqual([{ method: "PATCH", path: `/auth/me/devices/${keyB}`, body: { name: " Clé de secours " } }]);
  });

  it("a name is text: markup in it is shown, never interpreted", async () => {
    await openProfile({ body: profile() }, { "GET /auth/me/devices": { body: devices("<img src=x onerror=alert(1)>") } }, "devices");
    expect(await screen.findByText("<img src=x onerror=alert(1)>")).toBeTruthy();
    expect(document.querySelector("img[src=x]")).toBeNull();
  });

  for (const [status, message] of [
    [400, /Ce nom n'est pas accepté/],
    [404, /Ce moyen de connexion n'existe plus/],
    [503, /ne peut pas être renommée pour l'instant/],
  ] as const) {
    it(`says why a rename is refused (${status})`, async () => {
      await openProfile({ body: profile() }, { [`PATCH /auth/me/devices/${keyA}`]: { status, body: "refused" } }, "devices");
      fireEvent.click(await screen.findByRole("button", { name: "Renommer YubiKey du bureau" }));
      fireEvent.change(screen.getByLabelText("Nouveau nom (64 caractères au plus)"), { target: { value: "x" } });
      fireEvent.click(screen.getByRole("button", { name: "Enregistrer" }));
      expect(await screen.findByText(message)).toBeTruthy();
    });
  }

  it("a list out of contract is not shown, and the security page stays", async () => {
    await openProfile({ body: profile() }, { "GET /auth/me/devices": { body: { devices: [{ id: "credential-1", kind: "security-key", name: "x", createdAt: "2026-10-01T09:00:00Z", backupEligible: false, backedUp: false }] } } }, "devices");
    expect(await screen.findByText(/Vos moyens de connexion ne peuvent pas être lus/)).toBeTruthy();
    expect(screen.getByRole("heading", { name: "Appareils de confiance" })).toBeTruthy();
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

// ADR-0177: the recovery codes. Their state comes with the list of means, never a code; a new set
// asks for the factor, is shown once, and is gone when the holder says they have it.
const tenCodes = ["0123-4567-89AB-CDEF", "GHJK-MNPQ-RSTV-WXYZ", ...Array.from({ length: 8 }, (_, i) => `0000-0000-0000-000${i + 1}`)];
const proof = (factors: string[], webauthn?: unknown) => ({ challenge: "rc-ch", expiresIn: 300, factors, ...(webauthn ? { webauthn } : {}) });

describe("User Portal — recovery codes (ADR-0177)", () => {
  afterEach(() => {
    Reflect.deleteProperty(navigator, "credentials");
  });

  it("says how many are left, and warns when few are", async () => {
    await openProfile({ body: profile() }, { "GET /auth/me/devices": { body: { ...devices(), recoveryCodes: { remaining: 2, createdAt: "2026-12-01T09:00:00Z" } } } }, "mfa");
    expect(await screen.findByText("2 codes restants sur 10")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Générer une nouvelle série" })).toBeTruthy();
    expect(screen.getByText(/annule tous les codes précédents/)).toBeTruthy();
  });

  it("is not offered to an account without a second factor", async () => {
    await openProfile({ body: profile({ mfa: { totp: false, securityKeys: [] } }) }, {}, "mfa");
    expect(screen.getByText("Aucune clé de sécurité enregistrée.")).toBeTruthy();
    expect(screen.queryByText("Codes de récupération")).toBeNull();
  });

  it("a new set: the factor first, then the ten codes once, gone when the holder has them", async () => {
    const { calls } = await openProfile(
      { body: profile() },
      { "POST /auth/me/recovery-codes/start": { body: proof(["totp"]) }, "POST /auth/me/recovery-codes": { body: { codes: tenCodes } } },
      "mfa",
    );
    fireEvent.click(await screen.findByRole("button", { name: "Générer mes codes" }));
    const code = await screen.findByLabelText("Code à six chiffres");
    expect(screen.queryByText("Signer avec ma clé de sécurité")).toBeNull(); // the proof offers TOTP only
    fireEvent.change(code, { target: { value: "12a3456" } });
    fireEvent.click(screen.getByRole("button", { name: "Valider le code" }));
    const list = await screen.findByRole("list", { name: "Vos dix codes de récupération" });
    expect(within(list).getAllByRole("listitem").map((li) => li.textContent)).toEqual(tenCodes);
    expect(screen.getByText(/ne seront plus jamais affichés/)).toBeTruthy();
    expect(calls.filter((c) => c.path.startsWith("/auth/me/recovery-codes"))).toEqual([
      { method: "POST", path: "/auth/me/recovery-codes/start", body: {} },
      { method: "POST", path: "/auth/me/recovery-codes", body: { challenge: "rc-ch", code: "123456" } },
    ]);
    fireEvent.click(screen.getByRole("button", { name: "J'ai conservé mes codes" }));
    await screen.findByText("Vous n'avez pas encore de codes de récupération.");
    expect(document.body.textContent).not.toContain("0123-4567-89AB-CDEF");
  });

  it("a key proves it: its signature is sent, not a code", async () => {
    const buf = (...b: number[]) => new Uint8Array(b).buffer;
    const get = vi.fn(async () => ({ id: "Cgs", rawId: buf(10, 11), type: "public-key", response: { clientDataJSON: buf(1), authenticatorData: buf(2), signature: buf(3), userHandle: buf(4) }, getClientExtensionResults: () => ({}) }));
    Object.defineProperty(navigator, "credentials", { value: { get, create: vi.fn() }, configurable: true });
    const { calls } = await openProfile(
      { body: profile() },
      { "POST /auth/me/recovery-codes/start": { body: proof(["webauthn"], { publicKey: { challenge: "AQID", rpId: "localhost" } }) }, "POST /auth/me/recovery-codes": { body: { codes: tenCodes } } },
      "mfa",
    );
    fireEvent.click(await screen.findByRole("button", { name: "Générer mes codes" }));
    fireEvent.click(await screen.findByRole("button", { name: "Signer avec ma clé de sécurité" }));
    await screen.findByRole("list", { name: "Vos dix codes de récupération" });
    expect(get).toHaveBeenCalledTimes(1);
    const sent = calls.find((c) => c.path === "/auth/me/recovery-codes")!.body as Record<string, unknown>;
    expect(Object.keys(sent).sort()).toEqual(["challenge", "credential"]);
  });

  for (const [status, message] of [
    [403, /Second facteur refusé/],
    [409, /n'admet pas les codes de récupération/],
    [429, /Trop de tentatives/],
    [503, /ne peuvent pas être générés pour l'instant/],
  ] as const) {
    it(`a generation refused (${status}) shows no code and keeps the session`, async () => {
      await openProfile({ body: profile() }, { "POST /auth/me/recovery-codes/start": { body: proof(["totp"]) }, "POST /auth/me/recovery-codes": { status, body: "refused" } }, "mfa");
      fireEvent.click(await screen.findByRole("button", { name: "Générer mes codes" }));
      fireEvent.change(await screen.findByLabelText("Code à six chiffres"), { target: { value: "123456" } });
      fireEvent.click(screen.getByRole("button", { name: "Valider le code" }));
      expect(await screen.findByText(message)).toBeTruthy();
      expect(screen.queryByRole("list", { name: "Vos dix codes de récupération" })).toBeNull();
      expect(screen.queryByText(/Votre connexion a expiré/)).toBeNull();
    });
  }

  it("an installation without recovery codes says so", async () => {
    await openProfile({ body: profile() }, { "POST /auth/me/recovery-codes/start": { status: 404, body: "off" } }, "mfa");
    fireEvent.click(await screen.findByRole("button", { name: "Générer mes codes" }));
    expect(await screen.findByText(/ne propose pas de codes de récupération/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Générer mes codes" })).toBeNull();
  });

  it("codes out of contract are never shown", async () => {
    await openProfile({ body: profile() }, { "POST /auth/me/recovery-codes/start": { body: proof(["totp"]) }, "POST /auth/me/recovery-codes": { body: { codes: tenCodes.slice(0, 9) } } }, "mfa");
    fireEvent.click(await screen.findByRole("button", { name: "Générer mes codes" }));
    fireEvent.change(await screen.findByLabelText("Code à six chiffres"), { target: { value: "123456" } });
    fireEvent.click(screen.getByRole("button", { name: "Valider le code" }));
    expect(await screen.findByText(/ne peuvent pas être générés/)).toBeTruthy();
    expect(document.body.textContent).not.toContain("0123-4567-89AB-CDEF");
  });
});

describe("the recovery codes, read strictly", () => {
  it("the state: the count and a date, nothing else", () => {
    expect(readRecoveryCodes({ devices: [] })).toBeUndefined();
    expect(readRecoveryCodes({ devices: [], recoveryCodes: { remaining: 10, createdAt: "2026-12-01T09:00:00Z" } })).toEqual({ remaining: 10, createdAt: "2026-12-01T09:00:00Z" });
    for (const rc of [{ remaining: 11, createdAt: "2026-12-01T09:00:00Z" }, { remaining: -1, createdAt: "2026-12-01T09:00:00Z" }, { remaining: 1.5, createdAt: "2026-12-01T09:00:00Z" },
      { remaining: 3 }, { remaining: 3, createdAt: "2026-12-01T09:00:00Z", codes: ["x"] }, null]) {
      expect(readRecoveryCodes({ devices: [], recoveryCodes: rc })).toBeNull();
      expect(validDevices({ devices: [], recoveryCodes: rc })).toBeNull();
    }
  });
  it("the proof: one or two known factors, a bounded life, options as an object", () => {
    expect(validProof(proof(["totp", "webauthn"], { publicKey: {} }))?.factors).toEqual(["totp", "webauthn"]);
    for (const p of [proof(["recovery"]), proof([]), proof(["totp", "totp"]), proof(["webauthn"]), { ...proof(["totp"]), expiresIn: 3600 }, { ...proof(["totp"]), challenge: "" }, { ...proof(["totp"]), userId: "u_bob" }]) {
      expect(validProof(p)).toBeNull();
    }
  });
  it("the codes: exactly ten, distinct, in four groups of Crockford's base32", () => {
    expect(validCodes({ codes: tenCodes })).toEqual(tenCodes);
    for (const c of [tenCodes.slice(0, 9), [...tenCodes.slice(0, 9), tenCodes[0]], [...tenCodes.slice(0, 9), "0000-0000-0000-000U"], [...tenCodes.slice(0, 9), "0000000000000009"]]) {
      expect(validCodes({ codes: c })).toBeNull();
    }
    expect(validCodes({ codes: tenCodes, userId: "u_bob" })).toBeNull();
  });
});

describe("validDevices", () => {
  it("accepts the contract", () => {
    expect(validDevices(devices())).toHaveLength(2);
    expect(validDevices({ devices: [] })).toEqual([]);
    const passkey = { id: keyA, kind: "passkey", name: "iCloud", createdAt: "2026-10-01T09:00:00Z", backupEligible: true, backedUp: true };
    expect(validDevices({ devices: [passkey] })?.[0]).toMatchObject({ kind: "passkey", backupEligible: true, backedUp: true });
    expect(validDevices({ devices: [{ ...passkey, backedUp: false }] })?.[0].backedUp).toBe(false);
  });
  const d = (o: Record<string, unknown>) => ({ devices: [{ id: keyA, kind: "security-key", name: "", createdAt: "2026-10-01T09:00:00Z", backupEligible: false, backedUp: false, ...o }] });
  const cases: Record<string, unknown> = {
    "an extra field": { ...devices(), userId: "u_bob" },
    "a credential identifier": d({ id: "Y3JlZGVudGlhbA" }),
    "a public key": d({ publicKey: "AAAA" }),
    "an unknown kind": d({ kind: "password" }),
    "missing backup flags": d({ backupEligible: undefined, backedUp: undefined }),
    "backed up without eligibility": d({ kind: "passkey", backupEligible: false, backedUp: true }),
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
    "an odd source": profile({ identitySource: "kerberos" }),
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

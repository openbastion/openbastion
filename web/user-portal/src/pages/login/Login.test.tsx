import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { Api } from "../../shared/api";
import { Login } from "./Login";

// The portal's login with the shared second factor (ADR-0165): a security key, the enrollment of a
// first key with an administrator's code — what the portal said it could not do before — and the
// refusals said in the portal's words, never the API's.

type Route = { status?: number; body?: unknown };

function fakeApi(routes: Record<string, Route>) {
  // What the sign-in sends, apart from what the page reads (the directories, GET /auth/ldap).
  const calls: { path: string; body?: unknown }[] = [];
  const reads: string[] = [];
  const api = new Api(async (input, init) => {
    if ((init?.method ?? "GET") === "GET") reads.push(input);
    else calls.push({ path: input, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    const r = routes[`${init?.method ?? "GET"} ${input}`];
    if (!r) return new Response("not found", { status: 404 });
    return new Response(typeof r.body === "string" ? r.body : JSON.stringify(r.body ?? {}), { status: r.status ?? 200 });
  });
  return { api, calls, reads };
}

const buf = (...b: number[]) => new Uint8Array(b).buffer;

// A browser's security key: fixed bytes, so that what is sent can be read back.
function fakeKey(answer = true) {
  const credential = (response: Record<string, unknown>) =>
    ({ id: "Cgs", rawId: buf(10, 11), type: "public-key", response, getClientExtensionResults: () => ({}) }) as unknown as Credential;
  return {
    get: vi.fn(async () => (answer ? credential({ clientDataJSON: buf(1), authenticatorData: buf(2), signature: buf(3), userHandle: buf(4) }) : null)),
    create: vi.fn(async () => (answer ? credential({ clientDataJSON: buf(5), attestationObject: buf(6) }) : null)),
  };
}

function signIn() {
  fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice" } });
  fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
  fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw-alice" } });
  fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
}

const keyOptions = { publicKey: { challenge: "AQID", rpId: "localhost", allowCredentials: [{ id: "CQk", type: "public-key" }] } };

describe("portal login — the shared second factor (ADR-0165)", () => {
  it("is the sign-in page shared with the Admin UI, in the portal's accent (ADR-0168)", () => {
    const { api } = fakeApi({});
    render(<Login api={api} onToken={vi.fn()} />);
    expect(screen.getByRole("main").dataset.portal).toBe("user");
    expect(screen.getByRole("complementary", { name: "Présentation d'OpenBastion" })).toBeTruthy();
    expect(screen.getByText("Portail", { selector: "span" })).toBeTruthy();
    expect(screen.getByText(/Besoin d’aide/)).toBeTruthy();
  });

  it("a strict role signs with its key, and the browser's signature is what is sent", async () => {
    const { api, calls } = fakeApi({
      "POST /auth/login": { status: 401, body: { mfa: "required", challenge: "ch-k", factors: ["webauthn"], webauthn: keyOptions } },
      "POST /auth/mfa/webauthn/verify": { body: { accessToken: "key-tok" } },
    });
    const onToken = vi.fn();
    const credentials = fakeKey();
    render(<Login api={api} onToken={onToken} credentials={credentials} />);
    signIn();
    fireEvent.click(await screen.findByRole("button", { name: "Utiliser ma clé de sécurité" }));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("key-tok"));
    expect(screen.queryByLabelText("Code à usage unique")).toBeNull(); // no code for a strict role
    expect(calls[1]).toEqual({
      path: "/auth/mfa/webauthn/verify",
      body: { challenge: "ch-k", credential: { id: "Cgs", rawId: "Cgs", type: "public-key", clientExtensionResults: {}, response: { clientDataJSON: "AQ", authenticatorData: "Ag", signature: "Aw", userHandle: "BA" } } },
    });
  });

  it("enrolls a first key with the administrator's code, which leaves the form once sent", async () => {
    const { api, calls } = fakeApi({
      "POST /auth/login": { status: 401, body: { mfa: "enrollment_required", challenge: "ch-e", factors: ["webauthn"] } },
      "POST /auth/mfa/enroll": { body: { webauthn: { publicKey: { challenge: "BwgJ", rp: { id: "localhost", name: "OpenBastion" }, user: { id: "dXNlcl8x", name: "alice", displayName: "Alice" } } } } },
      "POST /auth/mfa/webauthn/enroll/confirm": { body: { accessToken: "enrolled" } },
    });
    const onToken = vi.fn();
    const credentials = fakeKey();
    render(<Login api={api} onToken={onToken} credentials={credentials} />);
    signIn();
    const field = (await screen.findByLabelText("Code d'enrôlement")) as HTMLInputElement;
    expect(screen.queryByRole("button", { name: "Recevoir le secret" })).toBeNull(); // a key, only
    fireEvent.change(field, { target: { value: "admin-code" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    expect(field.isConnected).toBe(false); // step 2: preparation is complete, the code stays in memory until sent
    expect(screen.getByText("Étape 2 sur 4")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Enregistrer la clé" }));
    await waitFor(() => expect(screen.getByText("Étape 3 sur 4")).toBeTruthy());
    expect(calls.map((c) => c.path)).toEqual(["/auth/login", "/auth/mfa/enroll"]);
    expect(calls[1].body).toEqual({ challenge: "ch-e", enrollmentCode: "admin-code", factor: "webauthn" });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    expect(screen.getByText("Étape 4 sur 4")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Confirmer l’enregistrement" }));
    await screen.findByText("Votre clé de sécurité est enregistrée");
    expect(onToken).not.toHaveBeenCalled();
    expect(calls[2].body).toMatchObject({ challenge: "ch-e", credential: { response: { clientDataJSON: "BQ", attestationObject: "Bg" } } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer vers OpenBastion" }));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("enrolled"));
  });

  it("a key that gives nothing is said in the portal's words, and nothing is sent", async () => {
    const { api, calls } = fakeApi({ "POST /auth/login": { status: 401, body: { mfa: "required", challenge: "c", factors: ["webauthn"], webauthn: keyOptions } } });
    render(<Login api={api} onToken={vi.fn()} credentials={fakeKey(false)} />);
    signIn();
    fireEvent.click(await screen.findByRole("button", { name: "Utiliser ma clé de sécurité" }));
    expect((await screen.findByRole("alert")).textContent).toBe("La clé de sécurité n'a rien répondu.");
    expect(calls).toHaveLength(1);
  });

  it("a refused signature is a refusal, without the API's detail", async () => {
    const { api } = fakeApi({
      "POST /auth/login": { status: 401, body: { mfa: "required", challenge: "c", factors: ["webauthn"], webauthn: keyOptions } },
      "POST /auth/mfa/webauthn/verify": { status: 401, body: "counter went backwards for key 0x42" },
    });
    const onToken = vi.fn();
    render(<Login api={api} onToken={onToken} credentials={fakeKey()} />);
    signIn();
    fireEvent.click(await screen.findByRole("button", { name: "Utiliser ma clé de sécurité" }));
    expect((await screen.findByRole("alert")).textContent).toBe("Second facteur refusé.");
    expect(onToken).not.toHaveBeenCalled();
  });

  it("goes back to the password step without sending anything", async () => {
    const { api, calls } = fakeApi({ "POST /auth/login": { status: 401, body: { mfa: "required", challenge: "c", factors: ["totp"] } } });
    render(<Login api={api} onToken={vi.fn()} />);
    signIn();
    fireEvent.click(await screen.findByRole("button", { name: "Retour à la connexion" }));
    expect(screen.getByRole("heading", { name: "Connexion au portail" })).toBeTruthy();
    expect((screen.getByLabelText("Mot de passe") as HTMLInputElement).value).toBe(""); // the password left with the first step
    expect(calls).toHaveLength(1);
  });

  it("offers passkey login only when the Gateway confirms it, and signs in without an identifier", async () => {
    const { api, calls, reads } = fakeApi({
      "GET /auth/passkey": { body: { enabled: true } },
      "POST /auth/passkey/start": { body: { challenge: "passkey-ch", expiresIn: 300, webauthn: { publicKey: { challenge: "AQID", rpId: "localhost", userVerification: "required" } } } },
      "POST /auth/passkey/verify": { body: { accessToken: "passkey-token" } },
    });
    const onToken = vi.fn();
    const credentials = fakeKey();
    render(<Login api={api} onToken={onToken} credentials={credentials} />);
    const button = await screen.findByRole("button", { name: "Se connecter avec une passkey" });
    fireEvent.click(button);
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("passkey-token"));
    expect(reads).toContain("/auth/passkey");
    expect(calls).toEqual([
      { path: "/auth/passkey/start", body: {} },
      { path: "/auth/passkey/verify", body: expect.objectContaining({ challenge: "passkey-ch", credential: expect.any(Object) }) },
    ]);
    expect(credentials.get).toHaveBeenCalledTimes(1);
    expect(screen.queryByLabelText("Identifiant")).not.toBeNull();
  });

  it("does not offer passkey login when the capability is disabled or unknown", async () => {
    for (const response of [{ body: { enabled: false } }, { status: 503 }, { body: { enabled: "yes" } }]) {
      const { api } = fakeApi({ "GET /auth/passkey": response });
      const view = render(<Login api={api} onToken={vi.fn()} />);
      await waitFor(() => expect(screen.queryByRole("button", { name: "Se connecter avec une passkey" })).toBeNull());
      view.unmount();
    }
  });

  it("enrolls a passkey only after the user explicitly chooses its kind", async () => {
    const { api, calls } = fakeApi({
      "GET /auth/passkey": { body: { enabled: true } },
      "POST /auth/login": { status: 401, body: { mfa: "enrollment_required", challenge: "ch-e", factors: ["webauthn"] } },
      "POST /auth/mfa/enroll": { body: { webauthn: { publicKey: { challenge: "BwgJ", rp: { id: "localhost", name: "OpenBastion" }, user: { id: "dXNlcl8x", name: "alice", displayName: "Alice" } } } } },
      "POST /auth/mfa/webauthn/enroll/confirm": { body: { accessToken: "enrolled-passkey" } },
    });
    const onToken = vi.fn();
    render(<Login api={api} onToken={onToken} credentials={fakeKey()} />);
    await screen.findByRole("button", { name: "Se connecter avec une passkey" });
    signIn();
    const code = await screen.findByLabelText("Code d'enrôlement");
    fireEvent.change(code, { target: { value: "admin-code" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    fireEvent.click(await screen.findByRole("radio", { name: /Passkey/ }));
    fireEvent.click(screen.getByRole("button", { name: "Enregistrer la clé" }));
    await screen.findByLabelText("Nom de la clé (facultatif)");
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    fireEvent.click(screen.getByRole("button", { name: "Confirmer l’enregistrement" }));
    await screen.findByText("Votre clé de sécurité est enregistrée");
    expect(onToken).not.toHaveBeenCalled();
    expect(calls.find((c) => c.path === "/auth/mfa/enroll")?.body).toMatchObject({ kind: "passkey", factor: "webauthn" });
    fireEvent.click(screen.getByRole("button", { name: "Continuer vers OpenBastion" }));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("enrolled-passkey"));
  });
});

describe("portal login — a directory of the organisation (ADR-0061, ADR-0076, ADR-0168)", () => {
  const typeIn = async (user: string, password: string) => {
    fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: user } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    fireEvent.change(await screen.findByLabelText("Mot de passe"), { target: { value: password } });
    fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
  };

  it("offers the directory the Gateway lists, and signs in through it by default", async () => {
    const { api, calls } = fakeApi({
      "GET /auth/ldap": { body: { enabled: true, directories: [{ id: "corp-ad", label: "Active Directory" }] } },
      "POST /auth/ldap/login": { body: { accessToken: "dir-tok" } },
    });
    const onToken = vi.fn();
    render(<Login api={api} onToken={onToken} />);
    const directory = (await screen.findByLabelText("Active Directory")) as HTMLInputElement;
    await waitFor(() => expect(directory.checked).toBe(true));
    expect(screen.getByLabelText("Compte local")).toBeTruthy();
    await typeIn("alice", "dir-pw");
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("dir-tok"));
    expect(calls).toEqual([{ path: "/auth/ldap/login", body: { directory: "corp-ad", username: "alice", password: "dir-pw" } }]);
  });

  it("sends the one chosen, by its id, and the local account when it is chosen", async () => {
    const { api, calls } = fakeApi({
      "GET /auth/ldap": { body: { enabled: true, directories: [{ id: "corp-ad", label: "Active Directory" }, { id: "openldap", label: "OpenLDAP" }] } },
      "POST /auth/ldap/login": { body: { accessToken: "ldap-tok" } },
      "POST /auth/login": { body: { accessToken: "local-tok" } },
    });
    const onToken = vi.fn();
    const first = render(<Login api={api} onToken={onToken} />);
    fireEvent.click(await screen.findByLabelText("OpenLDAP"));
    await typeIn("alice", "pw");
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("ldap-tok"));
    expect(calls.find((c) => c.path === "/auth/ldap/login")?.body).toEqual({ directory: "openldap", username: "alice", password: "pw" });
    first.unmount();

    render(<Login api={api} onToken={onToken} />);
    fireEvent.click(await screen.findByLabelText("Compte local"));
    await typeIn("admin", "pw2");
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("local-tok"));
    expect(calls.find((c) => c.path === "/auth/login")?.body).toEqual({ username: "admin", password: "pw2" });
  });

  it("names the directory of the LDAP_* variables by no id, as the Admin UI does", async () => {
    const { api, calls } = fakeApi({ "GET /auth/ldap": { body: { enabled: true } }, "POST /auth/ldap/login": { body: { accessToken: "t" } } });
    const onToken = vi.fn();
    render(<Login api={api} onToken={onToken} />);
    await screen.findByLabelText("Annuaire de l'entreprise");
    await typeIn("alice", "pw");
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("t"));
    expect(calls.find((c) => c.path === "/auth/ldap/login")?.body).toEqual({ username: "alice", password: "pw" });
  });

  it("offers no choice when the Gateway says it is off, refuses, or answers outside the contract", async () => {
    for (const route of [{ body: { enabled: false, directories: [] } }, { status: 404 }, { body: { enabled: "yes", directories: [{ id: 1 }] } }]) {
      const { api, reads } = fakeApi({ "GET /auth/ldap": route });
      const view = render(<Login api={api} onToken={vi.fn()} />);
      await waitFor(() => expect(reads).toContain("/auth/ldap"));
      expect(screen.queryByRole("group", { name: "Compte" })).toBeNull();
      view.unmount();
    }
  });
});

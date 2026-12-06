import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { Api } from "../../shared/api";
import { Login } from "./Login";

// The portal's login with the shared second factor (ADR-0165): a security key, the enrollment of a
// first key with an administrator's code — what the portal said it could not do before — and the
// refusals said in the portal's words, never the API's.

type Route = { status?: number; body?: unknown };

function fakeApi(routes: Record<string, Route>) {
  const calls: { path: string; body?: unknown }[] = [];
  const api = new Api(async (input, init) => {
    calls.push({ path: input, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    const r = routes[`${init?.method ?? "GET"} ${input}`];
    if (!r) return new Response("not found", { status: 404 });
    return new Response(typeof r.body === "string" ? r.body : JSON.stringify(r.body ?? {}), { status: r.status ?? 200 });
  });
  return { api, calls };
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
    expect(field.isConnected).toBe(false); // step 2: the code field is gone, its value held until sent
    fireEvent.click(screen.getByRole("button", { name: "Enrôler une clé de sécurité" }));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("enrolled"));
    expect(calls.map((c) => c.path)).toEqual(["/auth/login", "/auth/mfa/enroll", "/auth/mfa/webauthn/enroll/confirm"]);
    expect(calls[1].body).toEqual({ challenge: "ch-e", enrollmentCode: "admin-code", factor: "webauthn" });
    expect(calls[2].body).toMatchObject({ challenge: "ch-e", credential: { response: { clientDataJSON: "BQ", attestationObject: "Bg" } } });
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
});

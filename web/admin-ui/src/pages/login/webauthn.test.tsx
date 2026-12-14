import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { SecondFactor } from "./SecondFactor";
import { fakeApi } from "../../test-helpers";
import { _test } from "../../../../packages/auth-ui/src/webauthn";

const buf = (...b: number[]) => new Uint8Array(b).buffer;

// A browser's security key: it records what it was asked, and answers with fixed bytes.
function fakeCredentials() {
  const asked: { get?: CredentialRequestOptions; create?: CredentialCreationOptions } = {};
  const answer = (response: Record<string, unknown>) =>
    ({ id: "Cgs", rawId: buf(10, 11), type: "public-key", response, getClientExtensionResults: () => ({}) }) as unknown as Credential;
  return {
    asked,
    credentials: {
      get: vi.fn(async (o?: CredentialRequestOptions) => {
        asked.get = o;
        return answer({ clientDataJSON: buf(1), authenticatorData: buf(2), signature: buf(3), userHandle: buf(4) });
      }),
      create: vi.fn(async (o?: CredentialCreationOptions) => {
        asked.create = o;
        return answer({ clientDataJSON: buf(5), attestationObject: buf(6) });
      }),
    },
  };
}

describe("WebAuthn in the login (ADR-0065)", () => {
  it("base64url goes both ways, without padding", () => {
    for (const s of ["", "AQ", "AQID", "_-8", "AQIDBA"]) expect(_test.toB64(_test.fromB64(s))).toBe(s);
  });

  it("a strict role is offered its key only, and the browser's signature is what is sent", async () => {
    const { api, calls } = fakeApi({ "POST /auth/mfa/webauthn/verify": { body: { accessToken: "key-tok", expiresIn: 3600 } } });
    const { credentials, asked } = fakeCredentials();
    const onToken = vi.fn();
    const options = { publicKey: { challenge: "AQID", rpId: "localhost", allowCredentials: [{ id: "CQk", type: "public-key" }] } };
    render(<SecondFactor api={api} challenge={{ kind: "required", challenge: "ch-k", factors: ["webauthn"], webauthn: options }} onToken={onToken} onCancel={vi.fn()} credentials={credentials} />);
    expect(screen.queryByLabelText("Code de l'application d'authentification")).toBeNull(); // no TOTP for a strict role
    expect(screen.queryByText("Vérifier et continuer")).toBeNull();
    expect(screen.getByRole("heading", { name: "Vérifiez votre identité" })).toBeTruthy();
    fireEvent.click(screen.getByText("Utiliser ma clé de sécurité"));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("key-tok"));
    expect(new Uint8Array(asked.get!.publicKey!.challenge as ArrayBuffer)).toEqual(new Uint8Array([1, 2, 3]));
    expect(new Uint8Array(asked.get!.publicKey!.allowCredentials![0].id as ArrayBuffer)).toEqual(new Uint8Array([9, 9]));
    expect(calls[0].path).toBe("/auth/mfa/webauthn/verify");
    expect(calls[0].body).toEqual({
      challenge: "ch-k",
      credential: { id: "Cgs", rawId: "Cgs", type: "public-key", clientExtensionResults: {}, response: { clientDataJSON: "AQ", authenticatorData: "Ag", signature: "Aw", userHandle: "BA" } },
    });
  });

  it("a non-strict account may trust this browser after a WebAuthn assertion (ADR-0178)", async () => {
    const { api, calls } = fakeApi({ "POST /auth/mfa/webauthn/verify": { body: { accessToken: "trusted-key", expiresIn: 3600 } } });
    const { credentials } = fakeCredentials();
    const onToken = vi.fn();
    render(<SecondFactor api={api} challenge={{ kind: "required", challenge: "ch-trust", factors: ["webauthn"], trustDeviceDays: 7, webauthn: { publicKey: { challenge: "AQ" } } }} onToken={onToken} onCancel={vi.fn()} credentials={credentials} />);
    fireEvent.click(screen.getByRole("checkbox", { name: "Faire confiance à ce navigateur pendant 7 jours" }));
    fireEvent.change(screen.getByLabelText("Nom de cet appareil (facultatif)"), { target: { value: "Clé du bureau" } });
    fireEvent.click(screen.getByText("Utiliser ma clé de sécurité"));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("trusted-key"));
    expect(calls[0]).toMatchObject({ path: "/auth/mfa/webauthn/verify", body: { challenge: "ch-trust", trustDevice: true, deviceName: "Clé du bureau" } });
  });

  it("a key is enrolled with the administrator's code, the browser's new key sent to confirm", async () => {
    const { api, calls } = fakeApi({
      "POST /auth/mfa/enroll": { body: { webauthn: { publicKey: { challenge: "BwgJ", rp: { id: "localhost", name: "OpenBastion" }, user: { id: "dXNlcl8x", name: "root", displayName: "Root" } } } } },
      "POST /auth/mfa/webauthn/enroll/confirm": { body: { accessToken: "enrolled-key", expiresIn: 3600 } },
    });
    const { credentials, asked } = fakeCredentials();
    const onToken = vi.fn();
    render(<SecondFactor api={api} challenge={{ kind: "enrollment_required", challenge: "ch-e", factors: ["webauthn"] }} onToken={onToken} onCancel={vi.fn()} credentials={credentials} />);
    expect(screen.queryByText("Recevoir le secret")).toBeNull();
    expect(screen.getByText("Étape 1 sur 4")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Code d'enrôlement"), { target: { value: "abcd" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    expect(screen.getByText("Étape 2 sur 4")).toBeTruthy();
    expect(calls).toHaveLength(0); // no challenge starts while the preparation screen is shown
    fireEvent.click(screen.getByRole("button", { name: "Enregistrer la clé" }));
    await waitFor(() => expect(screen.getByText("Étape 3 sur 4")).toBeTruthy());
    expect(calls[0].body).toEqual({ challenge: "ch-e", enrollmentCode: "abcd", factor: "webauthn" });
    expect(new TextDecoder().decode(asked.create!.publicKey!.user.id as ArrayBuffer)).toBe("user_1");
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    expect(screen.getByText("Étape 4 sur 4")).toBeTruthy();
    expect(calls).toHaveLength(1); // confirmation waits for the explicit final step
    fireEvent.click(screen.getByRole("button", { name: "Confirmer l’enregistrement" }));
    await waitFor(() => expect(screen.getByText("Votre clé de sécurité est enregistrée")).toBeTruthy());
    expect(onToken).not.toHaveBeenCalled(); // the token is handed to the app only after the user continues
    expect(calls[1].body).toMatchObject({ challenge: "ch-e", credential: { response: { clientDataJSON: "BQ", attestationObject: "Bg" } } });
    expect(calls[1].body).not.toHaveProperty("deviceName");
    fireEvent.click(screen.getByRole("button", { name: "Continuer vers OpenBastion" }));
    expect(onToken).toHaveBeenCalledWith("enrolled-key");
  });

  it("the name given to the new key travels with the enrollment's end (ADR-0175)", async () => {
    const { api, calls } = fakeApi({
      "POST /auth/mfa/enroll": { body: { webauthn: { publicKey: { challenge: "BwgJ", rp: { id: "localhost", name: "OpenBastion" }, user: { id: "dXNlcl8x", name: "root", displayName: "Root" } } } } },
      "POST /auth/mfa/webauthn/enroll/confirm": { body: { accessToken: "enrolled-key", expiresIn: 3600 } },
    });
    const { credentials } = fakeCredentials();
    const onToken = vi.fn();
    render(<SecondFactor api={api} challenge={{ kind: "enrollment_required", challenge: "ch-e", factors: ["webauthn"] }} onToken={onToken} onCancel={vi.fn()} credentials={credentials} />);
    fireEvent.change(screen.getByLabelText("Code d'enrôlement"), { target: { value: "abcd" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    fireEvent.click(screen.getByRole("button", { name: "Enregistrer la clé" }));
    const name = await screen.findByLabelText("Nom de la clé (facultatif)") as HTMLInputElement;
    expect(name.maxLength).toBe(64);
    fireEvent.click(screen.getByRole("button", { name: "Étape précédente" }));
    expect(screen.getByText("Étape 2 sur 4")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    expect(screen.getByText("Étape 3 sur 4")).toBeTruthy();
    expect(credentials.create).toHaveBeenCalledTimes(1); // returning to registration never creates a second credential
    const nameAgain = screen.getByLabelText("Nom de la clé (facultatif)") as HTMLInputElement;
    fireEvent.change(nameAgain, { target: { value: "YubiKey du bureau" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    expect(calls[1]).toBeUndefined(); // naming does not confirm the credential
    fireEvent.click(screen.getByRole("button", { name: "Confirmer l’enregistrement" }));
    await screen.findByText("Votre clé de sécurité est enregistrée");
    expect(calls[0].body).not.toHaveProperty("deviceName"); // the name is not the enrollment's start
    expect(calls[1].body).toMatchObject({ challenge: "ch-e", deviceName: "YubiKey du bureau" });
    fireEvent.click(screen.getByRole("button", { name: "Continuer vers OpenBastion" }));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("enrolled-key"));
  });

  it("does not report a key as registered when server confirmation fails", async () => {
    const { api, calls } = fakeApi({
      "POST /auth/mfa/enroll": { body: { webauthn: { publicKey: { challenge: "BwgJ", rp: { id: "localhost" }, user: { id: "dXNlcl8x", name: "root", displayName: "Root" } } } } },
      "POST /auth/mfa/webauthn/enroll/confirm": { status: 503, body: "confirmation unavailable" },
    });
    const onToken = vi.fn();
    render(<SecondFactor api={api} challenge={{ kind: "enrollment_required", challenge: "ch-confirm-fail", factors: ["webauthn"] }} onToken={onToken} onCancel={vi.fn()} credentials={fakeCredentials().credentials} />);
    fireEvent.change(screen.getByLabelText("Code d'enrôlement"), { target: { value: "abcd" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    fireEvent.click(screen.getByRole("button", { name: "Enregistrer la clé" }));
    await screen.findByLabelText("Nom de la clé (facultatif)");
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    fireEvent.click(screen.getByRole("button", { name: "Confirmer l’enregistrement" }));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByText("Votre clé de sécurité est enregistrée")).toBeNull();
    expect(onToken).not.toHaveBeenCalled();
    expect(calls.at(-1)?.path).toBe("/auth/mfa/webauthn/enroll/confirm");
    expect(screen.getByRole("button", { name: "Recommencer avec un nouveau code" })).toBeTruthy();
  });

  it("retries a cancelled browser prompt with the same server challenge", async () => {
    const { api, calls } = fakeApi({ "POST /auth/mfa/enroll": { body: { webauthn: { publicKey: { challenge: "BwgJ", rp: { id: "localhost" }, user: { id: "dXNlcl8x", name: "root", displayName: "Root" } } } } } });
    const { credentials } = fakeCredentials();
    credentials.create.mockImplementationOnce(async () => null as unknown as Credential);
    render(<SecondFactor api={api} challenge={{ kind: "enrollment_required", challenge: "ch-retry", factors: ["webauthn"] }} onToken={vi.fn()} onCancel={vi.fn()} credentials={credentials} />);
    fireEvent.change(screen.getByLabelText("Code d'enrôlement"), { target: { value: "abcd" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    fireEvent.click(screen.getByRole("button", { name: "Enregistrer la clé" }));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(calls.filter((call) => call.path === "/auth/mfa/enroll")).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Réessayer l’enregistrement" }));
    await waitFor(() => expect(screen.getByText("Étape 3 sur 4")).toBeTruthy());
    expect(calls.filter((call) => call.path === "/auth/mfa/enroll")).toHaveLength(1);
  });

  it("does not start an enrollment when the browser cannot create WebAuthn credentials", () => {
    const { api, calls } = fakeApi({});
    render(<SecondFactor api={api} challenge={{ kind: "enrollment_required", challenge: "ch-unsupported", factors: ["webauthn"] }} onToken={vi.fn()} onCancel={vi.fn()} />);
    expect(screen.getByRole("alert").textContent).toContain("Ce navigateur ou cette origine");
    expect((screen.getByRole("button", { name: "Continuer" }) as HTMLButtonElement).disabled).toBe(true);
    expect(calls).toHaveLength(0);
  });

  it("a key the browser does not give is an error, and nothing is sent", async () => {
    const { api, calls } = fakeApi({});
    const credentials = { get: vi.fn(async () => null), create: vi.fn(async () => null) };
    render(<SecondFactor api={api} challenge={{ kind: "required", challenge: "c", factors: ["webauthn"], webauthn: { publicKey: { challenge: "AQ" } } }} onToken={vi.fn()} onCancel={vi.fn()} credentials={credentials} />);
    fireEvent.click(screen.getByText("Utiliser ma clé de sécurité"));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(calls).toHaveLength(0);
  });

  it("a backup key: the current key signs, with the administrator's code, then the new key is sent", async () => {
    const { api, calls } = fakeApi({
      "POST /auth/mfa/webauthn/keys/add": { body: { webauthn: { publicKey: { challenge: "Dw", rp: { id: "localhost" }, user: { id: "dXNlcl8x", name: "root", displayName: "Root" } } } } },
      "POST /auth/mfa/webauthn/enroll/confirm": { body: { accessToken: "two-keys", expiresIn: 3600 } },
    });
    const { credentials } = fakeCredentials();
    const onToken = vi.fn();
    render(<SecondFactor api={api} challenge={{ kind: "required", challenge: "ch-b", factors: ["webauthn"], webauthn: { publicKey: { challenge: "AQ" } } }} onToken={onToken} onCancel={vi.fn()} credentials={credentials} />);
    fireEvent.click(screen.getByText("Ajouter une clé de secours"));
    fireEvent.change(screen.getByLabelText("Code d'enrôlement"), { target: { value: "admin-code" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    fireEvent.click(screen.getByText("Signer avec ma clé, puis ajouter la nouvelle"));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("two-keys"));
    expect(credentials.get).toHaveBeenCalledTimes(1);
    expect(credentials.create).toHaveBeenCalledTimes(1);
    expect(calls[0].path).toBe("/auth/mfa/webauthn/keys/add");
    expect(calls[0].body).toMatchObject({ challenge: "ch-b", enrollmentCode: "admin-code", credential: { response: { signature: "Aw" } } });
    expect(calls[1].body).toMatchObject({ challenge: "ch-b", credential: { response: { attestationObject: "Bg" } } });
  });

  it("with both factors, two tabs: the key first, the code one arrow key away", async () => {
    const { api, calls } = fakeApi({ "POST /auth/mfa/verify": { body: { accessToken: "code-tok", expiresIn: 3600 } } });
    const onToken = vi.fn();
    render(<SecondFactor api={api} challenge={{ kind: "required", challenge: "ch-2", factors: ["totp", "webauthn"], webauthn: { publicKey: { challenge: "AQ" } } }} onToken={onToken} onCancel={vi.fn()} credentials={fakeCredentials().credentials} />);
    const keyTab = screen.getByRole("tab", { name: "Clé de sécurité" });
    expect(keyTab.getAttribute("aria-selected")).toBe("true");
    expect(screen.getByRole("button", { name: "Utiliser ma clé de sécurité" })).toBeTruthy();
    expect(screen.queryByLabelText("Code de vérification")).toBeNull();
    fireEvent.keyDown(keyTab, { key: "ArrowRight" });
    expect(screen.getByRole("tab", { name: "Code" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByRole("tabpanel").contains(screen.getByLabelText("Code de vérification"))).toBe(true);
    fireEvent.change(screen.getByLabelText("Code de vérification"), { target: { value: "123456" } });
    fireEvent.click(screen.getByRole("button", { name: "Vérifier et continuer" }));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("code-tok"));
    expect(calls[0]).toMatchObject({ path: "/auth/mfa/verify", body: { challenge: "ch-2", code: "123456" } });
  });

  it("an enrollment that offers both factors proposes the key first, and the application on request", async () => {
    const { api, calls } = fakeApi({ "POST /auth/mfa/enroll": { body: { secret: "JBSWY3DPEHPK3PXP", otpauthUri: "otpauth://totp/x" } } });
    render(<SecondFactor api={api} challenge={{ kind: "enrollment_required", challenge: "ch-3", factors: ["totp", "webauthn"] }} onToken={vi.fn()} onCancel={vi.fn()} credentials={fakeCredentials().credentials} />);
    expect((screen.getByRole("radio", { name: /Clé de sécurité \(FIDO2\)/ }) as HTMLInputElement).checked).toBe(true);
    fireEvent.click(screen.getByRole("radio", { name: /Application d'authentification/ }));
    fireEvent.change(screen.getByLabelText("Code d'enrôlement"), { target: { value: "abcd" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    fireEvent.click(screen.getByRole("button", { name: "Recevoir le secret" }));
    expect(await screen.findByText("JBSWY3DPEHPK3PXP")).toBeTruthy();
    expect(calls[0].body).toEqual({ challenge: "ch-3", enrollmentCode: "abcd", factor: "totp" });
  });
});

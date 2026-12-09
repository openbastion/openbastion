import { describe, expect, it, vi, type Mock } from "vitest";
import { addBackupKey, type AuthPost, CeremonyError, Challenge, enrollKey, enrollTotp, readChallenge, signInWithPasskey, signWithKey, submitCode, startPushApproval, pollPushApproval, WebAuthnError } from "@openbastion/auth-ui";

// The ceremonies of @openbastion/auth-ui (ADR-0165), apart from any screen: what is read from a
// refusal, what is sent, and what is refused before anything is sent. The package is consumed in
// source; its tests run here, as @openbastion/screen's do (ADR-0162).

const required = (factors: Challenge["factors"], webauthn?: unknown): Challenge => ({ kind: "required", challenge: "ch", factors, webauthn });
// The application's client, as a spy: it answers every request with the same body.
const fakePost = (answer: unknown) =>
  vi.fn(async (_path: string, _body: Record<string, unknown>) => answer) as Mock<(path: string, body: Record<string, unknown>) => Promise<unknown>> & AuthPost;
const enrolling = (factors: Challenge["factors"]): Challenge => ({ kind: "enrollment_required", challenge: "ch", factors });

describe("readChallenge", () => {
  it("reads a 401 that carries a challenge, and nothing else", () => {
    expect(readChallenge(401, { mfa: "required", challenge: "c", factors: ["webauthn"], webauthn: { publicKey: {} } })).toEqual({
      kind: "required",
      challenge: "c",
      factors: ["webauthn"],
      webauthn: { publicKey: {} },
    });
    expect(readChallenge(401, { mfa: "enrollment_required", challenge: "c" })?.factors).toEqual(["totp"]); // before ADR-0065
    expect(readChallenge(401, { error: "invalid credentials" })).toBeNull(); // a wrong password is not a step
    expect(readChallenge(403, { mfa: "required", challenge: "c" })).toBeNull();
    expect(readChallenge(401, { mfa: "required", challenge: "" })).toBeNull();
    expect(readChallenge(401, { mfa: "other", challenge: "c" })).toBeNull();
    expect(readChallenge(401, null)).toBeNull();
  });

  it("drops factors it does not know, and a challenge left with none is not one", () => {
    expect(readChallenge(401, { mfa: "required", challenge: "c", factors: ["push", "totp"] })?.factors).toEqual(["push", "totp"]);
    expect(readChallenge(401, { mfa: "required", challenge: "c", factors: ["push"] })?.factors).toEqual(["push"]);
  });
});

describe("the ceremonies send nothing the challenge does not accept", () => {
  it("a code: six digits, on a challenge that accepts it, to the path of its kind", async () => {
    const post = fakePost({ accessToken: "t" });
    await expect(submitCode(post, required(["webauthn"]), "123456")).rejects.toEqual(new CeremonyError("factor-not-offered"));
    await expect(submitCode(post, required(["totp"]), "12345")).rejects.toEqual(new CeremonyError("bad-code"));
    await expect(submitCode(post, required(["totp"]), "12345a")).rejects.toEqual(new CeremonyError("bad-code"));
    expect(post).not.toHaveBeenCalled();
    await submitCode(post, required(["totp"]), "123456");
    await submitCode(post, enrolling(["totp"]), "654321");
    expect(post.mock.calls).toEqual([
      ["/auth/mfa/verify", { challenge: "ch", code: "123456" }],
      ["/auth/mfa/enroll/confirm", { challenge: "ch", code: "654321" }],
    ]);
  });

  it("a key: never on a TOTP-only challenge, never for an enrollment, never without options", async () => {
    const post = fakePost({ accessToken: "t" });
    const credentials = { get: vi.fn(), create: vi.fn() };
    await expect(signWithKey(post, required(["totp"]), credentials)).rejects.toBeInstanceOf(CeremonyError);
    await expect(signWithKey(post, enrolling(["webauthn"]), credentials)).rejects.toBeInstanceOf(CeremonyError);
    await expect(signWithKey(post, required(["webauthn"]), credentials)).rejects.toEqual(new WebAuthnError("no-options"));
    await expect(signWithKey(post, required(["webauthn"], { publicKey: { rpId: "x" } }), credentials)).rejects.toEqual(new WebAuthnError("no-options"));
    expect(credentials.get).not.toHaveBeenCalled(); // the browser is not even asked
    expect(post).not.toHaveBeenCalled();
  });

  it("an enrollment or a backup key needs the administrator's code", async () => {
    const post = fakePost({});
    const credentials = { get: vi.fn(), create: vi.fn() };
    await expect(enrollTotp(post, enrolling(["totp"]), " ")).rejects.toEqual(new CeremonyError("no-enrollment-code"));
    await expect(enrollKey(post, enrolling(["webauthn"]), "", credentials)).rejects.toEqual(new CeremonyError("no-enrollment-code"));
    await expect(addBackupKey(post, required(["webauthn"], { publicKey: { challenge: "AQ" } }), "", credentials)).rejects.toEqual(new CeremonyError("no-enrollment-code"));
    await expect(enrollTotp(post, required(["totp"]), "code")).rejects.toBeInstanceOf(CeremonyError); // not an enrollment
    expect(post).not.toHaveBeenCalled();
    expect(credentials.get).not.toHaveBeenCalled();
  });

  it("an answer without a token or a secret is an error, not a login", async () => {
    await expect(submitCode(fakePost({}), required(["totp"]), "123456")).rejects.toThrow("no access token");
    await expect(enrollTotp(fakePost({ otpauthUri: "otpauth://x" }), enrolling(["totp"]), "code")).rejects.toThrow("no secret");
  });
});

describe("number-matched login approval (ADR-0179)", () => {
  it("starts only when push is offered and polls pending or approved results", async () => {
    const post = vi.fn(async (path: string, _body: Record<string, unknown>): Promise<unknown> => path === "/auth/mfa/push/start" ? { number: "42", expiresIn: 120 } : { status: "pending" });
    await expect(startPushApproval(post as AuthPost, required(["totp"]))).rejects.toBeInstanceOf(CeremonyError);
    expect(post).not.toHaveBeenCalled();
    await expect(startPushApproval(post as AuthPost, required(["push", "totp"]))).resolves.toEqual({ number: "42", expiresIn: 120 });
    expect(post).toHaveBeenLastCalledWith("/auth/mfa/push/start", { challenge: "ch" });
    await expect(pollPushApproval(post as AuthPost, required(["push"]))).resolves.toBeNull();
    post.mockImplementationOnce(async () => ({ accessToken: "approved-token", expiresIn: 3600 }));
    await expect(pollPushApproval(post as AuthPost, required(["push"]))).resolves.toMatchObject({ accessToken: "approved-token" });
  });
});

describe("the passkey login ceremony (ADR-0176)", () => {
  it("starts without an identifier, requires user verification, and sends only the assertion and challenge", async () => {
    const credential = {
      id: "Cgs", rawId: new Uint8Array([10, 11]).buffer, type: "public-key",
      response: { clientDataJSON: new Uint8Array([1]).buffer, authenticatorData: new Uint8Array([2]).buffer, signature: new Uint8Array([3]).buffer, userHandle: new Uint8Array([4]).buffer },
      getClientExtensionResults: () => ({}),
    } as unknown as Credential;
    const credentials = { get: vi.fn().mockResolvedValue(credential), create: vi.fn() };
    const options = { publicKey: { challenge: "AQID", rpId: "localhost", userVerification: "required" } };
    const post = vi.fn(async (path: string, _body?: unknown) => path === "/auth/passkey/start" ? { challenge: "accountless-challenge", expiresIn: 300, webauthn: options } : { accessToken: "passkey-token" });

    await expect(signInWithPasskey(post as AuthPost, credentials)).resolves.toMatchObject({ accessToken: "passkey-token" });
    expect(post.mock.calls.map(([path]) => path)).toEqual(["/auth/passkey/start", "/auth/passkey/verify"]);
    expect(post.mock.calls[0][1]).toEqual({});
    expect(credentials.get).toHaveBeenCalledWith({ publicKey: expect.objectContaining({ rpId: "localhost", userVerification: "required", allowCredentials: undefined }) });
    const request = credentials.get.mock.calls[0][0] as CredentialRequestOptions;
    expect(request.publicKey?.challenge).toBeInstanceOf(ArrayBuffer);
    expect(Array.from(new Uint8Array(request.publicKey!.challenge as ArrayBuffer))).toEqual([1, 2, 3]);
    expect(post.mock.calls[1][1]).toMatchObject({ challenge: "accountless-challenge", credential: { id: "Cgs", type: "public-key" } });
  });

  it("does not verify when the start response has no WebAuthn options", async () => {
    const credentials = { get: vi.fn(), create: vi.fn() };
    const post = vi.fn(async () => ({ challenge: "c", expiresIn: 300 })) as AuthPost;
    await expect(signInWithPasskey(post, credentials)).rejects.toEqual(new WebAuthnError("no-options"));
    expect(post).toHaveBeenCalledTimes(1);
    expect(credentials.get).not.toHaveBeenCalled();
  });
});

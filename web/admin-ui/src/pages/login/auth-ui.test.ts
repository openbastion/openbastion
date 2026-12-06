import { describe, expect, it, vi, type Mock } from "vitest";
import { addBackupKey, type AuthPost, CeremonyError, Challenge, enrollKey, enrollTotp, readChallenge, signWithKey, submitCode, WebAuthnError } from "@openbastion/auth-ui";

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
    expect(readChallenge(401, { mfa: "required", challenge: "c", factors: ["push", "totp"] })?.factors).toEqual(["totp"]);
    expect(readChallenge(401, { mfa: "required", challenge: "c", factors: ["push"] })).toBeNull();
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

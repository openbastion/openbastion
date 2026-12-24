import { Credentials, register, sign, WebAuthnError } from "./webauthn";

// The second step of a login whose password was right, when the account's roles require a second
// factor (ADR-0062, ADR-0065, ADR-0066), as the public API defines it (docs/api/rest/openapi.yaml,
// /auth/mfa/*). Every path below is the contract's; the package invents none, and the server
// decides everything: these functions only carry the user's proof to it.

// "recovery" (ADR-0177) is never a factor of its own: the server lists it beside a factor the
// account holds, when the account has generated recovery codes and its roles admit one.
export type Factor = "totp" | "webauthn" | "recovery" | "push";

// A challenge the server answered a login with. "required": the account holds a factor its roles
// admit; "enrollment_required": it holds none yet, and an administrator's enrollment code opens
// one. factors lists what this challenge accepts — a strict role admits only "webauthn".
export type Challenge = {
  kind: "required" | "enrollment_required";
  challenge: string;
  factors: Factor[];
  webauthn?: unknown;
  trustDeviceDays?: number;
};

// readChallenge reads the body of a 401 refusal of a login: the challenge when it carries one,
// null for every other refusal — a wrong password is never mistaken for a second-factor step.
// Factors the package does not know are dropped; a challenge left with none is not one.
export function readChallenge(status: number, body: unknown): Challenge | null {
  if (status !== 401) return null;
  const b = body as { mfa?: unknown; challenge?: unknown; factors?: unknown; webauthn?: unknown; trustDeviceDays?: unknown } | null | undefined;
  if ((b?.mfa !== "required" && b?.mfa !== "enrollment_required") || typeof b.challenge !== "string" || b.challenge === "") return null;
  // Before ADR-0065 a challenge did not list its factors: TOTP was the only one.
  const listed: unknown[] = Array.isArray(b.factors) ? b.factors : ["totp"];
  // A recovery code ends a login; it never opens an enrollment.
  const known = (f: unknown): f is Factor => f === "totp" || f === "webauthn" || (f === "recovery" && b.mfa === "required") || (f === "push" && b.mfa === "required");
  const factors = listed.filter(known);
  if (!factors.includes("totp") && !factors.includes("webauthn") && !factors.includes("push")) return null;
  const trustDeviceDays = typeof b.trustDeviceDays === "number" && Number.isInteger(b.trustDeviceDays) && b.trustDeviceDays >= 1 && b.trustDeviceDays <= 30 ? b.trustDeviceDays : undefined;
  return { kind: b.mfa, challenge: b.challenge, factors, webauthn: b.webauthn, trustDeviceDays };
}

// The application's own client: it sends a JSON body to the public API, same origin, and rejects
// on any refusal with an error the application knows how to say.
export type AuthPost = <T>(path: string, body: Record<string, unknown>) => Promise<T>;

export type TokenPair = { accessToken: string; refreshToken?: string; expiresIn?: number };
export type TotpEnrollment = { secret: string; otpauthUri: string };

export const authPaths = {
  verifyCode: "/auth/mfa/verify",
  enroll: "/auth/mfa/enroll",
  confirmCode: "/auth/mfa/enroll/confirm",
  verifyKey: "/auth/mfa/webauthn/verify",
  addKey: "/auth/mfa/webauthn/keys/add",
  confirmKey: "/auth/mfa/webauthn/enroll/confirm",
  verifyRecovery: "/auth/mfa/recovery/verify",
  passkeyStart: "/auth/passkey/start",
  passkeyVerify: "/auth/passkey/verify",
  pushStart: "/auth/mfa/push/start",
  pushPoll: "/auth/mfa/push/poll",
  activate: "/auth/activate",
} as const;

// The kind of key an enrollment asks for (ADR-0176): a security key is a second factor after the
// password; a passkey, discoverable and unlocked by its holder's PIN or biometrics, signs in alone.
export type KeyKind = "security-key" | "passkey";

// kinded adds the kind to an enrollment's body only for a passkey: a security key is the server's
// default, and its body stays the one before ADR-0176.
function kinded(body: Record<string, unknown>, kind?: KeyKind): Record<string, unknown> {
  return kind === "passkey" ? { ...body, kind } : body;
}

// A refusal the package raises itself, before anything is sent: the challenge does not accept this
// factor, or the code is not six digits. The server would refuse too; asking it is pointless.
export class CeremonyError extends Error {
  constructor(readonly reason: "factor-not-offered" | "bad-code" | "no-enrollment-code" | "bad-recovery-code") {
    super(reason);
    this.name = "CeremonyError";
  }
}

const sixDigits = /^[0-9]{6}$/;

function offers(challenge: Challenge, factor: Factor) {
  if (!challenge.factors.includes(factor)) throw new CeremonyError("factor-not-offered");
}

function token(r: TokenPair): TokenPair {
  if (typeof r?.accessToken !== "string" || r.accessToken === "") throw new Error("no access token in the answer");
  return r;
}

// submitCode: the authenticator application's code ends the login (required), or activates the
// secret just received (enrollment_required).
export async function submitCode(post: AuthPost, challenge: Challenge, code: string, trustDevice = false, deviceName = ""): Promise<TokenPair> {
  offers(challenge, "totp");
  if (!sixDigits.test(code)) throw new CeremonyError("bad-code");
  const path = challenge.kind === "required" ? authPaths.verifyCode : authPaths.confirmCode;
  const trust = challenge.kind === "required" && trustDevice && challenge.trustDeviceDays ? { trustDevice: true, ...(deviceName.trim() ? { deviceName: deviceName.trim() } : {}) } : {};
  return token(await post<TokenPair>(path, { challenge: challenge.challenge, code, ...trust }));
}

// A recovery code as the portal shows it (ADR-0177): sixteen characters of Crockford's base32, in
// four groups. The holder may type it with or without dashes and spaces, in either case; O, I and
// L are read as 0, 1 and 1, as the server reads them.
export function normalizeRecoveryCode(code: string): string | null {
  const c = code.replace(/[-\s]/g, "").toUpperCase().replace(/O/g, "0").replace(/[IL]/g, "1");
  return /^[0-9ABCDEFGHJKMNPQRSTVWXYZ]{16}$/.test(c) ? c : null;
}

// submitRecoveryCode (ADR-0177): one of the account's recovery codes ends the login in place of
// the factor the holder lost. The server consumes it whether it is the last or not.
export async function submitRecoveryCode(post: AuthPost, challenge: Challenge, code: string): Promise<TokenPair> {
  if (challenge.kind !== "required") throw new CeremonyError("factor-not-offered");
  offers(challenge, "recovery");
  const normalized = normalizeRecoveryCode(code);
  if (normalized === null) throw new CeremonyError("bad-recovery-code");
  return token(await post<TokenPair>(authPaths.verifyRecovery, { challenge: challenge.challenge, code: normalized }));
}

// signWithKey: one of the account's keys signs the challenge's request options.
export async function signWithKey(post: AuthPost, challenge: Challenge, credentials?: Credentials, trustDevice = false, deviceName = ""): Promise<TokenPair> {
  if (challenge.kind !== "required") throw new CeremonyError("factor-not-offered");
  offers(challenge, "webauthn");
  const credential = await sign(challenge.webauthn, credentials);
  const trust = trustDevice && challenge.trustDeviceDays ? { trustDevice: true, ...(deviceName.trim() ? { deviceName: deviceName.trim() } : {}) } : {};
  return token(await post<TokenPair>(authPaths.verifyKey, { challenge: challenge.challenge, credential, ...trust }));
}

// keyName is the name the holder gives the new key (ADR-0175): optional, sent only when given; the
// server normalizes and bounds it, and refuses the enrollment's end (400) when it is out of bounds.
function named(body: Record<string, unknown>, keyName?: string): Record<string, unknown> {
  return keyName && keyName.trim() !== "" ? { ...body, deviceName: keyName } : body;
}

// addBackupKey (ADR-0066): the current key signs, with an administrator's enrollment code; the
// server turns the challenge into the registration of one more key, which the browser creates.
export async function addBackupKey(post: AuthPost, challenge: Challenge, enrollmentCode: string, credentials?: Credentials, keyName?: string, kind?: KeyKind): Promise<TokenPair> {
  if (challenge.kind !== "required") throw new CeremonyError("factor-not-offered");
  offers(challenge, "webauthn");
  if (enrollmentCode.trim() === "") throw new CeremonyError("no-enrollment-code");
  const credential = await sign(challenge.webauthn, credentials);
  const r = await post<{ webauthn?: unknown }>(authPaths.addKey, kinded({ challenge: challenge.challenge, credential, enrollmentCode }, kind));
  const created = await register(r.webauthn, credentials);
  return token(await post<TokenPair>(authPaths.confirmKey, named({ challenge: challenge.challenge, credential: created }, keyName)));
}

// Start the first-key ceremony. The five-minute server challenge begins here, not while the
// operator is reading the preparation step or entering an optional device name (ADR-0200).
export async function startKeyEnrollment(post: AuthPost, challenge: Challenge, enrollmentCode: string, kind?: KeyKind): Promise<unknown> {
  if (challenge.kind !== "enrollment_required") throw new CeremonyError("factor-not-offered");
  offers(challenge, "webauthn");
  if (enrollmentCode.trim() === "") throw new CeremonyError("no-enrollment-code");
  const r = await post<{ webauthn?: unknown }>(authPaths.enroll, kinded({ challenge: challenge.challenge, enrollmentCode, factor: "webauthn" }, kind));
  if (!r?.webauthn || typeof r.webauthn !== "object") throw new WebAuthnError("no-options");
  return r.webauthn;
}

// Finish only after the browser has created a credential. The server remains the authority that
// validates the challenge and persists the key; a name is optional and travels with confirmation.
export async function confirmKeyEnrollment(post: AuthPost, challenge: Challenge, credential: Record<string, unknown>, keyName?: string): Promise<TokenPair> {
  if (challenge.kind !== "enrollment_required") throw new CeremonyError("factor-not-offered");
  return token(await post<TokenPair>(authPaths.confirmKey, named({ challenge: challenge.challenge, credential }, keyName?.trim())));
}

// Convenience for callers that do not need to expose the individual WebAuthn steps.
export async function enrollKey(post: AuthPost, challenge: Challenge, enrollmentCode: string, credentials?: Credentials, keyName?: string, kind?: KeyKind): Promise<TokenPair> {
  const options = await startKeyEnrollment(post, challenge, enrollmentCode, kind);
  const credential = await register(options, credentials);
  return confirmKeyEnrollment(post, challenge, credential, keyName);
}

// enrollTotp: the secret of the authenticator application, given once; submitCode activates it.
export async function enrollTotp(post: AuthPost, challenge: Challenge, enrollmentCode: string): Promise<TotpEnrollment> {
  if (challenge.kind !== "enrollment_required") throw new CeremonyError("factor-not-offered");
  offers(challenge, "totp");
  if (enrollmentCode.trim() === "") throw new CeremonyError("no-enrollment-code");
  const r = await post<{ secret?: unknown; otpauthUri?: unknown }>(authPaths.enroll, { challenge: challenge.challenge, enrollmentCode, factor: "totp" });
  if (typeof r?.secret !== "string" || r.secret === "") throw new Error("no secret in the answer");
  return { secret: r.secret, otpauthUri: typeof r.otpauthUri === "string" ? r.otpauthUri : "" };
}

// signInWithPasskey (ADR-0176): no identifier, no password. The server gives a challenge bound to
// no account; the browser lets its holder pick a passkey and unlock it (PIN, biometrics); the
// server checks everything — origin, signature, the user's verification, the account — and gives
// the token. The page decides nothing.
export async function signInWithPasskey(post: AuthPost, credentials?: Credentials): Promise<TokenPair> {
  const start = await post<{ challenge?: unknown; webauthn?: unknown }>(authPaths.passkeyStart, {});
  if (typeof start?.challenge !== "string" || start.challenge === "") throw new WebAuthnError("no-options");
  const credential = await sign(start.webauthn, credentials);
  return token(await post<TokenPair>(authPaths.passkeyVerify, { challenge: start.challenge, credential }));
}

// Request approval from an already authenticated session (ADR-0179). The Gateway derives the
// application from the same-origin Referer and adds the source address; neither is client input.
export async function startPushApproval(post: AuthPost, challenge: Challenge): Promise<{ number: string; expiresIn: number }> {
  if (challenge.kind !== "required") throw new CeremonyError("factor-not-offered");
  offers(challenge, "push");
  const result = await post<{ number?: unknown; expiresIn?: unknown }>(authPaths.pushStart, { challenge: challenge.challenge });
  if (typeof result?.number !== "string" || !/^[0-9]{2}$/.test(result.number) || typeof result.expiresIn !== "number" || !Number.isInteger(result.expiresIn) || result.expiresIn < 1 || result.expiresIn > 120) throw new Error("invalid login approval response");
  return { number: result.number, expiresIn: result.expiresIn };
}

// null means the request is still pending; a token means an existing session approved it.
export async function pollPushApproval(post: AuthPost, challenge: Challenge): Promise<TokenPair | null> {
  offers(challenge, "push");
  const result = await post<TokenPair | { status?: unknown }>(authPaths.pushPoll, { challenge: challenge.challenge });
  if ((result as { status?: unknown })?.status === "pending") return null;
  return token(result as TokenPair);
}

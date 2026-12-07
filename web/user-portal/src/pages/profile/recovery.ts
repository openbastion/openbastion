import { sign, type Credentials } from "@openbastion/auth-ui";
import type { Api } from "../../shared/api";
import { readRecoveryCodes, type RecoveryCodesState } from "./devices";

// The holder's recovery codes (ADR-0177): ten codes, shown once, each of which ends one login in
// place of a lost factor. Generating them asks for the factor the account holds — the token alone
// is not enough — and replaces any earlier set. Every answer is read strictly.

export type RecoveryFactor = "totp" | "webauthn";

export interface RecoveryProof {
  challenge: string;
  expiresIn: number;
  factors: RecoveryFactor[];
  webauthn?: unknown;
}

const isObject = (v: unknown): v is Record<string, unknown> => !!v && typeof v === "object" && !Array.isArray(v);
const crockfordGroups = /^[0-9ABCDEFGHJKMNPQRSTVWXYZ]{4}(-[0-9ABCDEFGHJKMNPQRSTVWXYZ]{4}){3}$/;

export function validProof(v: unknown): RecoveryProof | null {
  if (!isObject(v) || typeof v.challenge !== "string" || v.challenge === "" || v.challenge.length > 128) return null;
  if (Object.keys(v).some((k) => !["challenge", "expiresIn", "factors", "webauthn"].includes(k))) return null;
  const e = v.expiresIn;
  if (typeof e !== "number" || !Number.isInteger(e) || e < 1 || e > 600) return null;
  if (!Array.isArray(v.factors) || v.factors.length < 1 || v.factors.length > 2) return null;
  const factors: RecoveryFactor[] = [];
  for (const f of v.factors) {
    if ((f !== "totp" && f !== "webauthn") || factors.includes(f)) return null;
    factors.push(f);
  }
  if (factors.includes("webauthn") && !isObject(v.webauthn)) return null;
  return { challenge: v.challenge, expiresIn: e, factors, ...(factors.includes("webauthn") ? { webauthn: v.webauthn } : {}) };
}

export function validCodes(v: unknown): string[] | null {
  if (!isObject(v) || Object.keys(v).length !== 1 || !Array.isArray(v.codes) || v.codes.length !== 10) return null;
  const codes = v.codes.filter((c): c is string => typeof c === "string" && crockfordGroups.test(c));
  return codes.length === 10 && new Set(codes).size === 10 ? codes : null;
}

export async function loadRecoveryCodes(api: Api, signal: AbortSignal): Promise<RecoveryCodesState | undefined | null> {
  return readRecoveryCodes(await api.request<unknown>("GET", "/auth/me/devices", undefined, signal));
}

export async function startRecoveryCodes(api: Api): Promise<RecoveryProof | null> {
  return validProof(await api.request<unknown>("POST", "/auth/me/recovery-codes/start", {}));
}

// The proof is a code of the authenticator application, or the key's signature of the proof's
// request options; the server says whether it is right.
export async function generateWithCode(api: Api, proof: RecoveryProof, code: string): Promise<string[] | null> {
  return validCodes(await api.request<unknown>("POST", "/auth/me/recovery-codes", { challenge: proof.challenge, code }));
}

export async function generateWithKey(api: Api, proof: RecoveryProof, credentials?: Credentials): Promise<string[] | null> {
  const credential = await sign(proof.webauthn, credentials);
  return validCodes(await api.request<unknown>("POST", "/auth/me/recovery-codes", { challenge: proof.challenge, credential }));
}

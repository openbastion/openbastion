import type { Api } from "../../shared/api";

// The caller's profile (GET /me/profile, ADR-0163 § 4): their identity and the state of their
// second factor, read-only. Read strictly: anything out of the contract rejects it whole, and so
// does another user's profile.

export interface SecurityKey { createdAt: string; lastUsedAt?: string }

export interface Profile {
  id: string;
  username: string;
  displayName: string;
  identitySource: "local" | "oidc" | "saml" | "ldap";
  roles: string[];
  mfa: { totp: boolean; securityKeys: SecurityKey[] };
}

const isDate = (v: unknown): v is string => typeof v === "string" && v.length <= 64 && !Number.isNaN(Date.parse(v));
const isText = (v: unknown, empty: boolean): v is string => typeof v === "string" && (empty || v.length > 0) && v.length <= 1024;
const isObject = (v: unknown): v is Record<string, unknown> => !!v && typeof v === "object" && !Array.isArray(v);
const exactKeys = (o: Record<string, unknown>, keys: string[]) => Object.keys(o).length === keys.length && keys.every((k) => k in o);

export function validProfile(v: unknown, me: string): Profile | null {
  if (!isObject(v) || !exactKeys(v, ["id", "username", "displayName", "identitySource", "roles", "mfa"])) return null;
  if (v.id !== me || !isText(v.username, false) || !isText(v.displayName, true)) return null;
  if (v.identitySource !== "local" && v.identitySource !== "oidc" && v.identitySource !== "saml" && v.identitySource !== "ldap") return null;
  if (!Array.isArray(v.roles) || v.roles.length > 256 || !v.roles.every((r) => isText(r, false))) return null;
  const mfa = v.mfa;
  if (!isObject(mfa) || !exactKeys(mfa, ["totp", "securityKeys"]) || typeof mfa.totp !== "boolean") return null;
  if (!Array.isArray(mfa.securityKeys) || mfa.securityKeys.length > 16) return null;
  const keys: SecurityKey[] = [];
  for (const k of mfa.securityKeys) {
    if (!isObject(k) || !isDate(k.createdAt)) return null;
    const used = "lastUsedAt" in k;
    if (!exactKeys(k, used ? ["createdAt", "lastUsedAt"] : ["createdAt"]) || (used && !isDate(k.lastUsedAt))) return null;
    keys.push(used ? { createdAt: k.createdAt, lastUsedAt: k.lastUsedAt as string } : { createdAt: k.createdAt });
  }
  return { id: v.id, username: v.username, displayName: v.displayName, identitySource: v.identitySource, roles: [...v.roles] as string[], mfa: { totp: mfa.totp, securityKeys: keys } };
}

export async function loadProfile(api: Api, me: string, signal: AbortSignal): Promise<Profile | null> {
  return validProfile(await api.request<unknown>("GET", "/me/profile", undefined, signal), me);
}

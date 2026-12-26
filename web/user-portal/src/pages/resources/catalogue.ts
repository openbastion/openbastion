import { localeCode } from "../../shared/i18n/language";

import { validKinds, type ConditionKind } from "../../shared/conditions";
import { ApiError, type Api } from "../../shared/api";

// The caller's catalogue (ADR-0161, GET /me/accounts): the active accounts on which the
// Authorization Service grants session:create to the token's roles. The portal shows it and
// decides nothing: a catalogue account can still be refused when a session is created. unmet: what
// closes the account to this very request (ADR-0236); it may be open in an hour, or from elsewhere.

export interface UsableAccount { id: string; name: string; protocol: string; approvalRequired: boolean; unmet?: ConditionKind[] }

export type Catalogue =
  | { status: "loading" }
  | { status: "ready"; accounts: UsableAccount[]; truncated: boolean }
  | { status: "expired" }       // 401: the token is no longer accepted
  | { status: "tooMany" }       // 422 too_many_accounts: the Vault refuses to scan more than its bound
  | { status: "unavailable" };  // anything else, an answer outside the contract included

export const MaxCatalogue = 500; // the contract's maxItems

const accountKeys = ["approvalRequired", "id", "name", "protocol"];
const catalogueKeys = ["accounts", "truncated"];

function exactKeys(o: object, keys: string[]): boolean {
  const own = Object.keys(o).sort();
  return own.length === keys.length && own.every((k, i) => k === keys[i]);
}

// validCatalogue holds the answer to the contract — exact fields, types, bound, one row per
// identifier — or rejects it whole: never a partial list (ADR-0161).
export function validCatalogue(v: unknown): { accounts: UsableAccount[]; truncated: boolean } | null {
  if (!v || typeof v !== "object" || Array.isArray(v) || !exactKeys(v, catalogueKeys)) return null;
  const c = v as Record<string, unknown>;
  if (typeof c.truncated !== "boolean" || !Array.isArray(c.accounts) || c.accounts.length > MaxCatalogue) return null;
  const seen = new Set<string>();
  const accounts: UsableAccount[] = [];
  for (const a of c.accounts) {
    if (!a || typeof a !== "object" || Array.isArray(a) || !exactKeys(a, "unmet" in a ? [...accountKeys, "unmet"].sort() : accountKeys)) return null;
    const x = a as Record<string, unknown>;
    if ("unmet" in x && !validKinds(x.unmet)) return null;
    if (typeof x.id !== "string" || x.id === "" || typeof x.name !== "string" || typeof x.protocol !== "string" || typeof x.approvalRequired !== "boolean") return null;
    if (seen.has(x.id)) return null;
    seen.add(x.id);
    accounts.push({ id: x.id, name: x.name, protocol: x.protocol, approvalRequired: x.approvalRequired, ...(validKinds(x.unmet) ? { unmet: x.unmet } : {}) });
  }
  return { accounts, truncated: c.truncated };
}

export async function loadCatalogue(api: Api, token: string, signal: AbortSignal): Promise<Catalogue> {
  try {
    const valid = validCatalogue(await api.requestWithToken<unknown>(token, "GET", "/me/accounts", undefined, signal));
    return valid ? { status: "ready", ...valid } : { status: "unavailable" };
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) return { status: "expired" };
    if (err instanceof ApiError && err.status === 422) return { status: "tooMany" };
    return { status: "unavailable" };
  }
}

// matches: the search runs on what the API exposed, nothing else — the name, the identifier and
// the protocol — without case, and a blank query keeps every row.
export function matches(a: UsableAccount, query: string): boolean {
  const q = query.trim().toLocaleLowerCase(localeCode());
  if (!q) return true;
  return [a.name, a.id, a.protocol].some((f) => f.toLocaleLowerCase(localeCode()).includes(q));
}

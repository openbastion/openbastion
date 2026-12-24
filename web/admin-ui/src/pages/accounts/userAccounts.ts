import { ApiError } from "../../shared/api";

// The user accounts of the public API (/directory/users, ADR-0229): what the screen takes from an
// answer. An answer of another shape is refused whole, never shown in part.

export const userStates = ["active", "pending", "disabled"] as const;
export type UserState = (typeof userStates)[number];

export interface UserAccount {
  id: string;
  username: string;
  displayName: string;
  identitySource: "local" | "oidc" | "ldap";
  identityProvider?: string;
  roles: string[];
  state: UserState;
  disabledAt?: string;
  revision: string;
}

export interface UserPage { items: UserAccount[]; page: number; pageSize: number; totalItems: number }

export interface Activation { code: string; expiresAt: string }

export type Gesture = "create" | "roles" | "disable" | "enable" | "activation-code";

export interface ProofChallenge {
  challenge: string;
  factors: ("totp" | "webauthn")[];
  webauthn?: unknown;
  expiresAt: number;
}

const isText = (v: unknown): v is string => typeof v === "string" && v !== "";
const isTime = (v: unknown): v is string => typeof v === "string" && !Number.isNaN(Date.parse(v));
const isCount = (v: unknown) => Number.isSafeInteger(v) && Number(v) >= 0;
const fields = (v: unknown) => (v && typeof v === "object" ? v : {}) as Record<string, unknown>;

export function validUser(value: unknown): value is UserAccount {
  const u = fields(value);
  return isText(u.id) && isText(u.username) && isText(u.revision) && typeof u.displayName === "string" &&
    ["local", "oidc", "ldap"].includes(u.identitySource as string) &&
    (u.identityProvider === undefined || typeof u.identityProvider === "string") &&
    Array.isArray(u.roles) && u.roles.every(isText) &&
    userStates.includes(u.state as UserState) && (u.disabledAt === undefined || isTime(u.disabledAt));
}

export function validUserPage(value: unknown, page: number): value is UserPage {
  const v = fields(value);
  return v.page === page && isCount(v.pageSize) && Number(v.pageSize) > 0 && isCount(v.totalItems) &&
    Array.isArray(v.items) && v.items.length <= Number(v.totalItems) && v.items.every(validUser);
}

export function readActivation(value: unknown): Activation | undefined {
  const v = fields(value);
  return isText(v.activationCode) && isTime(v.expiresAt) ? { code: v.activationCode, expiresAt: v.expiresAt } : undefined;
}

// readProofChallenge reads the body of a 428, keeping the factors this page can answer with.
export function readProofChallenge(value: unknown, now: number): ProofChallenge | undefined {
  const v = fields(value);
  if (!isText(v.challenge) || !isCount(v.expiresIn) || !Array.isArray(v.factors)) return undefined;
  const key = isText(fields(fields(v.webauthn).publicKey).challenge);
  const factors = (["totp", "webauthn"] as const).filter((f) => (v.factors as unknown[]).includes(f) && (f === "totp" || key));
  return factors.length === 0 ? undefined : { challenge: v.challenge, factors, webauthn: v.webauthn, expiresAt: now + Number(v.expiresIn) * 1000 };
}

// The server's rule for a role name.
export const validRole = (role: string) => /^[a-z0-9_-]{1,64}$/.test(role);

// readRoles splits what was typed on commas and blanks; each role once.
export const readRoles = (typed: string): string[] => [...new Set(typed.split(/[\s,]+/).filter(Boolean))];

// The refusals of the API with words of their own here; the others are shown as they came.
const words = [
  "forbidden", "role_not_assignable", "own_account", "second_factor_unavailable", "second_factor_not_enrolled", "second_factor_refused",
  "no_such_account", "account_changed", "username_taken", "roles_from_provider", "account_not_local", "account_disabled", "second_factor_locked",
];

type Translate = (key: string, values: Record<string, unknown>) => string;

export function refusalText(error: unknown, t: Translate): string {
  if (!(error instanceof ApiError)) return t("users.errors.unavailable", {});
  if (error.status === 429) {
    const seconds = error.retryAfter ?? 60;
    return t(error.message === "second_factor_locked" ? "users.errors.second_factor_locked" : "users.errors.busy", { seconds });
  }
  if (words.includes(error.message)) return t(`users.errors.${error.message}`, {});
  if (error.status >= 500) return t("users.errors.unavailable", {});
  return t("users.errors.refused", { status: error.status, message: error.message });
}

// uncertain: nothing says whether the change was made. Below 500 the server refused it.
export const uncertain = (error: unknown) => !(error instanceof ApiError) || error.status >= 500;

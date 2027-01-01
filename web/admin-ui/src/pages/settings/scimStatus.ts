// GET /directory/scim (ADR-0244): where each provider that declares SCIM stands. An answer of another
// shape is refused whole, never shown in part.

export interface ScimProvider {
  id: string;
  label: string;
  source: "oidc" | "saml";
  requireProvisioned: boolean;
  lastRequestAt?: string;
  activePersons: number;
  inactivePersons: number;
  groups: number;
  secretExpiresAt?: string;
  heldSince?: string;
  confirmedUntil?: string;
  silentReason?: ScimSilence; // once it was told (ADR-0252)
  silentSince?: string;       // absent too for one that never called
}

const silences = ["no_request", "secret_refused", "no_secret"] as const;
export type ScimSilence = (typeof silences)[number];

const isCount = (v: unknown) => Number.isSafeInteger(v) && Number(v) >= 0;
const isTimeOrNone = (v: unknown) => v === undefined || (typeof v === "string" && !Number.isNaN(Date.parse(v)));

function validProvider(value: unknown): value is ScimProvider {
  const p = (value && typeof value === "object" ? value : {}) as Record<string, unknown>;
  return typeof p.id === "string" && p.id !== "" && typeof p.label === "string" && (p.source === "oidc" || p.source === "saml") &&
    typeof p.requireProvisioned === "boolean" && [p.activePersons, p.inactivePersons, p.groups].every(isCount) &&
    [p.lastRequestAt, p.secretExpiresAt, p.heldSince, p.confirmedUntil, p.silentSince].every(isTimeOrNone) &&
    (p.silentReason === undefined || silences.some((reason) => reason === p.silentReason));
}

export function readScimProviders(value: unknown): ScimProvider[] | undefined {
  const providers = (value as { providers?: unknown } | null | undefined)?.providers;
  return Array.isArray(providers) && providers.every(validProvider) ? providers : undefined;
}

const warnBefore = 30 * 24 * 60 * 60 * 1000; // as the alert of the server

export type ScimState = "held" | "noSecret" | "silent" | "never" | "receiving";

// What matters most first: departures that wait, then those that cannot arrive.
export function scimState(p: ScimProvider): ScimState {
  if (p.heldSince) return "held";
  if (!p.secretExpiresAt) return "noSecret";
  if (p.silentReason) return "silent";
  return p.lastRequestAt ? "receiving" : "never";
}

export const secretEndsSoon = (p: ScimProvider, now: number) => p.secretExpiresAt !== undefined && Date.parse(p.secretExpiresAt) - now < warnBefore;

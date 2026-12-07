import type { Api } from "../../shared/api";

// The holder's means of signing in, and their names (GET and PATCH /auth/me/devices, ADR-0175).
// Read strictly: anything out of the contract rejects the whole list. A name is the holder's own
// text: shown as text, never as markup, and it decides nothing.

export interface Device {
  id: string;
  kind: "security-key" | "passkey";
  name: string;
  backupEligible: boolean;
  backedUp: boolean;
  createdAt: string;
  lastUsedAt?: string;
}

// The server's bound, after its normalization (ADR-0175 § 2); the field stops the typing there.
export const maxDeviceName = 64;

const isDate = (v: unknown): v is string => typeof v === "string" && v.length <= 64 && !Number.isNaN(Date.parse(v));
const isObject = (v: unknown): v is Record<string, unknown> => !!v && typeof v === "object" && !Array.isArray(v);
const exactKeys = (o: Record<string, unknown>, keys: string[]) => Object.keys(o).length === keys.length && keys.every((k) => k in o);
const validID = (v: unknown): v is string => typeof v === "string" && /^k_[A-Za-z0-9_-]{22}$/.test(v);

// The state of the holder's recovery codes (ADR-0177), never a code: how many are left, and when
// they were generated. Absent when the account never generated any, or when the installation does
// not offer them.
export interface RecoveryCodesState {
  remaining: number;
  createdAt: string;
}

function validRecovery(v: unknown): RecoveryCodesState | null {
  if (!isObject(v) || !exactKeys(v, ["remaining", "createdAt"]) || !isDate(v.createdAt)) return null;
  const n = v.remaining;
  if (typeof n !== "number" || !Number.isInteger(n) || n < 0 || n > 10) return null;
  return { remaining: n, createdAt: v.createdAt };
}

// readRecoveryCodes: undefined when the answer carries none, null when it carries one out of the
// contract.
export function readRecoveryCodes(v: unknown): RecoveryCodesState | undefined | null {
  if (!isObject(v) || !("recoveryCodes" in v)) return undefined;
  return validRecovery(v.recoveryCodes);
}

export function validDevices(v: unknown): Device[] | null {
  if (!isObject(v) || !Array.isArray(v.devices) || v.devices.length > 32) return null;
  if (!exactKeys(v, "recoveryCodes" in v ? ["devices", "recoveryCodes"] : ["devices"]) || readRecoveryCodes(v) === null) return null;
  const out: Device[] = [];
  const seen = new Set<string>();
  for (const d of v.devices) {
    if (!isObject(d) || !validID(d.id) || seen.has(d.id) || (d.kind !== "security-key" && d.kind !== "passkey")) return null;
    if (typeof d.name !== "string" || [...d.name].length > maxDeviceName || !isDate(d.createdAt)) return null;
    const used = "lastUsedAt" in d;
    if (typeof d.backupEligible !== "boolean" || typeof d.backedUp !== "boolean" || (d.backedUp && !d.backupEligible)) return null;
    const keys = ["id", "kind", "name", "createdAt", "backupEligible", "backedUp", ...(used ? ["lastUsedAt"] : [])];
    if (!exactKeys(d, keys) || (used && !isDate(d.lastUsedAt))) return null;
    seen.add(d.id);
    out.push({ id: d.id, kind: d.kind, name: d.name, createdAt: d.createdAt, backupEligible: d.backupEligible, backedUp: d.backedUp, ...(used ? { lastUsedAt: d.lastUsedAt as string } : {}) });
  }
  return out;
}

export async function loadDevices(api: Api, signal: AbortSignal): Promise<Device[] | null> {
  return validDevices(await api.request<unknown>("GET", "/auth/me/devices", undefined, signal));
}

// renameDevice sends the name as typed: the server normalizes it (NFC, spaces at both ends) and
// refuses one out of bounds (400).
export async function renameDevice(api: Api, id: string, name: string): Promise<void> {
  await api.request<void>("PATCH", `/auth/me/devices/${encodeURIComponent(id)}`, { name });
}

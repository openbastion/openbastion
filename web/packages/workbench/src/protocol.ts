// The messages of a database workbench (ADR-0237, pkg/workbench): JSON over a WebSocket the Gateway
// relays. What comes from the database is hostile: a message outside the contract is not shown at
// all, and nothing here makes anything but text of a value.

export const SUBPROTOCOL = "openbastion.workbench.v1";
export const MAX_STATEMENT_BYTES = 256 * 1024;
export const MAX_CONNECTIONS = 4;

export type Mode = "read_only" | "read_write";
export type Transaction = "idle" | "open" | "failed";
export type State = "ok" | "error" | "cancelled" | "refused" | "unknown";
export type ExploreWhat = "schemas" | "relations" | "columns" | "indexes" | "constraints";
/** The types of key the explorer reads. */
export const keyKinds = ["string", "hash", "list", "set", "zset", "stream"] as const;
export type KeyKind = (typeof keyKinds)[number];
/** A read of the keys. `key` is written as an argument of a command, which can name any bytes. */
export type KeyRead =
  | { what: "keys"; prefix?: string; cursor?: string }
  | { what: "key_type" | "key_expiry"; key: string }
  | { what: "key_value"; key: string; kind: KeyKind; cursor?: string };

/** A read of the collections of a database of documents. */
export type CollectionRead = { what: "collections" } | { what: "collection_indexes"; collection: string };

export interface Ready { type: "ready"; protocol: string; mode: Mode; version: string }
export interface End { type: "end"; code: string }
export interface Column { name: string; type: string }
export interface Failure { message: string; detail?: string; hint?: string; position?: number }
export interface Result {
  type: "result";
  id: string;
  state: State;
  code?: string;
  durationMs: number;
  transaction: Transaction;
  columns: Column[];
  rows: (string | null)[][];
  /** The values that are not whole, as "row,column". */
  cut: ReadonlySet<string>;
  /** Those that are not text: they are written as an argument of a command. */
  quoted: ReadonlySet<string>;
  /** Where a scan goes on. */
  next?: string;
  truncated: boolean;
  rowCount: number;
  tag?: string;
  notices: string[];
  failure?: Failure;
}

export type Request =
  | { type: "query"; id: string; text: string; timeoutSeconds?: number }
  | { type: "explore"; id: string; what: ExploreWhat; schema?: string; relation?: string }
  | ({ type: "explore"; id: string } & (KeyRead | CollectionRead))
  | { type: "cancel"; id: string };

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const isString = (v: unknown): v is string => typeof v === "string";
const isCount = (v: unknown): v is number => typeof v === "number" && Number.isSafeInteger(v) && v >= 0;
const places = (v: unknown): v is number[][] => Array.isArray(v) && v.every((c) => Array.isArray(c) && c.length === 2 && c.every(isCount));
const optionalString = (v: unknown): v is string | undefined => v === undefined || isString(v);
const oneOf = <T extends string>(v: unknown, values: readonly T[]): v is T => isString(v) && (values as readonly string[]).includes(v);

const states: readonly State[] = ["ok", "error", "cancelled", "refused", "unknown"];
const transactions: readonly Transaction[] = ["idle", "open", "failed"];

/** A message of the proxy, or null when it is not one of the contract's. */
export function readMessage(data: unknown): Ready | Result | End | null {
  if (!isString(data)) return null;
  let m: unknown;
  try {
    m = JSON.parse(data);
  } catch {
    return null;
  }
  if (!isObject(m)) return null;
  switch (m.type) {
    case "ready":
      return isString(m.protocol) && oneOf<Mode>(m.mode, ["read_only", "read_write"]) && isString(m.version)
        ? { type: "ready", protocol: m.protocol, mode: m.mode, version: m.version } : null;
    case "end":
      return isString(m.code) ? { type: "end", code: m.code } : null;
    case "result":
      return readResult(m);
    default:
      return null;
  }
}

function readResult(m: Record<string, unknown>): Result | null {
  if (!isString(m.id) || !oneOf(m.state, states) || !oneOf(m.transaction, transactions) || !optionalString(m.code) || !optionalString(m.tag) || !optionalString(m.next)) return null;
  if (!isCount(m.durationMs) || !isCount(m.rowCount) || typeof m.truncated !== "boolean") return null;
  // Go writes an empty list as null.
  const columns = m.columns ?? [], rows = m.rows ?? [], cut = m.cut ?? [], quoted = m.quoted ?? [], notices = m.notices ?? [];
  if (!Array.isArray(columns) || !columns.every((c) => isObject(c) && isString(c.name) && isString(c.type))) return null;
  if (!Array.isArray(rows) || !rows.every((r) => Array.isArray(r) && r.length === columns.length && r.every((v) => v === null || isString(v)))) return null;
  if (!places(cut) || !places(quoted)) return null;
  if (!Array.isArray(notices) || !notices.every(isString)) return null;
  let failure: Failure | undefined;
  if (m.failure !== undefined) {
    const f = m.failure;
    if (!isObject(f) || !isString(f.message) || !optionalString(f.detail) || !optionalString(f.hint) || (f.position !== undefined && !isCount(f.position))) return null;
    failure = { message: f.message, detail: f.detail, hint: f.hint, position: f.position };
  }
  return {
    type: "result", id: m.id, state: m.state, code: m.code, durationMs: m.durationMs, transaction: m.transaction,
    columns: columns as Column[], rows: rows as (string | null)[][], cut: new Set(cut.map((c) => c.join(","))), quoted: new Set(quoted.map((c) => c.join(","))),
    truncated: m.truncated, rowCount: m.rowCount, tag: m.tag, next: m.next, notices, failure,
  };
}

/** A path of this very origin, for the workbench of a session, or nothing. */
export function workbenchUrl(attach: string, location: { protocol: string; host: string; origin: string }): string | null {
  let url: URL;
  try {
    url = new URL(attach, location.origin);
  } catch {
    return null;
  }
  if (url.origin !== location.origin || !/^\/sessions\/[^/]+\/workbench$/.test(url.pathname) || url.search !== "" || url.hash !== "") return null;
  return `${location.protocol === "https:" ? "wss:" : "ws:"}//${location.host}${url.pathname}`;
}

const opaqueAttachId = /^[A-Za-z0-9_-]{32,64}$/;
const opaqueTicket = /^[A-Za-z0-9_-]{43,128}$/;
const keys = (v: Record<string, unknown>) => Object.keys(v).sort().join(",");

export interface Attach { attach: string; attachId: string; protocol: string }

/** The answer of POST /sessions/{id}/connect for a workbench of that very session. */
export function readAttach(v: unknown, sessionId: string): Attach | null {
  if (!isObject(v) || keys(v) !== "attach,attachId,channel,expiresAt,protocol" || v.channel !== "workbench") return null;
  if (!isString(v.protocol) || !isString(v.attachId) || !opaqueAttachId.test(v.attachId)) return null;
  if (v.attach !== `/sessions/${encodeURIComponent(sessionId)}/workbench`) return null;
  return { attach: v.attach, attachId: v.attachId, protocol: v.protocol };
}

/** The one-use ticket of that attach; it lapses within thirty seconds. */
export function readAttachTicket(v: unknown, attach: Attach, now = Date.now()): string | null {
  if (!isObject(v) || keys(v) !== "attachId,channel,expiresAt,protocol,ticket") return null;
  if (v.channel !== "workbench" || v.protocol !== attach.protocol || v.attachId !== attach.attachId) return null;
  if (!isString(v.ticket) || !opaqueTicket.test(v.ticket) || !isString(v.expiresAt)) return null;
  const expiry = Date.parse(v.expiresAt);
  return expiry > now && expiry <= now + 30_000 ? v.ticket : null;
}

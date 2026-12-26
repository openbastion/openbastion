import type { KeyKind, Result } from "./protocol";

// The commands the Redis workbench writes. They are shown before they run, and recorded like those
// that are typed.

/** The protocol of Redis and Valkey accounts. */
export const REDIS = "redis";

const encoder = new TextEncoder();
const short: Record<string, string> = { "\n": "\\n", "\r": "\\r", "\t": "\\t", '"': '\\"', "\\": "\\\\" };

/** Writes a text as one argument, whatever it holds: what redis-cli and the proxy read is that text. */
export function quoteArgument(value: string): string {
  if (value !== "" && !/[\p{C}\p{Z}"'\\]/u.test(value)) return value;
  // What cannot be seen is written by its bytes: a command is shown as it is.
  const written = [...value].map((c) => short[c] ?? (c !== " " && /[\p{C}\p{Z}]/u.test(c) ? [...encoder.encode(c)].map((b) => `\\x${b.toString(16).padStart(2, "0")}`).join("") : c));
  return `"${written.join("")}"`;
}

/** A value of an answer as an argument, or null when it is not whole. */
export function argumentOf(result: Result, row: number, column: number): string | null {
  const value = result.rows[row]?.[column] ?? null, place = `${row},${column}`;
  if (value === null || result.cut.has(place)) return null;
  return result.quoted.has(place) ? value : quoteArgument(value);
}

const drastic = /^(flushall|flushdb|swapdb|shutdown|replicaof|slaveof|failover|debug|migrate|keys|(config\s+(set|rewrite))|((script|function)\s+flush)|(acl\s+(setuser|deluser|load)))\b/i;

/**
 * Whether to ask before running it: it touches the whole database, or the server itself. A comfort of
 * the page and not a control (ADR-0237 §15): what the account may do is the target's.
 */
export const isDrasticCommand = (line: string): boolean => drastic.test(line.replace(/["']/g, "").trim());

/** How many entries of a key the proxy reads at a time. */
export const KEY_PAGE = 100;

/** Where the next page of a key starts, or null after the last one. */
export function nextPage(kind: KeyKind, from: string, page: Result): string | null {
  if (kind === "hash" || kind === "set") return page.next || null;
  if (kind === "list" || kind === "zset") return page.rows.length === 0 || (page.rows.length < KEY_PAGE && !page.truncated) ? null : String(Number(from || "0") + page.rows.length);
  if (kind === "stream") {
    const ids = new Set(page.rows.map((row) => row[0]));
    return !page.truncated && ids.size < KEY_PAGE ? null : page.rows.at(-1)?.[0] ?? null;
  }
  return null;
}

/** What may be done to one entry of a key: a new value to write, and its removal. */
export interface EntryChange { value: string; write: (value: string) => string }
export interface EntryActions { change: EntryChange | null; remove: string | null }

/** The commands for the entry on a row, where `key` is an argument. A value that is not whole, or that a text field would alter, is not changed. */
export function entryActions(kind: KeyKind, key: string, from: string, page: Result, row: number): EntryActions {
  const name = argumentOf(page, row, 0);
  const last = page.columns.length - 1;
  const value = page.rows[row][last], place = `${row},${last}`;
  const change = (write: (value: string) => string): EntryChange | null =>
    value === null || page.cut.has(place) || page.quoted.has(place) || value.includes("\r") ? null : { value, write: (v) => write(quoteArgument(v)) };
  switch (kind) {
    case "string": return { change: change((v) => `SET ${key} ${v} KEEPTTL`), remove: null };
    case "hash": return name === null ? { change: null, remove: null } : { change: change((v) => `HSET ${key} ${name} ${v}`), remove: `HDEL ${key} ${name}` };
    case "list": return { change: change((v) => `LSET ${key} ${Number(from || "0") + row} ${v}`), remove: null };
    case "set": return { change: null, remove: name === null ? null : `SREM ${key} ${name}` };
    case "zset": return name === null ? { change: null, remove: null } : { change: change((v) => `ZADD ${key} XX ${v} ${name}`), remove: `ZREM ${key} ${name}` };
    case "stream": return { change: null, remove: name === null ? null : `XDEL ${key} ${name}` };
  }
}

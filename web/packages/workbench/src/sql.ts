import { PostgreSQL, type SQLDialect } from "@codemirror/lang-sql";

// What each engine of the SQL workbench writes its own way. The statements built here are shown to
// the person before they run, and recorded like any other.
export interface Dialect {
  editor: SQLDialect;
  /** The schema shown first. */
  home: string;
  identifier: (name: string) => string;
  literal: (value: string) => string;
  explain: (statement: string) => string;
  begin: string;
  commit: string;
  rollback: string;
}

const postgresql: Dialect = {
  editor: PostgreSQL,
  home: "public",
  identifier: (name) => `"${name.replaceAll('"', '""')}"`,
  // E'' reads a backslash the same way whatever standard_conforming_strings says.
  literal: (value) => (value.includes("\\") ? `E'${value.replaceAll("\\", "\\\\").replaceAll("'", "''")}'` : `'${value.replaceAll("'", "''")}'`),
  explain: (statement) => `EXPLAIN ${statement}`,
  begin: "BEGIN",
  commit: "COMMIT",
  rollback: "ROLLBACK",
};

const dialects: Record<string, Dialect> = { postgresql };

export const isWorkbenchProtocol = (protocol: string): boolean => Object.hasOwn(dialects, protocol);
export const dialectOf = (protocol: string): Dialect => (isWorkbenchProtocol(protocol) ? dialects[protocol] : postgresql);

export interface Relation { schema: string; name: string }

const qualified = (d: Dialect, r: Relation) => `${d.identifier(r.schema)}.${d.identifier(r.name)}`;

export const selectRows = (d: Dialect, r: Relation): string => `SELECT * FROM ${qualified(d, r)} LIMIT 100`;

/** One cell, in the row its primary key names. */
export function updateCell(d: Dialect, r: Relation, column: string, value: string | null, key: readonly (readonly [string, string])[]): string {
  const where = key.map(([name, v]) => `${d.identifier(name)} = ${d.literal(v)}`).join(" AND ");
  return `UPDATE ${qualified(d, r)} SET ${d.identifier(column)} = ${value === null ? "NULL" : d.literal(value)} WHERE ${where}`;
}

/** The columns of "PRIMARY KEY (id, "Other")", as pg_get_constraintdef writes them. */
export function primaryKey(definitions: readonly (string | null)[]): string[] {
  for (const definition of definitions) {
    const list = /^PRIMARY KEY \((.*?)\)(?: INCLUDE .*)?(?: DEFERRABLE.*)?$/.exec(definition ?? "")?.[1];
    if (list !== undefined) return (list.match(/"(?:[^"]|"")*"|[^",\s]+/g) ?? []).map((n) => (n.startsWith('"') ? n.slice(1, -1).replaceAll('""', '"') : n));
  }
  return [];
}

// Comments and quoted text left out, so that a word inside them says nothing.
const bare = (statement: string) => statement.replace(/--[^\n]*|\/\*[\s\S]*?\*\/|'(?:[^']|'')*'|"(?:[^"]|"")*"|\$(\w*)\$[\s\S]*?\$\1\$/g, " ");

/**
 * Whether to ask before running it: it removes a whole object, or writes every row of a table. A
 * comfort of the page and not a control (ADR-0237 §15): what the account may do is the target's.
 */
export function isDrastic(statement: string): boolean {
  const s = bare(statement);
  return /^\s*(drop|truncate|alter)\b/i.test(s) || (/\b(delete\s+from|update)\b/i.test(s) && !/\bwhere\b/i.test(s) && !/^\s*(select|create|grant|revoke)\b/i.test(s));
}

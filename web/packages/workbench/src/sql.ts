import { MSSQL, MySQL, PostgreSQL, type SQLDialect } from "@codemirror/lang-sql";
import { MONGODB } from "./mongo";
import { REDIS } from "./redis";

// What each engine of the SQL workbench writes its own way. The statements built here are shown to
// the person before they run, and recorded like any other.
export interface Dialect {
  editor: SQLDialect;
  /** The schema shown first; null for the first the explorer lists. */
  home: string | null;
  identifier: (name: string) => string;
  /** A value as the grid shows it, for a column of this type. */
  literal: (value: string, type: string) => string;
  /** The first rows of a relation, already written as the engine names it. */
  first: (relation: string) => string;
  /** The types whose values a text does not write back as they were. */
  notWritten?: ReadonlySet<string>;
  /** A text is cut in batches, by lines that say GO, and not in statements. */
  batches?: boolean;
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
  first: (relation) => `SELECT * FROM ${relation} LIMIT 100`,
  explain: (statement) => `EXPLAIN ${statement}`,
  begin: "BEGIN",
  commit: "COMMIT",
  rollback: "ROLLBACK",
};

const hex = (text: string) => Array.from(new TextEncoder().encode(text), (b) => b.toString(16).padStart(2, "0")).join("");

// The types whose values the proxy writes 0x…: as a text, they would be other bytes.
const mysqlBytes = new Set(["binary", "varbinary", "blob", "bit", "geometry"]);

// MySQL and MariaDB.
const mysql: Dialect = {
  editor: MySQL,
  home: null,
  identifier: (name) => `\`${name.replaceAll("`", "``")}\``,
  // A backslash is read in two ways, as the target is set: a text with one is written in hexadecimal.
  literal: (value, type) => {
    if (mysqlBytes.has(type) && /^0x([0-9a-f]{2})+$/i.test(value)) return value;
    return value.includes("\\") ? `CONVERT(0x${hex(value)} USING utf8mb4)` : `'${value.replaceAll("'", "''")}'`;
  },
  first: (relation) => `SELECT * FROM ${relation} LIMIT 100`,
  explain: (statement) => `EXPLAIN ${statement}`,
  begin: "START TRANSACTION",
  commit: "COMMIT",
  rollback: "ROLLBACK",
};

// The types SQL Server reads back from 0x…: as a text, they would be other bytes.
const sqlserverBytes = new Set(["binary", "varbinary", "image", "geometry", "geography", "hierarchyid"]);

const sqlserver: Dialect = {
  editor: MSSQL,
  home: null,
  identifier: (name) => `[${name.replaceAll("]", "]]")}]`,
  // N'' keeps every character, whatever the code page of the database.
  literal: (value, type) => (sqlserverBytes.has(type) && /^0x([0-9a-f]{2})*$/i.test(value) ? value : `N'${value.replaceAll("'", "''")}'`),
  first: (relation) => `SELECT TOP (100) * FROM ${relation}`,
  notWritten: new Set(["sql_variant"]),
  batches: true,
  // The proxy cuts these two batches, and asks for the plan alone.
  explain: (statement) => `SET SHOWPLAN_ALL ON\nGO\n${statement}`,
  begin: "BEGIN TRANSACTION",
  commit: "COMMIT",
  rollback: "ROLLBACK",
};

const dialects: Record<string, Dialect> = { postgresql, mysql, sqlserver };

/** Whether a session of this protocol opens a workbench: one of SQL, or that of Redis or MongoDB. */
export const isWorkbenchProtocol = (protocol: string): boolean => protocol === REDIS || protocol === MONGODB || Object.hasOwn(dialects, protocol);
export const dialectOf = (protocol: string): Dialect => (Object.hasOwn(dialects, protocol) ? dialects[protocol] : postgresql);

export interface Relation { schema: string; name: string }

const qualified = (d: Dialect, r: Relation) => `${d.identifier(r.schema)}.${d.identifier(r.name)}`;

export const selectRows = (d: Dialect, r: Relation): string => d.first(qualified(d, r));

/** A column, and a value of it. */
export interface Value<T = string> { name: string; type: string; value: T }

/** One cell, in the row its primary key names. */
export function updateCell(d: Dialect, r: Relation, cell: Value<string | null>, key: readonly Value[]): string {
  const where = key.map((k) => `${d.identifier(k.name)} = ${d.literal(k.value, k.type)}`).join(" AND ");
  return `UPDATE ${qualified(d, r)} SET ${d.identifier(cell.name)} = ${cell.value === null ? "NULL" : d.literal(cell.value, cell.type)} WHERE ${where}`;
}

/** The columns of "PRIMARY KEY (id, "Other")", as the explorer reads them: the quotes are the engine's. */
export function primaryKey(definitions: readonly (string | null)[]): string[] {
  for (const definition of definitions) {
    const list = /^PRIMARY KEY \((.*?)\)(?: INCLUDE .*)?(?: DEFERRABLE.*)?$/.exec(definition ?? "")?.[1];
    if (list !== undefined) return (list.match(/"(?:[^"]|"")*"|`(?:[^`]|``)*`|\[(?:[^\]]|\]\])*\]|[^"`[,\s]+/g) ?? []).map((n) => (/^["`[]/.test(n) ? n.slice(1, -1).replaceAll(n.slice(-1).repeat(2), n.slice(-1)) : n));
  }
  return [];
}

// Comments and quoted text left out, so that a word inside them says nothing.
const bare = (statement: string) => statement.replace(/--[^\n]*|\/\*[\s\S]*?\*\/|'(?:[^']|'')*'|"(?:[^"]|"")*"|`[^`]*`|\[[^\]]*\]|\$(\w*)\$[\s\S]*?\$\1\$/g, " ");

/**
 * Whether to ask before running it: it removes a whole object, or writes every row of a table. A
 * comfort of the page and not a control (ADR-0237 §15): what the account may do is the target's.
 */
export function isDrastic(statement: string): boolean {
  // A batch holds several statements, that nothing has to separate but a line.
  return bare(statement).split(/;|\n(?=\s*(?:select|insert|update|delete|drop|truncate|alter|create|exec)\b)/i).some((s) =>
    /^\s*(drop|truncate|alter)\b/i.test(s) || (/^\s*delete\b|\b(delete\s+from|update)\b/i.test(s) && !/\bwhere\b/i.test(s) && !/^\s*(select|create|grant|revoke)\b/i.test(s)));
}

const separator = /^[ \t]*go(?:[ \t]+\d+)?[ \t]*(?:--.*)?$/i;

/** Whether the last line of a text says GO. */
export const endsBatch = (text: string): boolean => separator.test(text.slice(text.lastIndexOf("\n") + 1));

/** The batch the position is in, or has just left; GO is a word of the tools, that no server knows. */
export function batchAt(text: string, position: number): string {
  let batch: string[] = [], found = "", at = 0;
  for (const line of [...text.split("\n"), "GO"]) {
    if (!separator.test(line)) batch.push(line);
    else {
      const whole = batch.join("\n").trim();
      if (whole !== "") found = whole;
      if (found !== "" && at + line.length >= position) break;
      batch = [];
    }
    at += line.length + 1;
  }
  return found;
}

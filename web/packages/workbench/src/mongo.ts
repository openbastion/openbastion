// The commands the MongoDB workbench writes, in Extended JSON. They are shown before they run, and
// recorded like those that are typed. What is written by hand, and what the target answered, is copied
// as it is: reading a number to write it again could round it.

/** The protocol of MongoDB accounts. */
export const MONGODB = "mongodb";

const parsed = (text: string): unknown => {
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
};
const isObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const tokens = (text: string): string[] => text.match(/"(?:[^"\\]|\\.)*"|[{}[\],:]|[^\s"{}[\],:]+/g) ?? [];

/** The members of a JSON object, each value as it is written; null for anything else. */
export function members(text: string): { name: string; value: string }[] | null {
  if (!isObject(parsed(text))) return null;
  const all: { name: string; value: string }[] = [];
  let depth = 0, name: string | null = null, value = "";
  for (const token of tokens(text)) {
    if (token === "}" || token === "]") depth--;
    if (depth === 1 && name === null) name = token === "," ? null : (parsed(token) as string);
    else if (depth === 1 && token === "," && name !== null) { all.push({ name, value }); name = null; value = ""; }
    else if (depth >= 1 && !(depth === 1 && token === ":" && value === "")) value += token;
    if (token === "{" || token === "[") depth++;
  }
  if (name !== null) all.push({ name, value });
  return all;
}

/** The same JSON on several lines. A text that is not whole JSON, as a document cut short, stays as it is. */
export function pretty(text: string): string {
  if (parsed(text) === undefined) return text;
  const all = tokens(text);
  let out = "", depth = 0;
  const line = () => { out += "\n" + "  ".repeat(depth); };
  for (let i = 0; i < all.length; i++) {
    const token = all[i];
    // {} and [] as they are, and so a value that Extended JSON wraps: {"$oid":"…"}.
    const wrapped = token === "{" && /^"\$/.test(all[i + 1] ?? "") && !/[{[]/.test(all[i + 3]?.[0] ?? "{") && all[i + 4] === "}";
    if (wrapped) { out += `{ ${all[i + 1]}: ${all[i + 3]} }`; i += 4; }
    else if ((token === "{" && all[i + 1] === "}") || (token === "[" && all[i + 1] === "]")) { out += token + all[i + 1]; i++; }
    else if (token === "{" || token === "[") { out += token; depth++; line(); }
    else if (token === "}" || token === "]") { depth--; line(); out += token; }
    else if (token === ",") { out += token; line(); }
    else out += token === ":" ? ": " : token;
  }
  return out;
}

/** What is asked by a search. Every field is written by hand; an empty one is not sent. */
export interface Search { collection: string; filter: string; projection: string; sort: string; limit: string; skip: string }
/** The field that cannot be read. */
export type Wrong = "collection" | "filter" | "projection" | "sort" | "limit" | "skip" | "pipeline";
export type Written = { command: string } | { wrong: Wrong };

const whole = /^(0|[1-9][0-9]{0,8})$/;

export function findCommand(search: Search): Written {
  if (search.collection === "") return { wrong: "collection" };
  let command = `{"find": ${JSON.stringify(search.collection)}`;
  for (const name of ["filter", "projection", "sort"] as const) {
    const text = search[name].trim();
    if (text === "") continue;
    if (!isObject(parsed(text))) return { wrong: name };
    command += `, "${name}": ${text}`;
  }
  for (const name of ["skip", "limit"] as const) {
    const text = search[name].trim();
    if (text === "") continue;
    if (!whole.test(text)) return { wrong: name };
    command += `, "${name}": ${text}`;
  }
  return { command: `${command}}` };
}

export function aggregateCommand(collection: string, pipeline: string): Written {
  if (collection === "") return { wrong: "collection" };
  if (!Array.isArray(parsed(pipeline))) return { wrong: "pipeline" };
  return { command: `{"aggregate": ${JSON.stringify(collection)}, "pipeline": ${pipeline.trim()}, "cursor": {}}` };
}

/** The plan of a command, which is not run. */
export const explainCommand = (command: string): string => `{"explain": ${command}, "verbosity": "queryPlanner"}`;

/** Whether a search shows whole documents: one that is not whole would lose what is not shown if it were written back. */
export const showsWhole = (search: Search): boolean => search.projection.trim() === "";

export const insertCommand = (collection: string, document: string): string | null =>
  isObject(parsed(document)) ? `{"insert": ${JSON.stringify(collection)}, "documents": [${document.trim()}]}` : null;

/** What may be done to a document that is shown whole. Its _id tells it apart, and stays. */
export function documentActions(collection: string, shown: string): { replace: (document: string) => string | null; remove: string } | null {
  const id = members(shown)?.find((m) => m.name === "_id")?.value;
  if (id === undefined) return null;
  const only = `{"_id": {"$eq": ${id}}}`;
  return {
    replace: (document) => (isObject(parsed(document)) ? `{"update": ${JSON.stringify(collection)}, "updates": [{"q": ${only}, "u": ${document.trim()}}]}` : null),
    remove: `{"delete": ${JSON.stringify(collection)}, "deletes": [{"q": ${only}, "limit": 1}]}`,
  };
}

const wide = new Set(["drop", "dropDatabase", "dropIndexes", "deleteIndexes", "renameCollection", "convertToCapped", "collMod", "shutdown", "fsync", "dropUser", "dropAllUsersFromDatabase", "dropRole", "dropAllRolesFromDatabase"]);
const everything = (v: unknown): boolean => isObject(v) && Object.keys(v).length === 0;

/**
 * Whether to ask before running it: it removes or changes a whole collection, or the server itself. A
 * comfort of the page and not a control (ADR-0237 §15): what the account may do is the target's.
 */
export function isDrasticDocument(text: string): boolean {
  const command = parsed(text);
  if (!isObject(command)) return false;
  const [name] = Object.keys(command);
  const list = (v: unknown): Record<string, unknown>[] => (Array.isArray(v) ? v.filter(isObject) : []);
  switch (name) {
    case "delete": return list(command.deletes).some((d) => everything(d.q) && d.limit !== 1);
    case "update": return list(command.updates).some((u) => everything(u.q) && u.multi === true);
    case "aggregate": return list(command.pipeline).some((stage) => "$out" in stage || "$merge" in stage);
    default: return name !== undefined && wide.has(name);
  }
}

/** Whether the list of collections may no longer be the one shown. */
export const changesCollections = (command: string): boolean => /^\s*\{\s*"(insert|create|drop|dropDatabase|renameCollection)"/.test(command) || /"\$(out|merge)"/.test(command);

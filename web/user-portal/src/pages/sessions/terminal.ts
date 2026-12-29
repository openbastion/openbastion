import type { Snippet } from "../../shared/api";

// The person's snippets, as the server gives them.
const onlyKeys = (value: Record<string, unknown>, keys: readonly string[]) => Object.keys(value).every((key) => keys.includes(key)) && keys.every((key) => Object.hasOwn(value, key));
const snippetIDPattern = /^snp_[0-9a-f]{32}$/;
const snippetControl = /[\u0000-\u001f\u007f-\u009f\u2028\u2029]/u;

export function validSnippet(value: unknown): Snippet | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const v = value as Record<string, unknown>;
  if (!onlyKeys(v, ["id", "title", "text", "createdAt", "updatedAt"])) return null;
  if (typeof v.id !== "string" || !snippetIDPattern.test(v.id)) return null;
  if (typeof v.title !== "string" || !v.title.trim() || new TextEncoder().encode(v.title).length > 80 || snippetControl.test(v.title)) return null;
  if (typeof v.text !== "string" || !v.text.trim() || new TextEncoder().encode(v.text).length > 4096 || snippetControl.test(v.text)) return null;
  if (typeof v.createdAt !== "string" || !Number.isFinite(Date.parse(v.createdAt))) return null;
  if (typeof v.updatedAt !== "string" || !Number.isFinite(Date.parse(v.updatedAt))) return null;
  return { id: v.id, title: v.title, text: v.text, createdAt: v.createdAt, updatedAt: v.updatedAt };
}

export function validSnippetList(value: unknown): Snippet[] | null {
  if (!Array.isArray(value) || value.length > 50) return null;
  const snippets: Snippet[] = [];
  const ids = new Set<string>();
  for (const item of value) {
    const snippet = validSnippet(item);
    if (!snippet || ids.has(snippet.id)) return null;
    ids.add(snippet.id);
    snippets.push(snippet);
  }
  return snippets;
}

export function validSnippetListResponse(value: unknown): Snippet[] | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const response = value as Record<string, unknown>;
  if (!onlyKeys(response, ["snippets"])) return null;
  return validSnippetList(response.snippets);
}

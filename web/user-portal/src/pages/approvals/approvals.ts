import type { Api } from "../../shared/api";
import { validSession, type MySession } from "../sessions/sessions";

// The requests the caller can decide now (GET /sessions?status=pending_approval, ADR-0012,
// ADR-0138): the server lists what this caller may decide and nothing else — empty for whoever has
// no authority, never 403. The portal shows the page and decides nothing; approve and reject are
// the Broker's to grant (POST /sessions/{id}/approve, /reject).

export const ApprovalPageSize = 100;

export interface ApprovalsPage { requests: MySession[]; truncated: boolean }

// validApprovals rejects a page whole: a row outside the contract, a row that is not pending, the
// caller's own request or one made for them (never theirs to decide), the same request twice, more rows than asked.
export function validApprovals(v: unknown, me: string): ApprovalsPage | null {
  if (!v || typeof v !== "object" || Array.isArray(v)) return null;
  const p = v as Record<string, unknown>;
  if (!Array.isArray(p.items) || p.items.length > ApprovalPageSize) return null;
  if (p.truncated !== undefined && typeof p.truncated !== "boolean") return null;
  const seen = new Set<string>();
  const requests: MySession[] = [];
  for (const raw of p.items) {
    const s = validSession(raw);
    if (!s || s.status !== "pending_approval" || s.requestedBy === me || s.onBehalfOf === me || s.requestedBy === "" || seen.has(s.id)) return null;
    seen.add(s.id);
    requests.push(s);
  }
  return { requests, truncated: p.truncated === true };
}

export async function loadApprovals(api: Api, me: string, signal: AbortSignal): Promise<ApprovalsPage | null> {
  const q = new URLSearchParams({ status: "pending_approval", page: "1", pageSize: String(ApprovalPageSize) });
  return validApprovals(await api.request<unknown>("GET", `/sessions?${q.toString()}`, undefined, signal), me);
}

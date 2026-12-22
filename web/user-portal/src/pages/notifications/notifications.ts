import { ApiError, type Api } from "../../shared/api";
import { loadPage, type MySession } from "../sessions/sessions";

// What needs the caller's attention, from the routes the portal already reads: their requests
// awaiting a decision (GET /me/sessions?status=pending_approval) and their active sessions
// (GET /me/sessions?status=active). Nothing is stored and nothing is inferred: a session that
// ends soon is one whose own deadline says so. A prompt that is not a notification — a sign-in
// waiting for approval (ADR-0179) — stays the shell's persistent banner, not a line here.

export const ExpiringSoonMs = 15 * 60_000;

export type AttentionRead =
  | { phase: "loading" }
  | { phase: "ready"; pending: MySession[]; active: MySession[] }
  | { phase: "expired" }
  | { phase: "unavailable" };

export async function loadAttention(api: Api, requester: string, signal: AbortSignal): Promise<AttentionRead> {
  try {
    const [pending, active] = await Promise.all([
      loadPage(api, requester, "pending_approval", "", signal),
      loadPage(api, requester, "active", "", signal),
    ]);
    // A page outside the contract is refused whole: never a partial list of what needs attention.
    if (!pending || !active) return { phase: "unavailable" };
    return { phase: "ready", pending: pending.sessions, active: active.sessions };
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) return { phase: "expired" };
    return { phase: "unavailable" };
  }
}

// expiringSoon: the active sessions whose own deadline falls within the window, soonest first.
export function expiringSoon(active: MySession[], now: number): MySession[] {
  return active
    .filter((s) => Date.parse(s.expiresAt) - now <= ExpiringSoonMs)
    .sort((a, b) => Date.parse(a.expiresAt) - Date.parse(b.expiresAt));
}

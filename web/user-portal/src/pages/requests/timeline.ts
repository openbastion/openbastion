import type { MySession } from "../sessions/sessions";

// timelineOf: the steps of a request, from what the API returned and nothing else (ADR-0075 § 9).
// The contract gives no creation date: the first step has none. A decision has a date only when
// the server gave one (decidedAt); a refusal without it was decided at creation, by a policy or
// for want of an approver.
export type Step = { kind: "requested" | "breakGlass" | "waiting" | "approved" | "rejected" | "denied" | "active" | "expired" | "terminated"; at?: string; current?: boolean };

export function timelineOf(s: MySession): Step[] {
  const steps: Step[] = [{ kind: "requested" }];
  if (s.breakGlass) steps.push({ kind: "breakGlass" });
  if (s.decidedAt) steps.push({ kind: s.status === "denied" ? "rejected" : "approved", at: s.decidedAt, current: s.status === "denied" });
  switch (s.status) {
    case "pending_approval": steps.push({ kind: "waiting", at: s.expiresAt, current: true }); break;
    case "denied": if (!s.decidedAt) steps.push({ kind: "denied", current: true }); break;
    case "active": steps.push({ kind: "active", at: s.expiresAt, current: true }); break;
    case "expired": steps.push({ kind: "expired", at: s.expiresAt, current: true }); break;
    case "terminated": steps.push({ kind: "terminated", current: true }); break;
  }
  return steps;
}

// The access policies of the public API (/policies, ADR-0225): what the screen takes from an answer.
// An answer of another shape is refused whole, never shown in part.

export interface Candidate { name: string; role: string; resourcePattern: string; actionPattern: string; effect: string }
export interface Policy extends Candidate { id: string; createdBy: string; createdAt: string }
export interface PolicyPage { items: Policy[]; page: number; pageSize: number; totalItems: number }

export const outcomes = ["allowed", "denied_by_policy", "no_policy"] as const;
export type Outcome = (typeof outcomes)[number];
export const parts = ["decides", "overridden", "inert"] as const;
export type Part = (typeof parts)[number];

export interface Explanation {
  outcome: Outcome;
  roles: string[];
  policies: { policy: Policy; part: Part }[];
  totalPolicies: number;
  userActive?: boolean;
}

export const refusals = ["invalid_effect", "invalid_text", "invalid_pattern", "break_glass_not_named", "right_missing", "locks_author_out", "already_exists"] as const;
export const withdrawalRefusals = ["right_missing", "locks_author_out", "not_found"] as const;
type Refusal = (typeof refusals)[number] | (typeof withdrawalRefusals)[number];
export interface Overlaps { policies: Policy[]; total: number }
export interface Simulation {
  refusal?: Refusal;
  redundant?: Policy;
  overlaps: { sameRole: Overlaps; otherRoles: Overlaps };
  questions: { before: { outcome: Outcome }; after: { outcome: Outcome } }[];
}

const isText = (v: unknown): v is string => typeof v === "string" && v !== "";
const isCount = (v: unknown): v is number => Number.isSafeInteger(v) && Number(v) >= 0;
const fields = (v: unknown) => (v && typeof v === "object" ? v : {}) as Record<string, unknown>;

export function validPolicy(value: unknown): value is Policy {
  const p = fields(value);
  return [p.id, p.name, p.role, p.resourcePattern, p.actionPattern].every(isText) && (p.effect === "allow" || p.effect === "deny") &&
    typeof p.createdBy === "string" && typeof p.createdAt === "string" && !Number.isNaN(Date.parse(p.createdAt));
}

export function validPolicyPage(value: unknown, page: number): value is PolicyPage {
  const v = fields(value);
  return v.page === page && isCount(v.pageSize) && v.pageSize > 0 && isCount(v.totalItems) &&
    Array.isArray(v.items) && v.items.length <= v.totalItems && v.items.every(validPolicy);
}

// `allowed` repeats what `outcome` says: an answer that contradicts itself is not shown.
function validAnswer(value: unknown): boolean {
  const a = fields(value);
  return outcomes.includes(a.outcome as Outcome) && a.allowed === (a.outcome === "allowed");
}

export function validExplanation(value: unknown, ofUser: boolean): value is Explanation {
  const v = fields(value);
  return validAnswer(v) && Array.isArray(v.roles) && v.roles.every(isText) && isCount(v.totalPolicies) &&
    Array.isArray(v.policies) && v.policies.length <= v.totalPolicies &&
    v.policies.every((a) => validPolicy(fields(a).policy) && parts.includes(fields(a).part as Part)) &&
    (ofUser ? typeof v.userActive === "boolean" : v.userActive === undefined);
}

function validOverlaps(value: unknown): value is Overlaps {
  const v = fields(value);
  return isCount(v.total) && Array.isArray(v.policies) && v.policies.length <= v.total && v.policies.every(validPolicy);
}

export function validSimulation(value: unknown, questions: number, known: readonly unknown[] = refusals): value is Simulation {
  const v = fields(value);
  const overlaps = fields(v.overlaps);
  return (v.refusal === undefined || known.includes(v.refusal)) &&
    (v.redundant === undefined || validPolicy(v.redundant)) && validOverlaps(overlaps.sameRole) && validOverlaps(overlaps.otherRoles) &&
    Array.isArray(v.questions) && v.questions.length === questions && v.questions.every((q) => validAnswer(fields(q).before) && validAnswer(fields(q).after));
}

export const readRoleNames = (typed: string): string[] => [...new Set(typed.split(",").map((role) => role.trim()).filter(Boolean))];

export const isExact = (pattern: string) => pattern !== "" && !pattern.includes("*");

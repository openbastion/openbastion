// The access policies of the public API (/policies, ADR-0225): what the screen takes from an answer.
// An answer of another shape is refused whole, never shown in part.

import { validKinds, type ConditionKind } from "../../shared/conditions";

export const weekdays = ["mon", "tue", "wed", "thu", "fri", "sat", "sun"] as const;
export type Weekday = (typeof weekdays)[number];
// When, from where and after which sign-in an authorization is open (ADR-0236). unreadable: written by
// a later version of the server, which then grants nothing by it.
export type Conditions = { unreadable: true } | {
  time?: { days: Weekday[]; from: string; to: string; timeZone: string };
  networks?: string[];
  secondFactor?: "required";
};
export interface Candidate { name: string; role: string; resourcePattern: string; actionPattern: string; effect: string; conditions?: Conditions }
export interface Policy extends Candidate { id: string; createdBy: string; createdAt: string }
export interface PolicyPage { items: Policy[]; page: number; pageSize: number; totalItems: number }

export const outcomes = ["allowed", "conditions_not_met", "denied_by_policy", "no_policy"] as const;
export type Outcome = (typeof outcomes)[number];
export const parts = ["decides", "overridden", "unmet", "inert"] as const;
export type Part = (typeof parts)[number];

export interface Explanation {
  outcome: Outcome;
  unmet?: ConditionKind[];
  allowedUntil?: string;
  roles: string[];
  policies: { policy: Policy; part: Part; unmet?: ConditionKind[] }[];
  totalPolicies: number;
  userActive?: boolean;
}

export const refusals = ["invalid_effect", "invalid_text", "invalid_pattern", "break_glass_not_named", "invalid_conditions", "right_missing", "locks_author_out", "already_exists"] as const;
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

function validConditions(value: unknown): value is Conditions {
  const c = fields(value);
  if (c.unreadable !== undefined) return c.unreadable === true;
  const time = fields(c.time);
  return (c.time !== undefined || c.networks !== undefined || c.secondFactor !== undefined) &&
    (c.time === undefined || (Array.isArray(time.days) && time.days.length > 0 && time.days.every((day) => weekdays.includes(day as Weekday)) && [time.from, time.to, time.timeZone].every(isText))) &&
    (c.networks === undefined || (Array.isArray(c.networks) && c.networks.length > 0 && c.networks.every(isText))) &&
    (c.secondFactor === undefined || c.secondFactor === "required");
}

export function validPolicy(value: unknown): value is Policy {
  const p = fields(value);
  return [p.id, p.name, p.role, p.resourcePattern, p.actionPattern].every(isText) && (p.effect === "allow" || p.effect === "deny") &&
    (p.conditions === undefined || validConditions(p.conditions)) &&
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
  const isDate = (at: unknown) => typeof at === "string" && !Number.isNaN(Date.parse(at));
  return validAnswer(v) && (v.outcome === "conditions_not_met" ? validKinds(v.unmet) : v.unmet === undefined) &&
    (v.allowedUntil === undefined || (v.outcome === "allowed" && isDate(v.allowedUntil))) && Array.isArray(v.roles) && v.roles.every(isText) && isCount(v.totalPolicies) &&
    Array.isArray(v.policies) && v.policies.length <= v.totalPolicies &&
    v.policies.every((a) => validPolicy(fields(a).policy) && parts.includes(fields(a).part as Part) && (fields(a).unmet === undefined || validKinds(fields(a).unmet))) &&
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

// What the form holds of the conditions, and what it sends.
export interface ConditionsDraft { time: boolean; days: Weekday[]; from: string; to: string; timeZone: string; networks: string; secondFactor: boolean }
export const noConditions = (): ConditionsDraft => ({ time: false, days: ["mon", "tue", "wed", "thu", "fri"], from: "08:00", to: "18:00", timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone, networks: "", secondFactor: false });

export function conditionsOf(draft: ConditionsDraft): Conditions | undefined {
  const networks = draft.networks.split(/[\s,;]+/).filter(Boolean);
  if (!draft.time && networks.length === 0 && !draft.secondFactor) return undefined;
  return {
    // Midnight as an end is the end of the day.
    ...(draft.time ? { time: { days: draft.days, from: draft.from, to: draft.to === "00:00" ? "24:00" : draft.to, timeZone: draft.timeZone.trim() } } : {}),
    ...(networks.length > 0 ? { networks } : {}),
    ...(draft.secondFactor ? { secondFactor: "required" as const } : {}),
  };
}

// A condition belongs to an authorization to open a session, named exactly: anything else is refused.
export const mayHaveConditions = (policy: Candidate) => policy.effect === "allow" && ["session:create", "session:breakglass"].includes(policy.actionPattern);

export interface SupposedDraft { at: string; sourceAddress: string; secondFactor: boolean }
export const nothingSupposed: SupposedDraft = { at: "", sourceAddress: "", secondFactor: false };

// supposed is the context of a question; nothing when nothing is supposed.
export function supposed(draft: SupposedDraft): { context?: object } {
  const sourceAddress = draft.sourceAddress.trim();
  const context = { ...(draft.at ? { at: new Date(draft.at).toISOString() } : {}), ...(sourceAddress ? { sourceAddress } : {}), ...(draft.secondFactor ? { secondFactor: true } : {}) };
  return Object.keys(context).length > 0 ? { context } : {};
}

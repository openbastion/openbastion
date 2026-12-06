import type { Api } from "../../shared/api";

// The caller's activity (GET /me/activity, ADR-0163): the events of the verified audit chain that
// they are the actor of, and the logins refused under their name. The answer is read strictly, as
// UP-02 to UP-04: anything out of the contract rejects it whole, never a part of it (§ 6).

export const MaxActivityEvents = 200;
export type ActivitySpan = 7 | 30;

export interface ActivityEvent {
  id: string;
  at: string;
  action: string;
  result: "success" | "failure";
  resourceType: string;
  resourceId: string;
}

export interface Activity { from: string; to: string; asOf: string; events: ActivityEvent[]; truncated: boolean }

const eventKeys = ["id", "at", "action", "result", "resourceType", "resourceId"];
const activityKeys = ["from", "to", "asOf", "events", "truncated"];

const isDate = (v: unknown): v is string => typeof v === "string" && v.length <= 64 && !Number.isNaN(Date.parse(v));
const isName = (v: unknown): v is string => typeof v === "string" && v.length > 0 && v.length <= 256;
const exactKeys = (o: Record<string, unknown>, keys: string[]) => Object.keys(o).length === keys.length && keys.every((k) => k in o);

// validActivity rejects an answer whole: a field it does not name, an event out of shape, the same
// event twice, an order that is not the newest first, more events than the bound.
export function validActivity(v: unknown): Activity | null {
  if (!v || typeof v !== "object" || Array.isArray(v)) return null;
  const a = v as Record<string, unknown>;
  if (!exactKeys(a, activityKeys) || !isDate(a.from) || !isDate(a.to) || !isDate(a.asOf) || typeof a.truncated !== "boolean") return null;
  if (!Array.isArray(a.events) || a.events.length > MaxActivityEvents) return null;
  const seen = new Set<string>();
  const events: ActivityEvent[] = [];
  let previous = Infinity;
  for (const raw of a.events) {
    if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
    const e = raw as Record<string, unknown>;
    if (!exactKeys(e, eventKeys) || !isName(e.id) || !isDate(e.at) || !isName(e.action) || !isName(e.resourceType) || !isName(e.resourceId)) return null;
    if (e.result !== "success" && e.result !== "failure") return null;
    const at = Date.parse(e.at);
    if (seen.has(e.id) || at > previous) return null;
    seen.add(e.id);
    previous = at;
    events.push({ id: e.id, at: e.at, action: e.action, result: e.result, resourceType: e.resourceType, resourceId: e.resourceId });
  }
  return { from: a.from, to: a.to, asOf: a.asOf, events, truncated: a.truncated };
}

// ClockMarginMs: the period ends a little before the page's clock, which may run ahead of the
// Audit Service's; a period that ends after its clock is refused (400). The last seconds show at
// the next reading.
export const ClockMarginMs = 10_000;

export function activityPeriod(span: ActivitySpan, now: number): { from: string; to: string } {
  const to = now - ClockMarginMs;
  return { from: new Date(to - span * 24 * 3600_000).toISOString(), to: new Date(to).toISOString() };
}

export async function loadActivity(api: Api, span: ActivitySpan, now: number, signal: AbortSignal): Promise<Activity | null> {
  const q = new URLSearchParams(activityPeriod(span, now));
  return validActivity(await api.request<unknown>("GET", `/me/activity?${q.toString()}`, undefined, signal));
}

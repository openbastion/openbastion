import { ApiError } from "./api";
import { text } from "./text";

// The conditions of an access (ADR-0236): the server names the kinds that are not met, never their
// hours or their networks.
// unknown: written by a later version of the server, which then lets nobody in by it.
export const conditionKinds = ["time", "network", "second_factor", "unknown"] as const;
export type ConditionKind = (typeof conditionKinds)[number];

export const validKinds = (value: unknown): value is ConditionKind[] =>
  Array.isArray(value) && value.length > 0 && value.every((kind) => conditionKinds.includes(kind as ConditionKind));

export const whyClosed = (kinds: ConditionKind[]): string => kinds.map((kind) => text.conditions.why[kind]).join(" ; ");

// conditionsProblem is the refusal of a request whose access has conditions that are not met; undefined
// for any other answer.
export function conditionsProblem(err: unknown): string | undefined {
  const body = err instanceof ApiError && err.status === 403 ? (err.body as { code?: unknown; unmet?: unknown } | undefined) : undefined;
  return body?.code === "access_conditions_not_met" && validKinds(body.unmet) ? text.conditions.refused(whyClosed(body.unmet)) : undefined;
}

import { ApiError } from "./api";

// The conditions of a policy (ADR-0236): the kinds the API names when one is not met. It never says
// which hours or which networks.
// unknown: written by a later version of the server, which then lets nobody in by it.
export const conditionKinds = ["time", "network", "second_factor", "unknown"] as const;
export type ConditionKind = (typeof conditionKinds)[number];

export const validKinds = (value: unknown): value is ConditionKind[] =>
  Array.isArray(value) && value.length > 0 && value.every((kind) => conditionKinds.includes(kind as ConditionKind));

// unmetOf is what closes an access, when that is why the request was refused.
export function unmetOf(err: unknown): ConditionKind[] | undefined {
  const body = err instanceof ApiError && err.status === 403 ? (err.body as { code?: unknown; unmet?: unknown } | undefined) : undefined;
  return body?.code === "access_conditions_not_met" && validKinds(body.unmet) ? body.unmet : undefined;
}

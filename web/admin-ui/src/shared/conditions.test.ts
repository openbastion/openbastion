import { expect, it } from "vitest";
import { ApiError } from "./api";
import { unmetOf } from "./conditions";

// ADR-0236 §14: only the refusal that says so is read as one of conditions.
it("reads what closes an access from its refusal, and from nothing else", () => {
  const body = { code: "access_conditions_not_met", unmet: ["time", "network"] };
  expect(unmetOf(new ApiError(403, "", body))).toEqual(["time", "network"]);
  for (const other of [new ApiError(500, "", body), new ApiError(403, "", { ...body, code: "forbidden" }), new ApiError(403, "", { ...body, unmet: [] }), new ApiError(403, ""), new Error("x")]) {
    expect(unmetOf(other)).toBeUndefined();
  }
});

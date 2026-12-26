import { expect, it } from "vitest";
import { connectionProblem } from "../pages/sessions/connectionProblem";
import { ApiError } from "./api";
import { conditionsProblem } from "./conditions";

// ADR-0236 §14: only the refusal that says so is read as one of conditions.
it("says what closes an access from its refusal, and from nothing else", () => {
  const body = { code: "access_conditions_not_met", unmet: ["time"] };
  const refused = new ApiError(403, "", body);
  expect(conditionsProblem(refused)).toContain("pas ouvert à cette heure");
  expect(connectionProblem(refused)).toEqual({ message: conditionsProblem(refused), tone: "warning" });
  for (const other of [new ApiError(500, "", body), new ApiError(403, "", { ...body, code: "forbidden" }), new ApiError(403, "", { ...body, unmet: [] }), new ApiError(403, ""), new Error("x")]) {
    expect(conditionsProblem(other)).toBeUndefined();
  }
});

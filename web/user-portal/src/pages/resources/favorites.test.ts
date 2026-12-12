import { describe, expect, it } from "vitest";
import { reconcileFavorites } from "./favorites";

describe("local favourites", () => {
  it("purges absent identifiers only after a complete catalogue read", () => {
    const current = new Set(["acc-a", "acc-b"]);
    const catalogue = new Set(["acc-a"]);
    expect([...reconcileFavorites(current, catalogue, false)].sort()).toEqual(["acc-a", "acc-b"]);
    expect([...reconcileFavorites(current, catalogue, true)]).toEqual(["acc-a"]);
  });
});

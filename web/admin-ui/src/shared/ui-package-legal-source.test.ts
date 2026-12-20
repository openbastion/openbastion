import { describe, expect, it } from "vitest";
import { legalSource } from "@openbastion/ui";

// The AGPL offer of source of both applications (audit C5): the exact revision when the build
// stamped one, the public repository on main otherwise, and never an address it cannot vouch for.
describe("legalSource — the AGPL offer of source", () => {
  const revision = "a".repeat(40);

  it("links the exact revision when the build stamped one", () => {
    expect(legalSource("https://github.com/acme/fork", revision)).toEqual({
      sourceURL: `https://github.com/acme/fork/tree/${revision}`,
      licenseURL: `https://github.com/acme/fork/blob/${revision}/LICENSE`,
      revision,
    });
  });

  it("falls back to the public repository on main when nothing was stamped", () => {
    expect(legalSource("https://github.com/openbastion/openbastion", "unknown")).toEqual({
      sourceURL: "https://github.com/openbastion/openbastion",
      licenseURL: "https://github.com/openbastion/openbastion/blob/main/LICENSE",
      revision: null,
    });
  });

  it("refuses a repository or a revision it cannot vouch for", () => {
    expect(legalSource("https://example.com/x/y", "main")).toEqual({
      sourceURL: "https://github.com/openbastion/openbastion",
      licenseURL: "https://github.com/openbastion/openbastion/blob/main/LICENSE",
      revision: null,
    });
  });
});

import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

// ADR-0195: the command `npm run build` ends with, on builds that hold what it must refuse.
describe("check-production-bundle", () => {
  let dist: string;
  const check = () => spawnSync(process.execPath, [join(import.meta.dirname, "check-production-bundle.mjs"), dist], { encoding: "utf8" });
  beforeEach(() => {
    dist = mkdtempSync(join(tmpdir(), "openbastion-dist-"));
    mkdirSync(join(dist, "assets"));
    writeFileSync(join(dist, "assets/index.js"), 'const s="No alerts are simulated.";');
  });
  afterEach(() => rmSync(dist, { recursive: true, force: true }));

  it("accepts a build that only says nothing is simulated", () => {
    expect(check().status).toBe(0);
  });

  it.each([
    ["simulated identifier", 'id:"sim_8f21c0"'],
    ["simulated badge (fr)", "Données simulées"],
    ["simulated badge (en)", "Simulated data"],
    ["simulated text key", 't("simulated.audit.title")'],
    ["simulated element id", 'id:"simulated-sessions-title"'],
    ["simulated module path", "../../src/pages/mockup/simulatedData.ts"],
  ])("refuses a %s, in whatever file it is", (marker, text) => {
    writeFileSync(join(dist, "assets/chunk.js.map"), text);
    const { status, stderr } = check();
    expect(status).toBe(1);
    expect(stderr).toContain(`chunk.js.map: ${marker}\n`);
  });

  it("refuses a folder that is not a build", () => {
    rmSync(join(dist, "assets/index.js"));
    expect(check().status).not.toBe(0);
  });
});

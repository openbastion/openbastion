import { execFile } from "node:child_process";
import { cpSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { promisify } from "node:util";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { demoScreensEnabled } from "../vite-demo-screens";
import { findMarkers, markers } from "./check-production-bundle.mjs";

// ADR-0195: the real builds, by the command the image runs (vite build), not a unit's idea of them.
const root = dirname(import.meta.dirname);
const vite = join(root, "node_modules/vite/bin/vite.js");
const work = mkdtempSync(join(tmpdir(), "openbastion-bundle-"));
const timeout = 120_000;

async function build(outDir: string, demo?: string, cwd = root, ...options: string[]) {
  const env: Record<string, string | undefined> = { ...process.env, NODE_ENV: "production", OPENBASTION_DEMO_SCREENS: demo };
  if (demo === undefined) delete env.OPENBASTION_DEMO_SCREENS;
  await promisify(execFile)(process.execPath, [vite, "build", "--outDir", outDir, "--emptyOutDir", ...options], { cwd, env });
  return outDir;
}

afterAll(() => rmSync(work, { recursive: true, force: true }));

describe("production bundle (ADR-0195)", () => {
  let production: string;
  let demonstration: string;
  beforeAll(async () => {
    // One after the other: Vite refuses two builds of one project at once.
    production = await build(join(work, "production"), undefined, root, "--sourcemap", "--manifest");
    demonstration = await build(join(work, "demonstration"), "1", root, "--sourcemap");
  }, timeout);

  it("holds no simulated screen, text, style or module, source maps and manifest included", () => {
    expect(findMarkers(production)).toEqual([]);
  });

  // The counter-proof: a marker nothing matches would let anything through.
  it("finds every marker in the demonstration build", () => {
    const found = new Set(findMarkers(demonstration).map(({ marker }) => marker));
    expect([...found].sort()).toEqual([...Object.keys(markers), "simulated module path"].sort());
  });

  it("fails when production code imports a simulated screen", async () => {
    // A copy of the application next to the shared packages it links to: the tree is not touched.
    const web = join(work, "web");
    const copy = join(web, "admin-ui");
    cpSync(root, copy, { recursive: true, filter: (file) => !/\/(node_modules|dist|dist-demo)$/.test(file) });
    symlinkSync(join(root, "node_modules"), join(copy, "node_modules"));
    symlinkSync(join(dirname(root), "packages"), join(web, "packages"));
    const page = join(copy, "src/pages/sessions/Sessions.tsx");
    writeFileSync(page, `import "../mockup/simulatedData";\n${readFileSync(page, "utf8")}`);
    await expect(build(join(work, "leak"), undefined, copy)).rejects.toThrow(/cannot be part of a production build \(ADR-0195\)/);
  }, timeout);
});

describe("OPENBASTION_DEMO_SCREENS", () => {
  it("is off by default and refuses an unknown value", () => {
    expect([undefined, "", "0", "1"].map(demoScreensEnabled)).toEqual([false, false, false, true]);
    for (const value of ["true", "yes", " 1", "2"]) expect(() => demoScreensEnabled(value)).toThrow(/must be 1 or 0/);
  });
});

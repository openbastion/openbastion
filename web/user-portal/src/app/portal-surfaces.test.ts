import { describe, expect, it } from "vitest";

// Every page of the portal draws its content in a shared surface (surfaceClass) with one of two
// layout classes. The surface carries no padding of its own: without the rule below, titles, text
// and buttons touched its border, unlike the reference screens (proposition UI/UX, maquettes 01 to 03).

type Fs = { readFileSync(p: string, e: "utf8"): string; readdirSync(p: string, o: { recursive: true }): string[] };
const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
const fsModule = "node:fs";
const load = async () => (await import(/* @vite-ignore */ fsModule)) as Fs;

describe("portal page surfaces", () => {
  it("pad both layout classes that go with the shared surface", async () => {
    const fs = await load();
    const css = fs.readFileSync(`${cwd}/src/app/portal.css`, "utf8");
    const rule = /^\.portal-home, \.portal-resources \{ padding: var\(--ob-space-5, 1\.25rem\) var\(--ob-space-6, 1\.5rem\); \}$/m;
    expect(css).toMatch(rule);
  });

  it("pair the shared surface only with a padded layout class", async () => {
    const fs = await load();
    const pages = fs.readdirSync(`${cwd}/src`, { recursive: true }).filter((f) => f.endsWith(".tsx") && !f.endsWith(".test.tsx"));
    const pairs = pages.flatMap((f) => [...fs.readFileSync(`${cwd}/src/${f}`, "utf8").matchAll(/\$\{surfaceClass\} ([\w-]+)/g)].map((m) => m[1]));
    expect(pairs.length).toBeGreaterThan(0);
    expect(new Set(pairs)).toEqual(new Set(["portal-home", "portal-resources"]));
  });
});

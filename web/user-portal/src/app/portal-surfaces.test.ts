import { describe, expect, it } from "vitest";
import { portalHomeClass, portalIdentityClass, portalResourcesClass } from "./portal-classes";

// Every page of the portal draws its content in a shared surface (surfaceClass) with one of two
// layout classes. The surface carries no padding of its own: without the padding of those layout
// classes, titles, text and buttons touched its border, unlike the reference screens (proposition
// UI/UX, maquettes 01 to 03). The classes are utilities since ADR-0167, family 44; this guard keeps
// the padding on them, and keeps every page on one of them.

type Fs = { readFileSync(p: string, e: "utf8"): string; readdirSync(p: string, o: { recursive: true }): string[] };
const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
const fsModule = "node:fs";
const load = async () => (await import(/* @vite-ignore */ fsModule)) as Fs;

describe("portal page surfaces", () => {
  it("pad both layout classes that go with the shared surface", () => {
    for (const layout of [portalHomeClass, portalResourcesClass]) {
      expect(layout.split(" ")).toEqual(expect.arrayContaining(["py-5", "px-6"]));
    }
  });

  it("pair the shared surface only with a padded layout class", async () => {
    const fs = await load();
    const pages = fs.readdirSync(`${cwd}/src`, { recursive: true }).filter((f) => f.endsWith(".tsx") && !f.endsWith(".test.tsx"));
    const pairs = pages.flatMap((f) => [...fs.readFileSync(`${cwd}/src/${f}`, "utf8").matchAll(/\$\{surfaceClass\} \$\{(\w+)\}/g)].map((m) => m[1]));
    expect(pairs.length).toBeGreaterThan(0);
    expect(new Set(pairs)).toEqual(new Set(["portalHomeClass", "portalResourcesClass"]));
  });

  // A `max-content` first column and a `1fr` second one cannot shrink below their content: at 375 px
  // the profile's long labels ("Application d'authentification") pushed the whole surface 16 px past
  // the right edge (measured in the browser). The label column gives way, the value column keeps the
  // minimum its badges need; on a wide screen both still take their max-content and the free space.
  it("keeps the identity list inside the page on a phone", () => {
    expect(portalIdentityClass).toContain("[minmax(0,max-content)_minmax(auto,1fr)]");
  });
});

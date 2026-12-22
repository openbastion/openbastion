import { describe, expect, it } from "vitest";
import { portalCardClass, portalHomeClass, portalIdentityClass, portalPageClass, portalResourcesClass } from "./portal-classes";

// Every page of the portal draws its content on the mockup geometry (proposition UI/UX, charte 09):
// the card pages on the portal card with a padded layout class, the two hubs of mockups 02 and 03
// (resources, sessions) directly on the canvas. The classes are utilities since ADR-0167, family 44;
// this guard keeps the padding on the layout classes and the pairing of the card with its layout.

type Fs = { readFileSync(p: string, e: "utf8"): string; readdirSync(p: string, o: { recursive: true }): string[] };
const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
const fsModule = "node:fs";
const load = async () => (await import(/* @vite-ignore */ fsModule)) as Fs;

describe("portal page surfaces", () => {
  it("pads both card layout classes that go with the portal card", () => {
    for (const layout of [portalHomeClass, portalResourcesClass]) {
      expect(layout.split(" ")).toEqual(expect.arrayContaining(["py-[1.25rem]", "px-[1.375rem]"]));
    }
  });

  it("gives the portal card its mockup radius and keeps it paired with a padded layout class", async () => {
    expect(portalCardClass).toContain("rounded-[var(--ob-reference-card-radius)]");
    const fs = await load();
    const pages = fs.readdirSync(`${cwd}/src`, { recursive: true }).filter((f) => f.endsWith(".tsx") && !f.endsWith(".test.tsx"));
    const pairs = pages.flatMap((f) => [...fs.readFileSync(`${cwd}/src/${f}`, "utf8").matchAll(/\$\{portalCardClass\} \$\{(\w+)\}/g)].map((m) => m[1]));
    expect(pairs.length).toBeGreaterThan(0);
    expect(new Set(pairs)).toEqual(new Set(["portalHomeClass", "portalResourcesClass"]));
  });

  it("draws the resources and sessions hubs on the canvas, without a card around the page", async () => {
    expect(portalPageClass).not.toContain("border");
    const fs = await load();
    for (const page of ["pages/resources/Resources.tsx", "pages/sessions/Sessions.tsx"]) {
      const source = fs.readFileSync(`${cwd}/src/${page}`, "utf8");
      expect(source).toContain("className={portalPageClass}");
      expect(source).not.toContain("${portalCardClass} ${portalResourcesClass}");
    }
  });

  // A `max-content` first column and a `1fr` second one cannot shrink below their content: at 375 px
  // the profile's long labels ("Application d'authentification") pushed the whole surface 16 px past
  // the right edge (measured in the browser). The label column gives way, the value column keeps the
  // minimum its badges need; on a wide screen both still take their max-content and the free space.
  it("keeps the identity list inside the page on a phone", () => {
    expect(portalIdentityClass).toContain("[minmax(0,max-content)_minmax(auto,1fr)]");
  });
});

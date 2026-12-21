import { describe, expect, it } from "vitest";
import { portalMobileHeaderClass, portalMobileMenuButtonClass, portalSkipLinkClass } from "./portal-classes";

// The portal's navigation chrome — the phone's bar, its one control, the trail it carries and the
// skip link — is written once, in `portal-classes.ts` (ADR-0167, families 18 and 19); `PortalShell`
// only places it. The bar and the drawer share one boundary: the bar exists below 761 px, the width
// at which the shared sidebar stops being a drawer. This guard keeps that pair together and keeps a
// class from being written in the shell again.

type Fs = { readFileSync(p: string, e: "utf8"): string };
const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
const fsModule = "node:fs";
const load = async () => (await import(/* @vite-ignore */ fsModule)) as Fs;

describe("portal navigation chrome", () => {
  it("hides the phone's bar exactly where the shared sidebar stops being a drawer", async () => {
    expect(portalMobileHeaderClass).toContain("[@media(min-width:761px)]:hidden");
    const fs = await load();
    const sidebar = fs.readFileSync(`${cwd}/../packages/ui/src/shell/AppSidebar.tsx`, "utf8");
    expect(sidebar).toContain("[@media(max-width:760px)]:invisible");
  });

  it("leaves no class written in place in the shell", async () => {
    const fs = await load();
    const shell = fs.readFileSync(`${cwd}/src/app/PortalShell.tsx`, "utf8");
    expect(shell).not.toMatch(/className="/);
    expect(shell).not.toMatch(/className=\{'/);
  });

  it("keeps the skip link's reveal on focus and a menu control of at least 2.5rem", () => {
    expect(portalSkipLinkClass).toContain("[&:focus]:left-");
    expect(portalSkipLinkClass).toContain("[&:focus]:top-");
    expect(portalMobileMenuButtonClass).toContain("h-10");
    expect(portalMobileMenuButtonClass).toContain("w-10");
  });
});

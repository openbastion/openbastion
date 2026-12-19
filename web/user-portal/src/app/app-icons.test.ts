import { describe, expect, it } from "vitest";

// The tab icon and the touch icon of the User Portal (ADR-0216): the same files as the Admin UI,
// from the brand files of @openbastion/design-tokens (Vite's publicDir), served by the Gateway as
// files under /portal/. The portal never imports the Admin UI; the brand files themselves are
// checked by the Admin UI's test. No web manifest: the Gateway's policy has no manifest-src.

type Fs = { readFileSync(p: string, e?: "utf8"): string & Uint8Array; existsSync(p: string): boolean };

const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
const fsModule = "node:fs";
const load = async () => (await import(/* @vite-ignore */ fsModule)) as Fs;
// Read as text: importing vite.config.ts would bring its process.env into the typed sources.
const publicDirOf = (config: string) => /^\s*publicDir: "([^"]+)",$/m.exec(config)?.[1];

const pathsOf = (source: string) => [...source.matchAll(/\bd="([^"]+)"/g)].map((m) => m[1]);
const iconLinks = (html: string) =>
  [...html.matchAll(/<link\b[^>]*>/g)].map((m) => m[0]).filter((tag) => /\brel="(?:icon|apple-touch-icon)"/.test(tag));
const hrefOf = (tag: string) => /\bhref="([^"]+)"/.exec(tag)?.[1] ?? "";

describe("User Portal icons", () => {
  it("declares the brand icons, same-origin, and no manifest", async () => {
    const fs = await load();
    const html = fs.readFileSync(`${cwd}/index.html`, "utf8");
    const publicDir = publicDirOf(fs.readFileSync(`${cwd}/vite.config.ts`, "utf8"));
    expect(iconLinks(html).map(hrefOf)).toEqual(["/favicon.svg", "/favicon.ico", "/apple-touch-icon.png"]);
    expect(html).not.toMatch(/rel="manifest"/);
    expect(publicDir).toBe("../packages/design-tokens/brand/app-icons");
    for (const href of iconLinks(html).map(hrefOf)) {
      expect(fs.existsSync(`${cwd}/${publicDir}${href}`), href).toBe(true);
    }
  });

  it("shows the mark of the shared shell", async () => {
    const fs = await load();
    const mark = pathsOf(fs.readFileSync(`${cwd}/../packages/ui/src/shell/AppBrandMark.tsx`, "utf8"));
    const favicon = fs.readFileSync(`${cwd}/${publicDirOf(fs.readFileSync(`${cwd}/vite.config.ts`, "utf8"))}/favicon.svg`, "utf8");
    expect(mark).toHaveLength(2);
    expect(pathsOf(favicon)).toEqual(mark);
  });
});

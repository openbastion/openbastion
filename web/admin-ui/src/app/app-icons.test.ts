import { describe, expect, it } from "vitest";

// The tab icon and the touch icon of the Admin UI (ADR-0216): declared by index.html, taken from
// the brand files of @openbastion/design-tokens (Vite's publicDir, copied to the root of dist/,
// served by the Gateway as files under /ui/), and drawn with the very paths of AppBrandMark — the
// mark the sidebar shows. No web manifest: the Gateway's policy has no manifest-src.

type Fs = { readFileSync(p: string, e?: "utf8"): string & Uint8Array; readdirSync(p: string): string[]; existsSync(p: string): boolean };

const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
const fsModule = "node:fs";
const load = async () => (await import(/* @vite-ignore */ fsModule)) as Fs;
// Read as text: importing vite.config.ts would bring its process.env into the typed sources.
const publicDirOf = (config: string) => /^\s*publicDir: "([^"]+)",$/m.exec(config)?.[1];

const pathsOf = (source: string) => [...source.matchAll(/\bd="([^"]+)"/g)].map((m) => m[1]);
const iconLinks = (html: string) =>
  [...html.matchAll(/<link\b[^>]*>/g)].map((m) => m[0]).filter((tag) => /\brel="(?:icon|apple-touch-icon)"/.test(tag));
const hrefOf = (tag: string) => /\bhref="([^"]+)"/.exec(tag)?.[1] ?? "";

// The brand files, and the symbol @openbastion/icons publishes under assets/logo/ (ADR-0216): the
// same mark, so that no package hands out another logo.
const brandFiles = (fs: Fs, brand: string) => [...fs.readdirSync(brand).filter((f) => f.endsWith(".svg")).map((f) => `${brand}/${f}`), `${brand}/app-icons/favicon.svg`];
const logoFiles = ["light", "dark"].map((theme) => `${cwd}/../packages/icons/assets/logo/${theme}/openbastion-symbol.svg`);

describe("Admin UI icons", () => {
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

  it("draws every brand file, and the logo of the icons package, with the paths of AppBrandMark", async () => {
    const fs = await load();
    const mark = pathsOf(fs.readFileSync(`${cwd}/../packages/ui/src/shell/AppBrandMark.tsx`, "utf8"));
    expect(mark).toHaveLength(2); // the shield, then the check
    const brand = `${cwd}/../packages/design-tokens/brand`;
    const files = [...brandFiles(fs, brand), ...logoFiles];
    expect(files.length).toBeGreaterThanOrEqual(14);
    for (const file of files) {
      const svg = fs.readFileSync(file, "utf8");
      expect(pathsOf(svg).slice(0, 2), file).toEqual(mark);
      expect(svg, file).not.toMatch(/<(?:text|image|script|foreignObject)\b|href=/);
    }
  });

  it("colours the brand files with the charter's palette only", async () => {
    const fs = await load();
    const foundation = fs.readFileSync(`${cwd}/../packages/design-tokens/foundation.css`, "utf8").toUpperCase();
    const brand = `${cwd}/../packages/design-tokens/brand`;
    const used = new Set<string>();
    for (const file of [...brandFiles(fs, brand), ...logoFiles]) {
      for (const m of fs.readFileSync(file, "utf8").matchAll(/(?:fill|stroke)="(#[\dA-Fa-f]{3,8})"/g)) used.add(m[1].toUpperCase());
    }
    // Every colour is a value of the charter; the palette is read, never written here (check-app-colors).
    for (const colour of used) expect(foundation, colour).toContain(`: ${colour};`);
    expect(used.size).toBeGreaterThanOrEqual(4);
    expect(used.size).toBeLessThanOrEqual(5);
  });

  it("shows the product mark in every « Symbole » layer of the reference screens", async () => {
    // A new extraction from Figma brings the board's old symbol back: run
    // scripts/reference-screens-brand-mark.py on it (docs/ui/reference-screens/README.md).
    const fs = await load();
    const mark = pathsOf(fs.readFileSync(`${cwd}/../packages/ui/src/shell/AppBrandMark.tsx`, "utf8"));
    const screens = `${cwd}/../../docs/ui/reference-screens`;
    let layers = 0;
    for (const file of fs.readdirSync(screens).filter((f) => f.endsWith(".svg"))) {
      const svg = fs.readFileSync(`${screens}/${file}`, "utf8");
      expect(svg, file).not.toMatch(/id="bastion-symbol/);
      for (const m of svg.matchAll(/<g id="Symbole(?:_\d+)?"[^>]*>\s*<g id="Marque OpenBastion[^"]*">([\s\S]*?)<\/g>\s*<\/g>/g)) {
        expect(pathsOf(m[1]), file).toEqual(mark);
        layers++;
      }
      expect(svg.match(/<g id="Symbole(?:_\d+)?"/g)?.length ?? 0, file).toBe(svg.match(/<g id="Marque OpenBastion/g)?.length ?? 0);
    }
    expect(layers).toBe(54);
  });

  it("ships a real ICO and a 180 px PNG", async () => {
    const fs = await load();
    const dir = `${cwd}/${publicDirOf(fs.readFileSync(`${cwd}/vite.config.ts`, "utf8"))}`;
    const ico = fs.readFileSync(`${dir}/favicon.ico`);
    expect([...ico.subarray(0, 4)]).toEqual([0, 0, 1, 0]);
    const png = fs.readFileSync(`${dir}/apple-touch-icon.png`);
    expect([...png.subarray(0, 8)]).toEqual([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
    const view = new DataView(png.buffer, png.byteOffset, png.byteLength);
    expect([view.getUint32(16), view.getUint32(20)]).toEqual([180, 180]);
  });
});

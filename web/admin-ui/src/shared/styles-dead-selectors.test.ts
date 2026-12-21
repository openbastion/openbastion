import { describe, expect, it } from "vitest";
import postcss from "postcss";

// A stylesheet rule that needs a class no source renders draws nothing: it only weighs on the next
// migration family, which has to prove it equivalent before removing it (ADR-0167, family 10). The
// sheets are read with every source the two applications are built from; a class counts as rendered
// when a source names it, or names a prefix of it followed by an interpolation (`reference-state--${tone}`).
// A class inside :not() is not needed for the rule to match, so it does not make the selector dead.

type Fs = { readFileSync(p: string, e: "utf8"): string; readdirSync(p: string, o: { recursive: true }): string[]; existsSync(p: string): boolean };

const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
// The User Portal has no stylesheet of its own since ADR-0167, family 44: its layout is utilities in
// `user-portal/src/app/portal-classes.ts`, which the Tailwind scan compiles like any other source.
const sheets = [`${cwd}/../packages/design-tokens/styles.css`, `${cwd}/../packages/design-tokens/primitives.css`];
const roots = [`${cwd}/src`, `${cwd}/../user-portal/src`, `${cwd}/../packages/ui/src`, `${cwd}/../packages/screen/src`, `${cwd}/../packages/auth-ui/src`, `${cwd}/../packages/icons/src`];
const pages = [`${cwd}/index.html`, `${cwd}/../user-portal/index.html`];

const escapeRegExp = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

export function deadSelectors(css: string, sources: string): string[] {
  const prefixes = [...sources.matchAll(/([A-Za-z][\w-]*?-{1,2})\$\{/g)].map((m) => m[1]);
  const rendered = new Map<string, boolean>();
  const isRendered = (name: string) => {
    let known = rendered.get(name);
    if (known === undefined) {
      known = new RegExp(`(?<![\\w-])${escapeRegExp(name)}(?![\\w-])`).test(sources) || prefixes.some((p) => name.startsWith(p) && name.length > p.length);
      rendered.set(name, known);
    }
    return known;
  };
  const dead: string[] = [];
  postcss.parse(css).walkRules((rule) => {
    if (rule.parent?.type === "atrule" && /keyframes$/.test((rule.parent as postcss.AtRule).name)) return;
    for (const selector of rule.selectors) {
      const needed = selector.replace(/:not\((?:[^()]|\([^()]*\))*\)/g, "");
      const missing = [...needed.matchAll(/\.([A-Za-z][\w-]*)/g)].map((m) => m[1]).filter((name) => !isRendered(name));
      if (missing.length) dead.push(`${selector}  (line ${rule.source?.start?.line}: ${missing.join(", ")})`);
    }
  });
  return dead;
}

describe("stylesheets", () => {
  it("hold no selector that needs a class no source renders", async () => {
    const fsModule = "node:fs";
    const fs = (await import(/* @vite-ignore */ fsModule)) as Fs;
    const files = roots.flatMap((root) => fs.readdirSync(root, { recursive: true })
      .filter((f) => /\.(tsx?|jsx?)$/.test(f) && !/\.test\.|\.spec\./.test(f)).map((f) => `${root}/${f}`));
    expect(files.length).toBeGreaterThan(100);
    const sources = [...files, ...pages.filter((p) => fs.existsSync(p))].map((f) => fs.readFileSync(f, "utf8")).join("\n");
    for (const sheet of sheets) expect(deadSelectors(fs.readFileSync(sheet, "utf8"), sources), sheet).toEqual([]);
  });

  it("hold no selector that needs `page`, `panel`, `card` or `or`, words of the code that no source renders as a class", async () => {
    // The word search above finds `page` and `panel` everywhere (`aria-current="page"`, a `page` variable,
    // comments), so it took `:root[data-density="compact"] .page` and `.panel` for live rules: no source had
    // rendered either class for a long time, and the compact density tightened nothing (ADR-0167, family 36).
    // For these words a class counts only when a string of classes names it: a `className` or `class`
    // attribute's string, the first string of a `cn(`, or a `…Class` constant's. An attribute's expression
    // does not: `className={panel ? … : …}` (AuthShell) names a variable, and let `.panel` live on unseen
    // with `.card` and `.or`, which no source rendered either (family 43).
    const fsModule = "node:fs";
    const fs = (await import(/* @vite-ignore */ fsModule)) as Fs;
    const files = roots.flatMap((root) => fs.readdirSync(root, { recursive: true })
      .filter((f) => /\.(tsx?|jsx?)$/.test(f) && !/\.test\.|\.spec\./.test(f)).map((f) => `${root}/${f}`));
    const sources = [...files, ...pages.filter((p) => fs.existsSync(p))].map((f) => fs.readFileSync(f, "utf8")).join("\n");
    const named = (word: string) => new RegExp(`(?:\\bclass(?:Name)?=\\{?\\s*|\\bcn\\(\\s*|Class\\s*=\\s*\\[?\\s*)[\`"'][^\`"']*(?<![\\w-])${word}(?![\\w-])`).test(sources);
    const reported: string[] = [];
    for (const sheet of sheets) postcss.parse(fs.readFileSync(sheet, "utf8")).walkRules((rule) => {
      for (const word of ["page", "panel", "card", "or"]) if (rule.selectors.some((s) => new RegExp(`\\.${word}(?![\\w-])`).test(s)) && !named(word)) reported.push(`${sheet.split("/").pop()}:${rule.source?.start?.line} ${rule.selector}`);
    });
    expect(reported).toEqual([]);
  });

  it("hold no rule for the names kept as hooks of the browser tests, which utilities draw", async () => {
    // These names stay in the markup, without a rule, because the browser tests select by them: the
    // workspace's panels (family 35), the clipboard's box, history and draft (family 38), the screen,
    // its canvas and the canvas's pointer state (family 39), which the fullscreen variants and the
    // User Portal's panel reach too. A rule that came back would draw over their utilities unseen,
    // since the word search finds them rendered.
    const fsModule = "node:fs";
    const fs = (await import(/* @vite-ignore */ fsModule)) as Fs;
    const hooks = ["screen-workspace-panel", "screen-clipboard", "screen-clipboard-history", "screen-clipboard-draft", "screen", "screen-canvas", "pointer-drawn"];
    const reported: string[] = [];
    for (const sheet of sheets) postcss.parse(fs.readFileSync(sheet, "utf8")).walkRules((rule) => {
      for (const hook of hooks) if (rule.selectors.some((s) => new RegExp(`\\.${hook}(?![\\w-])`).test(s))) reported.push(`${sheet.split("/").pop()}:${rule.source?.start?.line} ${rule.selector}`);
    });
    expect(reported).toEqual([]);
  });

  it("tell a rendered class, an interpolated one and one inside :not() from a class nothing renders", () => {
    // `card-heading` is rendered; `card-head`, a prefix of it, is not.
    const sources = 'className="card card-heading" className={`state state--${tone}`}';
    expect(deadSelectors(".card, .state--accent, .card:not(.gone) {}", sources)).toEqual([]);
    expect(deadSelectors(".card .gone, .card-head {}", sources)).toEqual([".card .gone  (line 1: gone)", ".card-head  (line 1: card-head)"]);
    expect(deadSelectors("@keyframes enter { from { opacity: 0 } } .state {}", sources)).toEqual([]);
  });
});

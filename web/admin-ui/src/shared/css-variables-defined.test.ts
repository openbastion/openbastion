import { describe, expect, it } from "vitest";

// A `var(--ob-…)` that no sheet defines makes its declaration invalid at computed-value time: the property
// falls back to its inherited or initial value, as if the rule did not exist. portal.css had three
// (`--ob-color-text-muted` twice, `--ob-color-text-link`), dead since they were written. Two more reads,
// `--ob-color-bg-selected` and `--ob-color-status-success-text`, always fell to their fallback: they are now
// defined in foundation.css, as that fallback. This guard refuses any read, with or without a fallback, of a
// variable that no stylesheet nor source defines.

type Fs = { readFileSync(p: string, e: "utf8"): string; readdirSync(p: string, o: { recursive: true }): string[]; existsSync(p: string): boolean };
const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
const sheets = [
  `${cwd}/../packages/design-tokens/foundation.css`,
  `${cwd}/../packages/design-tokens/primitives.css`,
  `${cwd}/../packages/design-tokens/styles.css`,
  `${cwd}/../packages/design-tokens/tailwind.css`,
  `${cwd}/src/app/tailwind.css`,
  `${cwd}/../user-portal/src/app/tailwind.css`,
  `${cwd}/../user-portal/src/app/portal.css`,
];
const roots = [`${cwd}/src`, `${cwd}/../user-portal/src`, `${cwd}/../packages/ui/src`, `${cwd}/../packages/screen/src`, `${cwd}/../packages/auth-ui/src`];

describe("every --ob-* variable a style reads is defined (portal.css, 19 December 2026)", () => {
  it("reads no variable, with or without a fallback, that no sheet nor source defines", async () => {
    const fsModule = "node:fs";
    const fs = (await import(/* @vite-ignore */ fsModule)) as Fs;
    const files = [
      ...sheets,
      ...roots.flatMap((root) => fs.readdirSync(root, { recursive: true })
        .filter((f) => /\.(tsx?|css)$/.test(f) && !/\.test\.|\.spec\./.test(f))
        .map((f) => `${root}/${f}`)),
    ].filter((f, i, all) => fs.existsSync(f) && all.indexOf(f) === i);
    const texts = files.map((f) => ({ file: f.replace(`${cwd}/../`, "web/").replace(`${cwd}/`, "web/admin-ui/"), text: fs.readFileSync(f, "utf8") }));
    const defined = new Set(texts.flatMap(({ text }) => [...text.matchAll(/(--ob-[\w-]+)\s*:/g)].map((m) => m[1])));
    const undefinedReads = texts.flatMap(({ file, text }) => [...text.matchAll(/var\((--ob-[\w-]+)\s*[,)]/g)]
      .filter((m) => !defined.has(m[1]))
      .map((m) => `${file}: ${m[1]}`));
    expect(defined.size).toBeGreaterThan(200);
    expect(undefinedReads).toEqual([]);
  });
});

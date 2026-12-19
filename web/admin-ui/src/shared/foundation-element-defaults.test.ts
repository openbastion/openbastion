import { describe, expect, it } from "vitest";
import postcss from "postcss";

// The page's bare button is a default of the element, in foundation.css (ADR-0167, family 40): before
// the utilities, where its rest (0,0,1) loses to any class and its states (0,1,1) still win over a
// utility (0,1,0). The page's focus outline is not: at (0,1,0) it must come after the utilities, or a
// utility that removes an element's outline would also remove the outline the keyboard needs.

type Fs = { readFileSync(p: string, e: "utf8"): string };
const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
const sheet = (name: string) => `${cwd}/../packages/design-tokens/${name}`;
const read = async (path: string) => {
  const fsModule = "node:fs";
  const fs = (await import(/* @vite-ignore */ fsModule)) as Fs;
  return postcss.parse(fs.readFileSync(path, "utf8"));
};
const where = (rule: postcss.Rule) => (rule.parent?.type === "atrule" ? `@media ${(rule.parent as postcss.AtRule).params} ` : "");
// `button` as a type selector: not a part of a name (`icon-button`) nor an attribute's value (`"button"`).
const namesButton = (selector: string) => /(^|[\s>+~(,])button(?![\w"-])/.test(selector);
// The form's elements as type selectors, the same way: not `[data-slot="label"]` nor `.form-card`.
const namesFormElement = (selector: string) => /(^|[\s>+~(,])(form|label|input|select|textarea)(?![\w"-])/.test(selector);
// The main element, the same way: not `[data-slot="app-main"]` nor `#main-content`.
const namesMain = (selector: string) => /(^|[\s>+~(,])main(?![\w"-])/.test(selector);

describe("the page's element defaults (ADR-0167, families 40 to 42)", () => {
  it("draw the bare button and its states in foundation.css, in their order, and nowhere in styles.css", async () => {
    const found: string[] = [];
    (await read(sheet("foundation.css"))).walkRules((rule) => {
      if (rule.selectors.some(namesButton)) found.push(`${where(rule)}${rule.selector}`);
    });
    expect(found).toEqual([
      "button",
      "button:hover",
      "button:active",
      "button:disabled",
      "button:disabled:active",
      "@media (prefers-reduced-motion: reduce) button:active",
    ]);
    const left: string[] = [];
    (await read(sheet("styles.css"))).walkRules((rule) => {
      if (rule.selectors.some(namesButton)) left.push(`${where(rule)}${rule.selector} (line ${rule.source?.start?.line})`);
    });
    expect(left).toEqual([]);
  });

  it("keep the page's focus outline in styles.css, after the utilities, and out of foundation.css", async () => {
    const outline = (root: postcss.Root) => {
      const found: string[] = [];
      root.walkRules((rule) => {
        if (rule.selector === ":focus-visible") rule.walkDecls("outline", (d) => { found.push(`${where(rule)}${d.value}`); });
      });
      return found;
    };
    expect(outline(await read(sheet("styles.css")))).toEqual([
      "2px solid var(--ob-color-focus)",
      "@media (forced-colors: active) 2px solid Highlight",
    ]);
    expect(outline(await read(sheet("foundation.css")))).toEqual([]);
  });

  it("draw the bare form controls, their labels and the form in foundation.css, and only their forced-colors focus in styles.css (family 41)", async () => {
    const found: string[] = [];
    (await read(sheet("foundation.css"))).walkRules((rule) => {
      if (rule.selectors.some(namesFormElement)) found.push(`${where(rule)}${rule.selectors.join(", ")}`);
    });
    expect(found).toEqual([
      "form",
      "textarea",
      "label",
      "label.check",
      "label.check input",
      "input, select, textarea",
      "input::placeholder",
      "input:hover, select:hover, textarea:hover",
      "input:focus, select:focus, textarea:focus",
    ]);
    // What stays is the focus outline under forced colors: with the page's own, after the utilities.
    const left: string[] = [];
    (await read(sheet("styles.css"))).walkRules((rule) => {
      if (rule.selectors.some(namesFormElement)) left.push(`${where(rule)}${rule.selectors.join(", ")}`);
    });
    expect(left).toEqual(["@media (forced-colors: active) input:focus-visible, select:focus-visible, textarea:focus-visible"]);
  });

  it("draw the bare main and its narrow-screen padding in foundation.css, and nowhere in styles.css (family 42)", async () => {
    const found: string[] = [];
    (await read(sheet("foundation.css"))).walkRules((rule) => {
      if (rule.selectors.some(namesMain)) found.push(`${where(rule)}${rule.selector}`);
    });
    expect(found).toEqual(["main", "@media (max-width: 760px) main"]);
    const left: string[] = [];
    (await read(sheet("styles.css"))).walkRules((rule) => {
      if (rule.selectors.some(namesMain)) left.push(`${where(rule)}${rule.selector} (line ${rule.source?.start?.line})`);
    });
    expect(left).toEqual([]);
  });
});

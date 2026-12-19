import { describe, expect, it } from "vitest";
import postcss from "postcss";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { AppSidebar, pageClass } from "@openbastion/ui";

// After family 44 (ADR-0167), styles.css holds only the page's rules that must come after the
// utilities: the focus outline (0,1,0), which a utility that removes an element's outline must not
// remove, its forced-colors forms, and the reduced-motion reset. Everything else is a default of an
// element (foundation.css) or utilities next to the component that renders it.

type Fs = { readFileSync(p: string, e: "utf8"): string };
const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
const read = async (name: string) => {
  const fsModule = "node:fs";
  const fs = (await import(/* @vite-ignore */ fsModule)) as Fs;
  return postcss.parse(fs.readFileSync(`${cwd}/../packages/design-tokens/${name}`, "utf8"));
};

describe("styles.css after the utilities (ADR-0167, family 44)", () => {
  it("holds only the focus outline, its forced-colors forms and the reduced-motion reset", async () => {
    const rules: string[] = [];
    (await read("styles.css")).walkRules((rule) => {
      const media = rule.parent?.type === "atrule" ? `@media ${(rule.parent as postcss.AtRule).params} ` : "";
      rules.push(`${media}${rule.selectors.join(", ")}`);
    });
    expect(rules).toEqual([
      ":focus-visible",
      "@media (prefers-reduced-motion: reduce) *, *::before, *::after",
      "@media (forced-colors: active) :focus-visible",
      "@media (forced-colors: active) input:focus-visible, select:focus-visible, textarea:focus-visible",
    ]);
  });

  it("gives the page that holds the reference indicators its head through pageClass, at the weight of the rules it replaces", () => {
    const has = "[&:has([data-slot=reference-metrics])]";
    const head = "[&:has([data-slot=reference-metrics])_[data-slot=page-header]]";
    const title = "[&:has([data-slot=reference-metrics])_[data-slot=page-header]_h2]";
    const classes = pageClass.split(" ");
    for (const c of [
      `${has}:[display:grid]`,
      `${has}:[gap:1.1rem]`,
      `${title}:[font-size:var(--ob-reference-page-title-size)]`,
      `${title}:[font-weight:var(--ob-font-weight-bold)]`,
      `${title}:[letter-spacing:var(--ob-reference-page-title-tracking)]`,
      `${head}:[margin-bottom:0]`,
    ]) expect(classes, c).toContain(c);
  });

  it("gives the sidebar's focus outlines the chrome's accent through AppSidebar's class", () => {
    const markup = renderToStaticMarkup(createElement(AppSidebar, { children: null }));
    expect(markup).toContain("data-app-sidebar");
    expect(markup).toContain("[&amp;_:focus-visible]:[outline-color:var(--ob-color-chrome-accent)]");
  });
});

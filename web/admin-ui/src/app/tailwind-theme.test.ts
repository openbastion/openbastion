import { describe, expect, it } from "vitest";
import postcss from "postcss";
import tailwind from "@tailwindcss/postcss";

// ADR-0166: the application's Tailwind entry, compiled as Vite compiles it, gives only utilities
// whose value is a design token; a class of Tailwind's own palette or scale gives nothing.
// The entry is read by Tailwind itself, from disk, as in a build; `from` places the probe beside it.
const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd(); // web/admin-ui, as `npm test` runs
const entry = `${cwd}/src/app/tailwind-probe.css`;
const entryCss = `@import "./tailwind.css";`;

async function compile(classes: string): Promise<string> {
  const css = entryCss + `\n@source not "../..";\n@source inline("${classes}");\n`;
  return (await postcss([tailwind()]).process(css, { from: entry })).css;
}

describe("the Tailwind theme is the design tokens (ADR-0166)", () => {
  it("maps colours, spacing, type and radii to --ob-* variables", async () => {
    const css = await compile("bg-surface text-login-text p-4 text-sm font-semibold rounded-login-control md:gap-mfa-otp-gap");
    expect(css).toContain("background-color: var(--ob-color-bg-surface)");
    expect(css).toContain("color: var(--ob-color-login-text)");
    expect(css).toContain("padding: var(--ob-space-4)");
    expect(css).toContain("font-size: var(--ob-font-size-sm)");
    expect(css).toContain("font-weight: var(--ob-font-weight-semibold)");
    expect(css).toContain("border-radius: var(--ob-login-control-radius)");
    const md = [...css.matchAll(/@media \(width >= 48rem\) \{[\s\S]*?\n\}/g)].map((m) => m[0]).join("\n");
    expect(md).toContain("gap: var(--ob-mfa-otp-gap)"); // breakpoints are the tokens'
  });

  it("gives nothing for Tailwind's own palette, scale or preflight", async () => {
    const css = await compile("bg-red-500 text-blue-600 p-11 text-base shadow-lg rounded-2xl font-black");
    for (const c of ["bg-red-500", "text-blue-600", "p-11", "text-base", "shadow-lg", "rounded-2xl", "font-black"]) expect(css).not.toContain(`.${c}`);
    expect(css).not.toMatch(/oklch|#[0-9a-f]{6}\b/i); // no colour of Tailwind's, only tokens
    expect(css).not.toContain("box-sizing: border-box"); // preflight is not loaded: styles.css is the base
  });

  it("scans the shared authentication package, which lives outside the application", async () => {
    const source = entryCss + `\n@source not "../..";\n`;
    const css = (await postcss([tailwind()]).process(source, { from: entry })).css;
    expect(css).toContain(".min-h-mfa-submit-height"); // used by @openbastion/auth-ui's SecondFactor
  });
});

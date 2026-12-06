// The Tailwind theme (tailwind.css, ADR-0166) may only point at the design tokens: no literal
// colour, no --ob-* variable that the stylesheets do not define, and breakpoints equal to
// --ob-breakpoint-*. Node.js only, like check-contrast.mjs.
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const styles = ["foundation.css", "primitives.css", "styles.css"].map((f) => readFileSync(resolve(root, f), "utf8")).join("\n");
const theme = readFileSync(resolve(root, process.argv[2] ?? "tailwind.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
const defined = new Set([...styles.matchAll(/(--ob-[a-z0-9-]+)\s*:/g)].map((m) => m[1]));
const problems = [];

if (!/@theme\s+inline\s*\{\s*--\*:\s*initial;/.test(theme)) problems.push("the theme must start with `@theme inline { --*: initial;`");

for (const [line, text] of theme.split("\n").entries()) {
  const declaration = text.match(/^\s*(--[a-z0-9*-]+)\s*:\s*(.+?);\s*$/);
  if (!declaration) continue;
  const [, name, value] = declaration;
  if (/(?:#[\da-f]{3,8}\b|\brgba?\s*\(|\bhsla?\s*\(|\boklch\s*\()/i.test(value)) problems.push(`line ${line + 1}: literal colour in ${name}`);
  if (name.startsWith("--breakpoint-")) {
    const token = styles.match(new RegExp(`--ob-${name.slice(2)}\\s*:\\s*([^;]+);`));
    if (!token) problems.push(`line ${line + 1}: ${name} has no --ob-${name.slice(2)}`);
    else if (token[1].trim() !== value.trim()) problems.push(`line ${line + 1}: ${name} is ${value}, --ob-${name.slice(2)} is ${token[1].trim()}`);
    continue;
  }
  if (name === "--*" || name === "--spacing-0" || name === "--spacing-px") continue;
  const ref = value.match(/^var\((--ob-[a-z0-9-]+)\)$/);
  if (!ref) problems.push(`line ${line + 1}: ${name} is not var(--ob-…)`);
  else if (!defined.has(ref[1])) problems.push(`line ${line + 1}: ${ref[1]} is not defined in the stylesheets`);
}

if (problems.length > 0) {
  process.stderr.write("Tailwind theme outside the design tokens:\n" + problems.join("\n") + "\n");
  process.exitCode = 1;
} else {
  process.stdout.write("Tailwind theme: every value is a design token.\n");
}

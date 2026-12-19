import { describe, expect, it } from "vitest";
import { mutedTextClass } from "@openbastion/ui";

// Two classes drew nothing: `ob-muted` (44 uses), which no rule had ever defined, and the error notices an
// application drew as a plain element with the untoned notice (`noticeClass`), once `ob-notice--error`, a
// class without a rule either. The owner chose to tint both (19 December 2026, ADR-0167): muted text takes
// the secondary text token (mutedTextClass), an error notice is an Alert of the danger tone.

type Fs = { readFileSync(p: string, e: "utf8"): string; readdirSync(p: string, o: { recursive: true }): string[] };
const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
const roots = [`${cwd}/src`, `${cwd}/../user-portal/src`, `${cwd}/../packages/ui/src`, `${cwd}/../packages/screen/src`, `${cwd}/../packages/auth-ui/src`];
const sources = async () => {
  const fsModule = "node:fs";
  const fs = (await import(/* @vite-ignore */ fsModule)) as Fs;
  return roots.flatMap((root) => fs.readdirSync(root, { recursive: true })
    .filter((f) => /\.(tsx?|jsx?)$/.test(f) && !/\.test\.|\.spec\./.test(f))
    // Comments may name the class they replace; the code may not.
    .map((f) => ({ file: `${root.split("/").slice(-2).join("/")}/${f}`, text: fs.readFileSync(`${root}/${f}`, "utf8").replace(/\/\*[\s\S]*?\*\/|(^|[^:])\/\/.*$/gm, "$1") })));
};

describe("muted text and error notices carry a tone (ADR-0167, owner's choice of 19 December 2026)", () => {
  it("draws muted text with the secondary text token, never with the ruleless ob-muted", async () => {
    expect(mutedTextClass).toBe("text-fg-secondary");
    const found = (await sources()).filter(({ text }) => /(?<![\w-])ob-muted(?![\w-])/.test(text)).map(({ file }) => file);
    expect(found).toEqual([]);
  });

  it("draws no error notice with the untoned notice class: an error is an Alert of the danger tone", async () => {
    const found = (await sources())
      .filter(({ text }) => /role="alert"[^>]*className=\{noticeClass\}|className=\{noticeClass\}[^>]*role="alert"/.test(text))
      .map(({ file }) => file);
    expect(found).toEqual([]);
  });
});

import { extendTailwindMerge } from "tailwind-merge";

// Joins class names, and resolves Tailwind conflicts the way the cascade used to (ADR-0166): a
// primitive's own utilities come first, its caller's last, and of two utilities that set the same
// property under the same variant only the caller's stays. tailwind-merge has to know the names
// of the token theme (`--*: initial`, web/packages/design-tokens/tailwind.css): a name it does not
// know is not merged — `text-mfa-heading` would be taken for a colour and would drop `text-fg`.
// The token theme gives no `--text-*--line-height`: `text-sm` sets the size only, so it must not
// drop a primitive's `leading-*` (tailwind-merge assumes Tailwind's own theme, where it would).
const merge = extendTailwindMerge({
  override: { conflictingClassGroups: { "font-size": [] } },
  extend: {
    theme: {
      spacing: [
        "mfa-content-width", "mfa-back-height", "mfa-back-gap", "mfa-icon-size", "mfa-icon-heading-gap",
        "mfa-heading-description-gap", "mfa-heading-account-gap", "mfa-account-height", "mfa-account-code-gap",
        "mfa-code-label-gap", "mfa-otp-cell-height", "mfa-otp-gap", "mfa-code-hint-top", "mfa-code-hint-bottom",
        "mfa-submit-height", "mfa-help-margin-top", "mfa-help-padding",
      ],
      text: ["mfa-heading"],
      radius: ["pill", "login-control", "mfa-help"],
      shadow: ["overlay"],
      ease: ["standard"],
    },
  },
});

// A primitive's rule inside `@media` (forced colours, reduced motion, a narrow viewport) used to sit in
// primitives.css, loaded before the utilities, at the specificity of its base rule: any later utility
// of the same property won over it, under that media condition too. As a `forced-colors:`,
// `motion-reduce:` or `[@media(…)]:` utility it would now win, Tailwind writing variants after plain
// utilities, and tailwind-merge keeps both (different variants). So a later class that replaces it
// once the media condition is set aside also removes it (ADR-0167, decision 4; found by the overlay
// bench, a caller's `opacity-[0.5]` on the dialog overlay, then by the navigation bench, a caller's
// sidebar width at 700 px).
const mediaOnly = /^(?:forced-colors:|motion-reduce:|\[@media[^\]]*\]:)/;
function dropOverriddenMediaAdjustments(merged: string): string {
  const classes = merged.split(" ");
  if (!classes.some((c) => mediaOnly.test(c))) return merged;
  return classes.filter((c, i) => {
    const prefix = mediaOnly.exec(c)?.[0];
    if (!prefix) return true;
    const plain = c.slice(prefix.length);
    return !classes.slice(i + 1).some((later) => !mediaOnly.test(later) && !merge(`${plain} ${later}`).split(" ").includes(plain));
  }).join(" ");
}

export function cn(...values: Array<string | false | null | undefined>): string {
  return dropOverriddenMediaAdjustments(merge(values.filter(Boolean).join(" ")));
}

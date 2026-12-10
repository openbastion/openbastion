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

// A primitive's forced-colors adjustment used to be a rule of primitives.css, loaded before the
// utilities: any later utility of the same property won over it, in forced colours too. As a
// `forced-colors:` utility it would now win, Tailwind writing variants after plain utilities, and
// tailwind-merge keeps both (different variants). So a later class that replaces it once the
// variant is set aside also removes it (ADR-0167, decision 4; found by the overlay bench, a
// caller's `opacity-[0.5]` on the dialog overlay).
const forced = "forced-colors:";
function dropOverriddenForcedColors(merged: string): string {
  const classes = merged.split(" ");
  if (!classes.some((c) => c.startsWith(forced))) return merged;
  return classes.filter((c, i) => {
    if (!c.startsWith(forced)) return true;
    const plain = c.slice(forced.length);
    return !classes.slice(i + 1).some((later) => !later.startsWith(forced) && !merge(`${plain} ${later}`).split(" ").includes(plain));
  }).join(" ");
}

export function cn(...values: Array<string | false | null | undefined>): string {
  return dropOverriddenForcedColors(merge(values.filter(Boolean).join(" ")));
}

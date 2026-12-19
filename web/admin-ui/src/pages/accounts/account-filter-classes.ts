// The accounts' filter builder, in Tailwind utilities on the design tokens (ADR-0166, ADR-0167,
// family 13). Each string is what styles.css used to compute for the element (section 09, its two
// passes 09.1 and 09.2, and the related rules of sections 10 and 11), not the rules as written:
// 09.2 replaced most of 09.1, so only the declarations that won are kept.
//
// - The builder's 420 px padding (0.7rem) never applied: 09.2's `padding: clamp(…)` came after it at
//   the same specificity. The rule's 09.1 columns at 760 and 420 px were replaced the same way, and
//   the last rule's `border-bottom: 0` was set back to `1px solid` by 09.2.
// - The join control's own rule (size 0.72rem, grid, gap) lost to `.account-filter-rule label`
//   (0,1,1): its labels keep that rule's 0.75rem, here a descendant variant of the rule.
// - The trigger's and the remove button's `:hover` rules (0,2,0) lost to the ghost button's hover
//   (0,3,0): the ghost variant's hover stays, and they are gone.
// - Rules that reached a primitive as a descendant (`.account-filter-rule label`, `… select`,
//   `.account-filter-actions > button`, `.account-filter-scope [aria-live]`) stay descendant
//   variants of their container, at the same specificity. The select's inline padding differs in a
//   join control (0.65rem) and elsewhere (0.7rem): each is set by the label that holds the select,
//   so no two classes of the same variant and property compete for one element.
// - The rule and its selects asked for the theme's medium radius under its Tailwind name, which
//   nothing defined (foundation.css names its alias `--radius`): their corners computed to 0. The
//   owner chose the radius they asked for (6 px, 11 December 2026): `rounded-md`, the
//   `--ob-radius-md` token. No class, and no comment, names a variable of the Tailwind theme: Tailwind reads every file of the source as
//   candidates and writes such a variable on `:root`, which defined the medium radius (the bench saw
//   the corners round) and would redefine the legacy aliases of foundation.css. Classes name the
//   `--ob-*` token itself.
// - `select:focus` (styles.css then, foundation.css since family 41; 0,1,1) gives a focused select the accent border; the rule's select
//   rule, of the same specificity and later, kept its own. Written first now, as a utility, it
//   keeps it with `[&_select:focus]:…` (0,2,1). That one would also win over `aria-invalid` (0,2,0)
//   on a focused select: no select of the builder is ever invalid.
// - The 420 px variants are nested in the 760 px ones: two `[@media(…)]:` variants on one property
//   do not keep their order otherwise (ADR-0167, family 12).

export const accountFilterTriggerClass = [
  "flex justify-start gap-[0.65rem] min-h-[2.75rem] py-[0.4rem] px-[1rem]",
  "text-fg bg-surface border-focus rounded-[999px] text-[0.86rem] font-[600] leading-[inherit]",
  "[box-shadow:0_0_0_2px_color-mix(in_srgb,var(--ob-color-focus)_12%,transparent)]",
  "aria-expanded:bg-surface-subtle aria-expanded:border-accent",
].join(" ");
export const accountFilterTriggerIconClass = "[flex:0_0_auto]";
export const accountFilterChevronClass = "text-fg-tertiary";
export const accountFilterCountClass = "min-w-[1.45rem] min-h-[1.45rem] inline-grid place-items-center px-[0.25rem] text-fg bg-surface border border-edge rounded-[999px] text-[0.72rem] tabular-nums";

export const accountFilterBarClass = "gap-[0.8rem]";
export const accountFilterToolbarActionsClass = "flex items-center flex-wrap gap-[0.5rem]";
export const accountFilterScopeClass = "text-fg-secondary text-[0.8rem] [&_[aria-live]]:text-fg [&_[aria-live]]:font-[600] [&_[aria-live]]:tabular-nums";

export const accountFilterBuilderClass = "grid gap-[1rem] p-[clamp(0.8rem,2vw,1.25rem)] bg-surface border border-edge rounded-[calc(var(--ob-radius-lg)+0.2rem)] [box-shadow:var(--ob-shadow-sm)]";
export const accountFilterRulesClass = "grid gap-[0.55rem]";
export const accountFilterRuleClass = [
  "grid [grid-template-columns:minmax(5rem,0.48fr)_minmax(9rem,1.1fr)_minmax(7.5rem,0.75fr)_minmax(10rem,1.3fr)_2rem]",
  "[align-items:end] gap-[0.65rem] p-[0.55rem] bg-surface-muted border border-edge rounded-md",
  "[@media(max-width:760px)]:gap-[0.45rem] [@media(max-width:760px)]:[grid-template-columns:minmax(0,1fr)_minmax(0,1fr)_2rem]",
  "[@media(max-width:760px)]:[@media(max-width:420px)]:[grid-template-columns:minmax(0,1fr)_2rem]",
  "[&_label]:grid [&_label]:gap-[0.35rem] [&_label]:min-w-0 [&_label]:text-fg-secondary [&_label]:text-[0.75rem] [&_label]:font-[600]",
  "[&_select]:flex [&_select]:items-center [&_select]:w-full [&_select]:min-w-0 [&_select]:min-h-[2.7rem] [&_select]:py-[0.45rem]",
  "[&_select]:text-fg [&_select]:bg-surface [&_select]:border [&_select]:border-edge-control [&_select:focus]:border-edge-control [&_select]:rounded-md",
  "[&_select]:inherit-font [&_select]:leading-[inherit] [&_select]:text-[0.88rem]",
].join(" ");
export const accountFilterJoinControlClass = "[&_select]:px-[0.65rem] [&_select]:font-[700] [&_select]:[letter-spacing:0.02em] [@media(max-width:760px)]:[grid-column:1/-1] [@media(max-width:760px)]:[@media(max-width:420px)]:[grid-column:1]";
export const accountFilterJoinPlaceholderClass = "self-center py-[0.7rem] px-[0.4rem] text-fg-tertiary text-[0.72rem] font-[700] [letter-spacing:0.06em] [@media(max-width:760px)]:[grid-column:1/-1] [@media(max-width:760px)]:[@media(max-width:420px)]:[grid-column:1]";
export const accountFilterFieldClass = "[&_select]:px-[0.7rem] [@media(max-width:760px)]:[grid-column:1] [@media(max-width:760px)]:[@media(max-width:420px)]:[grid-column:1]";
export const accountFilterOperatorClass = "[&_select]:px-[0.7rem] [@media(max-width:760px)]:[grid-column:2] [@media(max-width:760px)]:[@media(max-width:420px)]:[grid-column:1]";
export const accountFilterValueClass = "[&_select]:px-[0.7rem] [@media(max-width:760px)]:[grid-column:1/3] [@media(max-width:760px)]:[@media(max-width:420px)]:[grid-column:1]";
export const accountFilterRemoveClass = [
  "w-[2rem] h-[2.7rem] min-h-0 [align-self:end] border-0 border-none border-current text-fg-tertiary",
  "text-[1.25rem] font-[weight:inherit] leading-[inherit]",
  "[@media(max-width:760px)]:[grid-column:3] [@media(max-width:760px)]:[grid-row:2/span_2] [@media(max-width:760px)]:[@media(max-width:420px)]:[grid-column:2] [@media(max-width:760px)]:[@media(max-width:420px)]:[grid-row:2/span_3]",
].join(" ");

export const accountFilterActionsClass = "flex items-center flex-wrap gap-[0.75rem] [&>button]:min-h-[2.5rem] [&>button]:[border-style:dashed]";
export const accountFilterFooterClass = "flex items-center justify-between flex-wrap gap-[0.65rem] pt-[0.85rem] px-0 pb-[0.25rem] border-t border-t-edge";

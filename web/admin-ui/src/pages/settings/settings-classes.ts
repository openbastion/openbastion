// Paramètres (docs/ui/reference-screens/openbastion-parametres*.svg): the two columns, the
// declared values in the reference's field shape, and the rules of the Général section, as
// utilities (ADR-0167, family 28). The cards, rows and facts are shared/ui/reference-classes.ts.

export const settingsTabsClass = "min-w-0";
// Two columns, the side panel narrower; one column under 1100 px.
export const settingsLayoutClass = "grid grid-cols-[minmax(0,1.973fr)_minmax(0,1fr)] gap-[1.25rem] [align-items:start] min-w-0 [@media(max-width:1100px)]:grid-cols-[minmax(0,1fr)]";
export const settingsColumnClass = "grid gap-[1.25rem] [align-content:start] min-w-0";

// Declared values are shown in the reference's field shape, never as an editable control:
// two fields a row, one under 760 px; the single variant is one column at every width.
export const settingsFieldsClass = "grid grid-cols-[repeat(2,minmax(0,1fr))] [gap:1.25rem_1.5rem] mt-[0.85rem] [@media(max-width:760px)]:grid-cols-[minmax(0,1fr)]";
export const settingsFieldsSingleClass = "grid grid-cols-[minmax(0,1fr)] [gap:1.25rem_1.5rem] mt-[0.85rem]";
// The label of a declared value: its caption, the read-only Input, a helper line. The rule on the
// field's input beat the page's element rules (`input:hover`, `input:focus`, 0,1,1, in styles.css then,
// in foundation.css since family 41) by order: the variant sits on the label (`[label&_input]:`, 0,1,2) to win by weight, below the
// Input's own states (`aria-invalid:`, `focus-visible:`, 0,2,0).
export const settingsFieldClass = [
  "grid gap-[0.45rem] min-w-0",
  "[&>span]:text-fg-label [&>span]:text-[length:var(--ob-reference-card-subtitle-size)] [&>span]:font-[600]",
  "[label&_input]:w-full [label&_input]:h-[2.5rem] [label&_input]:[padding:0_0.85rem] [label&_input]:text-fg [label&_input]:bg-surface",
  "[label&_input]:border [label&_input]:border-edge [label&_input]:rounded-[var(--ob-reference-control-radius)]",
  "[label&_input]:inherit-font [label&_input]:text-[0.8125rem] [label&_input]:font-[weight:inherit] [label&_input]:leading-[inherit]",
  "[label&_input[readonly]]:cursor-default",
  "[label&_input[readonly]:focus-visible]:[outline:2px_solid_var(--ob-color-focus)] [label&_input[readonly]:focus-visible]:[outline-offset:1px]",
  "[&_small]:text-fg-tertiary [&_small]:text-[length:var(--ob-reference-helper-size)] [&_small]:leading-[1.45]",
].join(" ");

// A label and its value on one line (the unmapped-groups count of Identités).
export const settingsInlineFactClass = [
  "flex flex-wrap [gap:0.35rem_1rem] items-baseline [margin:0_0_1.2rem] text-[length:var(--ob-reference-card-subtitle-size)]",
  "[&>span]:text-fg-label [&>span]:font-[600] [&>strong]:text-fg [&>strong]:font-[400]",
].join(" ");
export const settingsFootnoteClass = "text-fg-tertiary text-[length:var(--ob-reference-helper-size)] leading-[1.5]";
// The body of a note card; a second paragraph keeps a little air above it. Each paragraph carries
// `data-slot="settings-promo-body"`, which its next sibling's rule names (`[data-slot=…] + …`,
// 0,2,0, the weight of the old rule).
export const settingsPromoBodyClass = "text-fg-secondary text-[length:var(--ob-reference-row-description-size)] leading-[1.55] pb-[0.4rem] [[data-slot=settings-promo-body]+&]:pt-[0.35rem]";

// The rules of the Général section: shown in their reference position, declared at deployment.
export const settingsToggleClass = "flex items-start justify-between gap-[1rem] [padding:0.9rem_0] border-b border-b-[color:var(--ob-color-bg-surface-muted)] first:pt-[0.35rem] last-of-type:[border-bottom:0]";
export const settingsToggleCopyClass = "grid gap-[0.3rem] min-w-0";

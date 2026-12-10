// The surfaces, forms, panels and indicators screens are built from, in Tailwind utilities on the
// design tokens (ADR-0166, ADR-0167, family 8). Each string is the rule of primitives.css it
// replaces, declaration for declaration (sections 02.2 and 02.3). Exported for the screens, as
// `hintClass` is.
//
// A part that a rule reaches from outside carries its `data-slot` wherever it is rendered: the pager
// and the section heading (a commands card), the empty state (a session history, a reference panel).
// Those rules stay in CSS and select the part by attribute, at the specificity of the class rules
// they replace.
//
// The fields are the exception: a `.wide` field spans their row, and the fields can be a `Form`,
// which sets its own slot. The rule is a variant of the class, at the specificity of the rule it
// replaces (a class and a class), so it holds on a `Form` too.
//
// In forced colors, the surface, the stat card, the empty state, the note and the pager draw their
// border in CanvasText, as the forced-colors block of primitives.css did.
//
// On a `Form`, whose own utilities came after primitives.css, the form's gap won over the rule's:
// a site that puts one of these classes on a `Form` keeps the form's gap after it.
export const surfaceClass = "min-w-0 bg-surface border border-edge rounded-lg [box-shadow:var(--ob-shadow-sm)] forced-colors:border-[color:CanvasText]";
export const formCardClass = "grid gap-[0.85rem] p-[clamp(1rem,2.5vw,1.5rem)]";
export const formFieldsClass = "grid grid-cols-[repeat(auto-fit,minmax(min(14rem,100%),1fr))] gap-[0.85rem] min-w-0 [&_.wide]:col-[1/-1]";
export const pagerClass = "flex items-center justify-between gap-[1rem] m-0 py-[0.7rem] px-[0.85rem] text-fg-tertiary bg-surface-muted border-t border-t-edge rounded-[0_0_var(--ob-radius-lg)_var(--ob-radius-lg)] text-[0.84rem] tabular-nums forced-colors:border-[color:CanvasText]";

export const panelClass = "grid gap-[0.9rem] p-[clamp(1rem,2.5vw,1.5rem)]";
export const statGridClass = "grid grid-cols-[repeat(auto-fit,minmax(min(15rem,100%),1fr))] gap-[0.85rem] min-w-0";
export const statCardClass = "grid [align-content:start] gap-[0.45rem] min-w-0 min-h-[8.5rem] p-[1.1rem] bg-surface border border-edge rounded-lg [box-shadow:var(--ob-shadow-sm)] [@media(max-width:760px)]:min-h-0 forced-colors:border-[color:CanvasText]";
export const statLabelClass = "text-fg-secondary text-[0.78rem] font-[650] tracking-[0.025em]";
export const statValueClass = "text-fg text-[length:clamp(1.8rem,3vw,2.35rem)] font-[700] leading-[1.1] tabular-nums";
export const statTotalClass = "text-fg-tertiary text-[1rem] font-[500]";
export const statDetailClass = "text-fg-tertiary text-[0.82rem]";
export const emptyStateClass = "grid place-items-center min-w-0 py-[1.6rem] px-[1rem] text-fg-secondary bg-surface-muted border border-dashed border-edge rounded-lg text-[0.9rem] text-center forced-colors:border-[color:CanvasText]";
export const noteClass = "py-[0.75rem] px-[0.9rem] text-fg-secondary bg-surface-muted border border-edge border-s-[3px] border-s-accent rounded-sm text-[0.84rem] forced-colors:border-[color:CanvasText]";
export const sectionHeadingClass = "flex items-center justify-between gap-[1rem] min-w-0 [@media(max-width:760px)]:items-start [@media(max-width:760px)]:flex-col";

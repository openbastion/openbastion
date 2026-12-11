// The data tables, filters, saved views and detail lists screens are built from, in Tailwind
// utilities on the design tokens (ADR-0166, ADR-0167, family 9). Each string is the rule of
// primitives.css it replaces, declaration for declaration (section 02.4). Exported for the screens,
// as `hintClass` is.
//
// A part whose descendants a rule reaches carries its `data-slot` wherever it is rendered: the data
// table (its header and body cells, its actions cell), the filter bar (its label and field), the
// saved views (their label, select and button) and the detail list (its terms and descriptions).
// Those rules stay in primitives.css and select the part by attribute, at the specificity of the
// class rules they replace; so do the rules of styles.css that reach a detail list or an actions
// cell. An actions cell has no class of its own: only those rules style it, by its slot.
//
// The saved view form is the exception: it is a `Form`, which sets its own slot. Its descendant
// rules are variants of its class, at the specificity of the rules they replace (a class and an
// element, a class and a slot).
//
// In forced colors, the filter bar and the detail list draw their border in CanvasText, as the
// forced-colors block of primitives.css did.
//
// On a `Form`, whose own utilities came after primitives.css, the form's display and gap won over
// the rule's: the saved view form keeps the form's after its class.
export const tableWrapClass = "min-w-0 overflow-x-auto rounded-lg";
export const dataTableClass = "w-full min-w-[68rem] [border-collapse:separate] [border-spacing:0] bg-transparent text-[0.86rem]";

export const filterBarClass = "grid gap-[0.55rem] py-[1rem] px-[1.1rem] border-b border-b-edge forced-colors:border-[color:CanvasText]";
export const filterHelpClass = "text-fg-tertiary text-[0.76rem]";
export const savedViewsClass = "grid grid-cols-[minmax(10rem,1fr)_minmax(14rem,1.4fr)_auto] [align-items:end] gap-[0.75rem] pt-[0.75rem] border-t border-t-edge [@media(max-width:760px)]:grid-cols-[1fr] [@media(max-width:760px)]:items-stretch";
export const savedViewFormClass = "flex [align-items:end] gap-[0.5rem] min-w-0 [&_label]:flex-1 [&_input]:w-full [&_input]:min-w-0 [&>[data-slot=button]]:min-h-[2.5rem] [&>[data-slot=button]]:whitespace-nowrap [@media(max-width:760px)]:items-stretch [@media(max-width:760px)]:flex-col";

export const detailListClass = "grid grid-cols-[minmax(7.5rem,0.35fr)_minmax(0,1fr)] gap-y-[0.55rem] gap-x-[1rem] min-w-0 m-0 p-[1rem] bg-surface-muted border border-edge rounded-md text-[0.9rem] [@media(max-width:420px)]:grid-cols-[minmax(0,1fr)] [@media(max-width:420px)]:gap-[0.2rem] forced-colors:border-[color:CanvasText]";

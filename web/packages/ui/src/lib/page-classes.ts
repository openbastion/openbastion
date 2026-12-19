// The frame of a screen and the classes screens share with it, in Tailwind utilities on the design
// tokens (ADR-0166, ADR-0167, family 7). Each string is the rule it replaces, declaration for
// declaration: `.ob-page`, `.ob-page-header`, `.ob-hint`, `.ob-form-actions` and
// `.ob-visually-hidden` of primitives.css, and `.ob-page-subtitle` and the heading classes of styles.css.
// Exported for the screens, as `noticeClass` is. A hint carries `data-slot="hint"` wherever it is
// rendered: the rules that reach it from outside (its `code`, a dashboard page, a screen choice)
// select it by attribute, as they select the page (`data-slot="page"`) and its header
// (`data-slot="page-header"`).
// A page that holds the reference indicators (`data-slot="reference-metrics"`: Accounts, Sessions, Audit,
// Infrastructure) takes the reference head: a wider gap, the 26px/700 title, no margin under the header.
// These were rules of styles.css that found the grid by its slot (ADR-0167, families 23 and 44); each
// variant keeps their weight: `&:has(…)` is (0,2,0), the header (0,3,0), its title (0,3,1).
export const pageClass = [
  "grid gap-[1rem] min-w-0",
  "[&:has([data-slot=reference-metrics])]:[display:grid] [&:has([data-slot=reference-metrics])]:[gap:1.1rem]",
  "[&:has([data-slot=reference-metrics])_[data-slot=page-header]_h2]:[font-size:var(--ob-reference-page-title-size)]",
  "[&:has([data-slot=reference-metrics])_[data-slot=page-header]_h2]:[font-weight:var(--ob-font-weight-bold)]",
  "[&:has([data-slot=reference-metrics])_[data-slot=page-header]_h2]:[letter-spacing:var(--ob-reference-page-title-tracking)]",
  "[&:has([data-slot=reference-metrics])_[data-slot=page-header]]:[margin-bottom:0]",
].join(" ");
export const pageHeaderClass = "grid gap-[0.35rem] min-w-0";
// `.page-heading`, `.page-actions` and `.page-hints` of styles.css, the heading line and the hint
// disclosure.
export const pageHeadingClass = "flex items-center justify-between flex-wrap gap-[0.6rem_1rem] min-w-0 [@media(max-width:760px)]:items-start [@media(max-width:760px)]:flex-col";
export const pageActionsClass = "flex flex-wrap gap-[0.5rem]";
export const pageHintsClass = "grid gap-[0.35rem] min-w-0";
// The disclosure's summary, `[data-slot="page-hints"] > summary` of styles.css (ADR-0167, family 34),
// set on the element: no other rule reaches a summary, and the page-wide focus rule of styles.css,
// `:focus-visible` (0,1,0), forced colours included, gives way to `focus-visible:` (0,2,0) as it gave
// way to the old rule (0,2,1).
export const pageHintsSummaryClass = "w-fit [padding:0.15rem_0] text-accent text-[0.86rem] font-[600] cursor-pointer [&:hover]:underline focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px] focus-visible:rounded-sm";
export const pageSubtitleClass = "max-w-[68ch] text-fg-secondary text-[length:var(--ob-reference-page-subtitle-size)] leading-[1.45]";
export const hintClass = "max-w-[68ch] text-fg-tertiary text-[0.88rem]";
// Muted text: a screen's secondary sentence (an introduction, a field's help, an identifier's label).
// The secondary text token, which keeps WCAG AA contrast on every surface of both themes (5.8:1 and more);
// the tertiary one does not on light surfaces (2.4:1). It replaces `ob-muted`, a class no rule had ever
// defined, which drew nothing: tinting it was the owner's choice (ADR-0167, 19 December 2026).
export const mutedTextClass = "text-fg-secondary";
export const formActionsClass = "flex flex-wrap gap-[0.5rem] justify-end";
// `clip` and `border: 0`, as the rule it replaces: Tailwind's own screen-reader utility sets
// `clip-path` and `border-width` instead (a utility named here would be built: the scanner reads comments).
export const visuallyHiddenClass = "absolute w-px h-px p-0 m-[-1px] overflow-hidden [clip:rect(0,0,0,0)] whitespace-nowrap [border:0]";

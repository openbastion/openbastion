// The indicators, the tabs and the pagination line of the reference screens (section 16 of
// styles.css, ADR-0167, family 23), as Tailwind utilities on the design tokens. A rule that reached
// a child (`.reference-tabs [data-slot="tabs-trigger"]`, `.reference-pager button`) is a variant of
// the parent, of the same weight, so it still wins over the primitive's own utilities.

// Indicator grid: four columns, two from 1080 px, one under 430 px. The page reaches it by
// data-slot="reference-metrics" (the reference page head, pageClass of @openbastion/ui, ADR-0167, family 44).
export const referenceMetricsClass = [
  "grid grid-cols-[repeat(4,minmax(0,1fr))] gap-[1.25rem] min-w-0",
  "[@media(max-width:1080px)]:grid-cols-[repeat(2,minmax(0,1fr))] [@media(max-width:1080px)]:gap-[0.85rem]",
  "[@media(max-width:1080px)]:[@media(max-width:760px)]:gap-[0.65rem]",
  "[@media(max-width:1080px)]:[@media(max-width:760px)]:[@media(max-width:430px)]:grid-cols-[minmax(0,1fr)]",
].join(" ");

// Indicator card: 271 × 108, 12px radius, one figure and what it covers.
export const referenceMetricClass = [
  "grid [align-content:start] gap-[0.35rem] min-w-0 min-h-[var(--ob-reference-metric-height)]",
  "[padding:1rem_var(--ob-reference-card-padding-x)] bg-surface border border-edge rounded-[var(--ob-reference-card-radius)] [box-shadow:var(--ob-shadow-sm)]",
].join(" ");
export const referenceMetricLabelClass = "text-fg-secondary text-[length:var(--ob-reference-metric-label-size)] font-[500]";
const metricValue = "font-[weight:var(--ob-font-weight-bold)] tracking-[var(--ob-reference-metric-value-tracking)] leading-[1.05] tabular-nums";
// The figure, its compact size, and the em dash of a figure the API cannot produce.
export const referenceMetricValueClass = `text-fg text-[length:var(--ob-reference-metric-value-size)] ${metricValue}`;
export const referenceMetricValueCompactClass = `text-fg text-[length:var(--ob-reference-metric-value-size-compact)] ${metricValue}`;
export const referenceMetricValueUnavailableClass = "text-fg-tertiary";
export const referenceMetricDetailClass = "text-fg-tertiary text-[length:var(--ob-reference-metric-detail-size)] leading-[1.35]";
export const referenceMetricDetailAccentClass = "text-accent font-[600]";

// Tabs: 13px labels, a 2.5px indicator, counts beside the active label. On the Tabs root.
export const referenceTabsClass = [
  "[&_[data-slot=tabs-list]]:gap-0 [&_[data-slot=tabs-list]]:min-h-[2rem] [&_[data-slot=tabs-list]]:overflow-x-auto [&_[data-slot=tabs-list]]:border-b [&_[data-slot=tabs-list]]:border-b-edge",
  "[&_[data-slot=tabs-trigger]]:inline-flex [&_[data-slot=tabs-trigger]]:items-baseline [&_[data-slot=tabs-trigger]]:gap-[0.45rem] [&_[data-slot=tabs-trigger]]:min-h-[2.1rem]",
  "[&_[data-slot=tabs-trigger]]:[padding:0_0.9rem_0.55rem] [&_[data-slot=tabs-trigger]]:text-fg-secondary",
  "[&_[data-slot=tabs-trigger]]:[border-bottom:var(--ob-reference-tab-indicator-width)_solid_transparent]",
  "[&_[data-slot=tabs-trigger]]:text-[length:var(--ob-reference-tab-size)] [&_[data-slot=tabs-trigger]]:font-[500] [&_[data-slot=tabs-trigger]]:whitespace-nowrap",
  "[&_[data-slot=tabs-trigger][data-state=active]]:text-accent [&_[data-slot=tabs-trigger][data-state=active]]:border-b-accent [&_[data-slot=tabs-trigger][data-state=active]]:font-[600]",
  "[&_[data-slot=tabs-content]]:pt-[1.25rem]",
].join(" ");
// The count beside a tab's label, in the accent colour on the active tab.
export const referenceTabCountClass = "text-fg-tertiary text-[0.75rem] font-[600] [[data-slot=tabs-trigger][data-state=active]_&]:text-accent";

// Pagination line: the range shown, then the pages the API can serve.
export const referenceTableFooterClass = "flex flex-wrap items-center justify-between gap-[0.75rem] [padding:0.7rem_var(--ob-reference-card-padding-x)] border-t border-t-edge";
export const referenceTableRangeClass = "text-fg-secondary text-[0.72rem]";
// The pager's buttons are ghost Buttons: `[&_button]` (0,1,1) outweighs the Button's utilities
// (0,1,0), as `.reference-pager button` did; the Button already inherits the font's other longhands.
export const referencePagerClass = [
  "inline-flex items-center gap-[0.35rem]",
  "[&_button]:inline-flex [&_button]:items-center [&_button]:justify-center [&_button]:min-w-[1.65rem] [&_button]:h-[1.65rem] [&_button]:[padding:0_0.3rem]",
  "[&_button]:text-fg-secondary [&_button]:bg-transparent [&_button]:[border:0] [&_button]:rounded-[var(--ob-radius-md)]",
  "[&_button]:font-[weight:inherit] [&_button]:text-[0.72rem] [&_button]:cursor-pointer",
  "[&_[data-slot=button]]:min-h-0 [&_[data-slot=button]]:leading-none",
  "[&_button:hover:not(:disabled)]:bg-surface-muted",
  "[&_button[aria-current=page]]:text-accent [&_button[aria-current=page]]:bg-accent-subtle [&_button[aria-current=page]]:font-[700]",
  "[&_button:disabled]:text-fg-tertiary [&_button:disabled]:cursor-not-allowed",
  // The page's button:hover (0,1,1) also reaches a disabled button and came after the pager's rule (in
  // foundation.css since family 40, it comes before); the disabled hover takes one more notch (0,3,1).
  "[&_button:hover:disabled]:bg-transparent [&_button:hover:disabled]:[border-color:currentColor]",
  "[&_button:focus-visible]:[outline:2px_solid_var(--ob-color-focus)] [&_button:focus-visible]:[outline-offset:1px]",
].join(" ");
export const referencePagerGapClass = "text-fg-tertiary text-[0.72rem]";

// Filter bar of a reference table (family 24): a search field, selects and one action on a line
// that wraps. The search and the selects are Labels around a primitive Input or Select, and
// the page's element rules (input:hover, input:focus, select:hover, select:focus, 0,1,1; styles.css's
// then, foundation.css's since family 41) came before the old `.reference-search input` (0,1,1), which won by order only; the field's rules
// take one more notch, the container's element (`[label&_input]`, `[:is(label,span)&_select]`,
// 0,1,2), below the primitives' aria-invalid states (0,2,0).
export const referenceTableToolbarClass = "flex flex-wrap items-center gap-[0.75rem] [padding:1rem_var(--ob-reference-card-padding-x)] [@media(max-width:760px)]:gap-[0.5rem]";
export const referenceSearchClass = [
  "relative flex items-center gap-[0.5rem] flex-[1_1_20rem] min-w-0 h-[2.25rem] [padding:0_0.75rem]",
  "text-fg-tertiary bg-surface-muted border border-edge rounded-[var(--ob-reference-control-radius)]",
  "focus-within:border-focus focus-within:[box-shadow:var(--ob-color-focus-shadow)]",
  "[@media(max-width:760px)]:basis-full",
  "[label&_input]:flex-[1_1_auto] [label&_input]:min-w-0 [label&_input]:min-h-0 [label&_input]:h-full [label&_input]:p-0",
  "[label&_input]:text-fg [label&_input]:bg-transparent [label&_input]:[border:0] [label&_input]:text-[0.78rem]",
  "[label&_input:focus-visible]:[outline:none]",
].join(" ");
// A select with its chevron: a Label, or a span when it sits in a card heading.
export const referenceSelectClass = [
  "relative inline-flex items-center flex-[0_0_auto] h-[2.25rem]",
  "text-fg bg-surface border border-edge rounded-[var(--ob-reference-control-radius)]",
  "focus-within:border-focus focus-within:[box-shadow:var(--ob-color-focus-shadow)]",
  "[:is(label,span)&_select]:h-full [:is(label,span)&_select]:[padding:0_2rem_0_0.85rem] [:is(label,span)&_select]:text-[color:inherit]",
  "[:is(label,span)&_select]:bg-transparent [:is(label,span)&_select]:[border:0] [:is(label,span)&_select]:text-[0.78rem]",
  "[:is(label,span)&_select]:font-[500] [:is(label,span)&_select]:appearance-none",
  "[:is(label,span)&_select:focus-visible]:[outline:none]",
  "[&_svg]:absolute [&_svg]:right-[0.6rem] [&_svg]:text-fg-secondary [&_svg]:pointer-events-none",
].join(" ");
// A filter the API cannot serve yet: composed after referenceSelectClass with cn, which keeps these.
export const referenceSelectUnavailableClass = "bg-surface-muted [:is(label,span)&_select]:text-fg-tertiary";
// The bar's action, a ghost Button composed with cn: these replace the Button's own metrics.
export const referenceToolbarActionClass = [
  "inline-flex items-center gap-[0.45rem] h-[2.25rem] min-h-0 ms-auto px-[0.9rem] py-0",
  "text-fg bg-surface border border-edge rounded-[var(--ob-reference-control-radius)]",
  "text-[0.78rem] font-[600] leading-[inherit] disabled:text-fg-tertiary disabled:cursor-not-allowed",
].join(" ");

// The tables of the reference screens (ADR-0167, family 25). The table also carries the data-table
// class (`dataTableClass`, @openbastion/ui) on some screens: `cn` keeps this width and this size. The
// header and body cells are descendant variants of the table, `.x thead th` (0,1,2), of the weight of
// `[data-slot="data-table"] thead th` in primitives.css, which they still follow. The mockup's tables
// compose referenceMockTableClass after this one with cn (below).
export const referenceTableWrapClass = "overflow-x-auto";
export const referenceTableClass = [
  "w-full min-w-[60rem] [border-collapse:separate] [border-spacing:0] text-[length:var(--ob-reference-table-font-size)]",
  "[&_thead_th]:h-[var(--ob-reference-table-header-height)] [&_thead_th]:[padding:0_var(--ob-reference-card-padding-x)]",
  "[&_thead_th]:text-fg-tertiary [&_thead_th]:bg-surface-muted [&_thead_th]:border-b [&_thead_th]:border-b-edge",
  "[&_thead_th]:text-[length:var(--ob-reference-table-header-size)] [&_thead_th]:font-[700] [&_thead_th]:tracking-[0.06em]",
  "[&_thead_th]:text-start [&_thead_th]:uppercase [&_thead_th]:whitespace-nowrap",
  "[&_tbody_td]:h-[var(--ob-reference-table-row-height)] [&_tbody_td]:[padding:0.5rem_var(--ob-reference-card-padding-x)]",
  "[&_tbody_td]:text-fg-secondary [&_tbody_td]:border-b [&_tbody_td]:border-b-surface-muted [&_tbody_td]:align-middle",
  "[&_tbody_tr:last-child_td]:[border-bottom:0]",
].join(" ");
// The connectors table of Infrastructure is narrower (44rem); `cn` puts it in place of 60rem.
export const referenceTableNarrowClass = "min-w-[44rem]";

// The monospace stack of the mockup (section 09 of styles.css, ADR-0164). The spaces after its commas
// are written `_`: without them, the property's computed value changes.
export const referenceMockMonoClass = `[--ob-mock-mono:"JetBrains_Mono",_"Fira_Code",_ui-monospace,_SFMono-Regular,_Menlo,_Monaco,_Consolas,_monospace]`;
// The mockup's tables, the accounts, the session history and the audit journal (ADR-0167, family 29):
// mono headers, a row hover and accent identifiers. Composed after referenceTableClass with cn, which
// drops the header size, tracking and case of that class, as the section-09 rules (of the same weight,
// later) replaced them. The row hover is `[&_tbody_tr:hover]:`, not `hover:`, which adds
// `@media (hover: hover)`. The identifiers take one more element, `table.x code` (0,1,2): `.account-table
// code` (0,1,1) won over the cell note's `[&_code]:` (0,1,1) by coming after it in styles.css, which a
// utility never does.
export const referenceMockTableClass = [
  referenceMockMonoClass,
  "[&_thead_th]:font-[family-name:var(--ob-mock-mono)] [&_thead_th]:text-[0.68rem] [&_thead_th]:tracking-[0.02em] [&_thead_th]:normal-case",
  "[&_tbody_tr]:[transition:background-color_120ms_ease] [&_tbody_tr:hover]:bg-surface-muted",
  "[table&_code]:font-[family-name:var(--ob-mock-mono)] [table&_code]:font-[600] [table&_code]:text-accent-ink",
].join(" ");
// The badges of the session history and of the audit journal: mono, with a 0.35rem radius,
// `.x [data-slot=badge]` (0,2,0), the weight of the rule they replace.
export const referenceMockTableBadgesClass = "[&_[data-slot=badge]]:font-[family-name:var(--ob-mock-mono)] [&_[data-slot=badge]]:rounded-[0.35rem]";
// The accounts table keeps its actions in a narrow column that wraps, so the reference columns stay
// readable without scrolling sideways: `.x td[data-slot=table-actions]` (0,2,1), after the 20rem minimum
// of the data table in primitives.css, of the same weight.
export const referenceAccountTableClass = "[&_td[data-slot=table-actions]]:min-w-0 [&_td[data-slot=table-actions]]:w-[1%]";

// The cells: the identifier, the address, the note under them, and the muted or warning value.
export const referenceIdentifierClass = "block text-fg text-[length:var(--ob-reference-table-font-size)] font-[600]";
export const referenceAddressClass = "block p-0 text-fg-secondary bg-transparent font-mono text-[0.75rem]";
export const referenceCellNoteClass = [
  "block mt-[0.15rem] text-fg-tertiary text-[length:var(--ob-reference-table-note-size)]",
  "[&_code]:inline-block [&_code]:max-w-[11rem] [&_code]:overflow-hidden [&_code]:p-0 [&_code]:text-fg-tertiary",
  "[&_code]:bg-transparent [&_code]:text-ellipsis [&_code]:align-bottom [&_code]:whitespace-nowrap",
].join(" ");
export const referenceCellMutedClass = "text-fg-tertiary";
export const referenceCellWarningClass = "text-warning";

// The pills of the reference tables: a Badge with a 6px radius and no border. The tones are variants
// of data-tone, `.x[data-tone="info"]` (0,2,0), the weight of `.reference-pill[data-tone="info"]`.
export const referencePillClass = [
  "min-h-0 py-[0.2rem] px-[0.5rem] [border:0] rounded-[var(--ob-reference-pill-radius)] text-[0.688rem] font-[600]",
  "data-[tone=neutral]:text-fg-secondary data-[tone=neutral]:bg-surface-subtle",
  "data-[tone=info]:text-accent data-[tone=info]:bg-accent-subtle",
  "data-[tone=warning]:text-warning data-[tone=warning]:bg-warning-subtle",
].join(" ");
// Rotation flags sit beside the account state, on the same note line.
export const referenceNotePillClass = "ms-[0.3rem]";

// The text link of the reference screens, on an anchor or on a ghost Button. `font: inherit` is
// `inherit-font` and the inherited line height; the hover decoration is `[&:hover]:` (0,2,0), not
// `hover:`, which adds `@media (hover: hover)`.
export const referenceLinkClass = [
  "p-0 text-accent bg-transparent [border:0] inherit-font text-[length:var(--ob-reference-table-font-size)] font-[600] leading-[inherit] cursor-pointer",
  "[&:hover]:underline focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px] focus-visible:rounded-[var(--ob-radius-xs)]",
].join(" ");
// On a Button, the link drops the button's minimum height (it was `[data-slot="button"].reference-link`,
// placed after `.reference-row-actions [data-slot="button"]` and winning over it by order). Written
// before styles.css, it takes one more attribute, `.x[data-slot=button][data-variant]` (0,3,0), to win
// over the row actions' descendant variant (0,2,0); `[data-slot="data-table"] td[data-slot="table-actions"]
// [data-slot="button"]` (0,3,1) of primitives.css still wins over both, as it did.
export const referenceLinkButtonClass = `${referenceLinkClass} [&[data-slot=button][data-variant]]:min-h-0`;

// The last cell and its actions: a narrow column that wraps, so the columns stay readable.
export const referenceOpenCellClass = "text-end";
// The row actions and their small buttons; a link button among them keeps its own minimum height (above).
export const referenceRowActionsClass = [
  "flex flex-wrap gap-[0.3rem] justify-end max-w-[13rem] ms-auto",
  "[&_[data-slot=button]]:min-h-[1.9rem] [&_[data-slot=button]]:[padding:0.25rem_0.55rem] [&_[data-slot=button]]:text-[0.7rem]",
].join(" ");

// The panels, the sections and the approval cards of the reference screens (ADR-0167, family 26).
// One card holds the filters, the table and the pagination line; an empty state that is its direct
// child keeps the card's horizontal padding as a margin (`.reference-panel > [data-slot="empty-state"]`,
// 0,2,0, the same weight as this child variant).
export const referencePanelClass = "min-w-0 overflow-hidden [&>[data-slot=empty-state]]:[margin:1rem_var(--ob-reference-card-padding-x)]";
// The heading line of a panel: a title and its note, and an action or a count on the right. The note
// rule reaches every paragraph of the heading, the last-read hint included, as `.reference-panel-heading p`
// (0,1,1) did.
export const referencePanelHeadingClass = [
  "flex items-start justify-between gap-[1rem] [padding:1rem_var(--ob-reference-card-padding-x)_0]",
  "[&_h3]:text-[0.95rem] [&_p]:mt-[0.25rem] [&_p]:text-fg-tertiary [&_p]:text-[0.72rem]",
].join(" ");
export const referencePanelBadgeClass = "py-[0.2rem] px-[0.45rem] text-accent bg-accent-subtle rounded-[var(--ob-reference-pill-radius)] text-[0.7rem] font-[700]";
// A panel whose data has no public contract says what is missing, and nothing else.
export const referenceUnavailableClass = [
  "grid gap-[0.6rem] justify-items-start [padding:1.5rem_var(--ob-reference-card-padding-x)]",
  "[&_h3]:text-[0.95rem] [&_p]:max-w-[62ch] [&_p]:text-fg-secondary [&_p]:text-[0.8rem] [&_p]:leading-[1.55]",
].join(" ");

// Requests to approve: a heading line and up to three cards, two from 1080 px, one under 760 px.
export const referenceSectionClass = "grid gap-[0.85rem] min-w-0";
export const referenceSectionHeadingClass = [
  "flex items-baseline justify-between gap-[1rem] [&_h3]:text-[1rem] [&_h3]:font-[700]",
  "[@media(max-width:760px)]:items-start [@media(max-width:760px)]:flex-col [@media(max-width:760px)]:gap-[0.35rem]",
].join(" ");
export const approvalCardsClass = [
  "grid grid-cols-[repeat(3,minmax(0,1fr))] gap-[1.25rem] m-0 p-0 [list-style:none]",
  "[@media(max-width:1080px)]:grid-cols-[repeat(2,minmax(0,1fr))]",
  "[@media(max-width:1080px)]:[@media(max-width:760px)]:grid-cols-[minmax(0,1fr)] [@media(max-width:760px)]:gap-[0.85rem]",
].join(" ");
export const approvalCardClass = [
  "grid gap-[0.3rem] h-full [padding:1rem_1.1rem] bg-surface border border-edge rounded-[var(--ob-reference-card-radius)] [box-shadow:var(--ob-shadow-sm)]",
  "[&_header]:flex [&_header]:items-baseline [&_header]:justify-between [&_header]:gap-[0.75rem]",
  "[&_header_strong]:text-fg [&_header_strong]:text-[0.84rem] [&_header_strong]:font-[700]",
].join(" ");
export const approvalCardTimeClass = "text-fg-tertiary text-[0.688rem] whitespace-nowrap";
export const approvalCardAccountClass = "p-0 text-fg-secondary bg-transparent font-mono text-[0.75rem]";
export const approvalCardReasonClass = "text-fg-secondary text-[0.75rem] leading-[1.45]";

// The cards, rows, states and facts of the settings and infrastructure screens (ADR-0167,
// family 27). A card's tone and a list's layout are props of ReferenceCard and ReferenceFacts:
// each state has its own complete class, so no state depends on a descendant rule outweighing
// the element's own rule, nor on the order Tailwind emits two rules of the same weight.
export type ReferenceCardTone = "surface" | "chrome" | "accent";

const referenceCardBaseClass = "grid [align-content:start] gap-0 min-w-0 [padding:1.35rem_var(--ob-reference-card-padding-x)_0] border rounded-[var(--ob-reference-card-radius)]";
export const referenceCardClass: Record<ReferenceCardTone, string> = {
  surface: `${referenceCardBaseClass} text-fg bg-surface border-edge [box-shadow:var(--ob-shadow-sm)]`,
  chrome: `${referenceCardBaseClass} text-[color:var(--ob-color-chrome-text)] bg-[color:var(--ob-color-chrome-card)] border-[color:var(--ob-color-chrome-card)] [box-shadow:var(--ob-shadow-sm)]`,
  accent: `${referenceCardBaseClass} text-fg bg-accent-subtle border-edge-accent [box-shadow:none]`,
};
export const referenceCardHeadClass = "flex items-start justify-between gap-[1rem] [@media(max-width:760px)]:flex-wrap";
export const referenceCardHeadingClass = "grid gap-[0.35rem] min-w-0";
const referenceCardTitleBaseClass = "m-0 font-[weight:var(--ob-font-weight-bold)] tracking-[-0.01em]";
export const referenceCardTitleClass: Record<ReferenceCardTone, string> = {
  surface: `${referenceCardTitleBaseClass} text-fg text-[length:var(--ob-reference-card-title-size)]`,
  chrome: `${referenceCardTitleBaseClass} text-[color:var(--ob-color-chrome-text)] text-[length:var(--ob-reference-card-title-size)]`,
  // The note cards of the reference carry a smaller title.
  accent: `${referenceCardTitleBaseClass} text-fg text-[0.9rem]`,
};
const referenceCardSubtitleBaseClass = "text-[length:var(--ob-reference-card-subtitle-size)] leading-[1.45]";
export const referenceCardSubtitleClass: Record<ReferenceCardTone, string> = {
  surface: `${referenceCardSubtitleBaseClass} text-fg-secondary`,
  chrome: `${referenceCardSubtitleBaseClass} text-[color:var(--ob-color-chrome-muted)]`,
  accent: `${referenceCardSubtitleBaseClass} text-fg-secondary`,
};
export const referenceCardRowsClass = "grid gap-0 mt-[0.85rem]";
const referenceCardFootBaseClass = "[margin:0.9rem_0_0] pb-[1.2rem] text-[length:var(--ob-reference-helper-size)] leading-[1.5] [&_a]:no-underline";
export const referenceCardFootClass: Record<ReferenceCardTone, string> = {
  surface: `${referenceCardFootBaseClass} text-fg-tertiary`,
  chrome: `${referenceCardFootBaseClass} text-[color:var(--ob-color-chrome-muted)]`,
  accent: `${referenceCardFootBaseClass} text-fg-tertiary`,
};
// A card whose table runs edge to edge (Connecteurs): its header and its note keep the inset.
export const referenceCardInsetHeadAndFootClass = "[&>header]:px-[var(--ob-reference-card-padding-x)] [&>p]:px-[var(--ob-reference-card-padding-x)]";
export const referenceChromeLinkClass = "inline-flex items-center gap-[0.4rem] text-[color:var(--ob-color-chrome-accent)] text-[length:var(--ob-reference-row-description-size)] font-[600] no-underline [&:hover]:underline";

// A row: a round mark, a title, one line of detail, and the state on the right.
export const referenceRowClass = "flex items-start gap-[0.9rem] [padding:0.85rem_0] border-b border-b-[color:var(--ob-color-bg-surface-muted)] first:pt-[0.35rem] last:[border-bottom:0] last:pb-[0.9rem]";
export const referenceRowMarkClass = "grid place-items-center flex-[0_0_auto] w-[var(--ob-reference-row-mark-size)] h-[var(--ob-reference-row-mark-size)] text-accent bg-accent-subtle rounded-[50%] text-[0.8125rem] font-[700] leading-[1]";
export const referenceRowCopyClass = "grid gap-[0.3rem] flex-[1_1_auto] min-w-0";
export const referenceRowTitleClass = "text-fg text-[length:var(--ob-reference-row-title-size)] font-[600] leading-[1.35]";
export const referenceRowDescriptionClass = "text-fg-secondary text-[length:var(--ob-reference-row-description-size)] leading-[1.45]";

const referenceStateBaseClass = "inline-flex items-center justify-center flex-[0_0_auto] min-h-[1.5rem] [padding:0.15rem_0.65rem] border rounded-[var(--ob-reference-pill-radius)] text-[length:var(--ob-reference-state-size)] font-[600] whitespace-nowrap";
export const referenceStateClass = {
  accent: `${referenceStateBaseClass} text-accent bg-accent-subtle border-edge-accent`,
  success: `${referenceStateBaseClass} text-success bg-success-subtle border-edge-success`,
  quiet: `${referenceStateBaseClass} text-fg-tertiary bg-surface-muted border-edge`,
  chrome: `${referenceStateBaseClass} text-[color:var(--ob-color-chrome-accent)] bg-[color:var(--ob-color-chrome-card-raised)] border-transparent`,
};

// Label/value pairs of the side panels; a stacked list puts the value under its label.
export const referenceFactsClass = "grid gap-[1.1rem] [margin:0.9rem_0_1.2rem]";
export const referenceFactClass = {
  inline: "grid grid-cols-[8.75rem_minmax(0,1fr)] gap-[0.65rem] items-baseline [@media(max-width:760px)]:grid-cols-[minmax(0,1fr)] [@media(max-width:760px)]:gap-[0.15rem]",
  stacked: "grid grid-cols-[minmax(0,1fr)] gap-[0.25rem] items-baseline",
};
export const referenceFactLabelClass = {
  surface: "text-fg-secondary text-[length:var(--ob-reference-row-description-size)]",
  chrome: "text-[color:var(--ob-color-chrome-muted)] text-[length:var(--ob-reference-row-description-size)]",
};
const referenceFactValueBaseClass = "m-0 text-[length:var(--ob-reference-row-description-size)] [overflow-wrap:anywhere]";
const referenceFactValueClasses = {
  chrome: `${referenceFactValueBaseClass} text-[color:var(--ob-color-chrome-text)]`,
  chromeUnavailable: `${referenceFactValueBaseClass} text-[color:var(--ob-color-chrome-muted)]`,
  inline: `${referenceFactValueBaseClass} text-fg`,
  stacked: `${referenceFactValueBaseClass} text-fg-secondary`,
  unavailable: `${referenceFactValueBaseClass} text-fg-tertiary`,
};
// A value the public API cannot produce is quieter, in every tone and layout.
export function referenceFactValueClass({ chrome, stacked, unavailable }: { chrome: boolean; stacked: boolean; unavailable: boolean }): string {
  const color = chrome
    ? unavailable ? referenceFactValueClasses.chromeUnavailable : referenceFactValueClasses.chrome
    : unavailable ? referenceFactValueClasses.unavailable : stacked ? referenceFactValueClasses.stacked : referenceFactValueClasses.inline;
  const weight = unavailable ? "font-[500]" : stacked ? "font-[400]" : "font-[600]";
  return `${color} ${weight}`;
}
export const referenceFactsActionClass = "inline-flex items-center gap-[0.4rem] [justify-self:start] mb-[1.2rem]";

// A note under a card's content (Paramètres, Infrastructure).
export const referenceInlineNoteClass = "[margin:0.75rem_0_1.2rem] text-fg-tertiary text-[length:var(--ob-reference-helper-size)] leading-[1.5]";

// A switch drawn in its reference position (family 28): the state is the component's prop, so each
// state has its complete class, the knob's position included.
const referenceSwitchBaseClass = "relative inline-block flex-[0_0_auto] w-[2.25rem] h-[1.25rem] mt-[0.15rem] border rounded-[var(--ob-radius-pill)]";
export const referenceSwitchClass = {
  on: `${referenceSwitchBaseClass} bg-accent-strong border-accent-strong`,
  off: `${referenceSwitchBaseClass} bg-surface-subtle border-edge`,
};
const referenceSwitchKnobBaseClass = "absolute top-[50%] left-[0.15rem] w-[0.9rem] h-[0.9rem] bg-surface rounded-[50%]";
export const referenceSwitchKnobClass = {
  on: `${referenceSwitchKnobBaseClass} [transform:translate(0.9rem,-50%)]`,
  off: `${referenceSwitchKnobBaseClass} [transform:translateY(-50%)]`,
};

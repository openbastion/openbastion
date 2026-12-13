// The indicators, the tabs and the pagination line of the reference screens (section 16 of
// styles.css, ADR-0167, family 23), as Tailwind utilities on the design tokens. A rule that reached
// a child (`.reference-tabs [data-slot="tabs-trigger"]`, `.reference-pager button`) is a variant of
// the parent, of the same weight, so it still wins over the primitive's own utilities.

// Indicator grid: four columns, two from 1080 px, one under 430 px. The page reaches it by
// data-slot="reference-metrics" (the reference page head, styles.css section 16).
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
  // styles.css's button:hover (0,1,1) also reaches a disabled button and came after the pager's rule;
  // the utility comes before it, so the disabled hover takes one more notch (0,3,1).
  "[&_button:hover:disabled]:bg-transparent [&_button:hover:disabled]:[border-color:currentColor]",
  "[&_button:focus-visible]:[outline:2px_solid_var(--ob-color-focus)] [&_button:focus-visible]:[outline-offset:1px]",
].join(" ");
export const referencePagerGapClass = "text-fg-tertiary text-[0.72rem]";

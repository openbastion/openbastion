import { cn } from "@openbastion/ui";

// The dashboard (section 13 of styles.css, ADR-0167, family 20), in utilities. Each constant keeps
// the weight of the rule it replaces: a child rule (`.dashboard-welcome h3`, 0,1,1) becomes a
// variant on its parent (`[&_h3]:`, 0,1,1). A variation of a part (the posture panel, its heading,
// its note) is composed with `cn`, which drops the utilities it replaces. The breakpoints are the
// rules' own (1100, 760 and 430 px), written out: the scanner reads literal class names only; two
// of them on one property nest, so that the narrower one stays last.
// `align-content: start` and `justify-self: start` are written as properties: Tailwind's own
// utilities for them give `flex-start`, which a grid item computes differently.

// The page itself: what `[data-slot="page"]:has(.dashboard-welcome)` gave its header. Its opening
// sentence is the page's subtitle, in the shared class: the hint style drew it with the tertiary
// token, 2.4:1 on a light surface, where the subtitle keeps 5.7:1 (WCAG AA) in both themes.
export const overviewPageClass = [
  "gap-[1.25rem]",
  "[&_[data-slot=page-header]]:mb-0",
  "[&_[data-slot=page-header]_h1]:text-[1.625rem] [&_[data-slot=page-header]_h1]:[font-weight:var(--ob-font-weight-bold)]",
].join(" ");

export const welcomeClass = [
  "flex items-center gap-[0.9rem] min-h-[2.875rem] py-[0.65rem] px-[1rem] text-fg bg-accent-subtle",
  "[border:1px_solid_var(--ob-color-border-subtle)] rounded-[0.625rem]",
  "[&_h3]:m-0 [&_h3]:text-fg [&_h3]:text-[0.82rem] [&_h3]:[letter-spacing:0]",
  "[&_p]:m-0 [&_p]:text-fg-secondary [&_p]:text-[0.75rem] [&_p]:leading-[1.45]",
  `[@media(max-width:760px)]:items-start [@media(max-width:760px)]:flex-wrap`,
].join(" ");
export const welcomeCopyClass = `flex items-baseline flex-wrap gap-[0.2rem_1rem] min-w-0 [@media(max-width:760px)]:grid [@media(max-width:760px)]:gap-[0.25rem]`;

export const metricsClass = `grid grid-cols-[repeat(4,minmax(0,1fr))] gap-[1.25rem] [@media(max-width:1100px)]:grid-cols-[repeat(2,minmax(0,1fr))] [@media(max-width:1100px)]:[@media(max-width:430px)]:grid-cols-[minmax(0,1fr)]`;
const metricClass = [
  "grid [align-content:start] gap-[0.45rem] min-w-0 min-h-[7.625rem] py-[1rem] px-[1.15rem] bg-surface",
  "border border-edge rounded-[0.7rem]",
  `[@media(max-width:430px)]:min-h-0`,
].join(" ");
// The tone is a custom property that the mark reads, as `--dashboard-tone` did.
const metricTones = {
  blue: "[--dashboard-tone:var(--ob-color-accent)]",
  cyan: "[--dashboard-tone:var(--ob-color-chrome-accent)]",
  amber: "[--dashboard-tone:var(--ob-color-status-warning)]",
  violet: "[--dashboard-tone:var(--ob-color-accent-strong)]",
} as const;
export const metricToneClass = (tone: keyof typeof metricTones) => cn(metricClass, metricTones[tone]);
export const metricToplineClass = "flex items-center justify-between gap-[0.5rem]";
export const metricLabelClass = "m-0 text-fg-secondary text-[0.75rem] font-[600]";
export const metricMarkClass = "w-[0.55rem] h-[0.55rem] rounded-[50%] bg-[var(--dashboard-tone)] [box-shadow:0_0_0_0.25rem_color-mix(in_srgb,var(--dashboard-tone)_13%,transparent)]";
export const metricValueClass = "[margin:0.05rem_0_0] text-fg text-[2.125rem] font-[700] tracking-[-0.04em] leading-[1.1] tabular-nums";
export const metricUnavailableClass = "[margin:0.15rem_0] text-fg-tertiary text-[0.9rem]";
export const metricDetailClass = "m-0 text-fg-tertiary text-[0.7rem] leading-[1.45]";
// On a ghost Button: `cn` replaces the primitive's padding, colours, size, weight, minimum height and
// line height (the last two were `[data-slot="button"].dashboard-…` in the reference chrome's list);
// its border goes as `border: 0` did.
export const metricLinkClass = "inline-flex items-center gap-[0.4rem] [justify-self:start] mt-[0.1rem] p-0 text-accent-ink bg-transparent [border:0] text-[0.7rem] font-[650] min-h-0 leading-[inherit]";

export const contentGridClass = `grid grid-cols-[minmax(0,1.973fr)_minmax(0,1fr)] gap-[1.25rem] items-stretch [@media(max-width:1100px)]:grid-cols-[minmax(0,1.3fr)_minmax(16rem,1fr)] [@media(max-width:1100px)]:[@media(max-width:760px)]:grid-cols-[minmax(0,1fr)]`;
const panelClass = `min-w-0 py-[1.15rem] px-[1.25rem] bg-surface border border-edge rounded-[0.7rem] [@media(max-width:430px)]:p-[1rem]`;
export const activityPanelClass = cn(panelClass, `py-[1.4rem] px-[1.5rem] min-h-[19.375rem] [@media(max-width:760px)]:min-h-0`);
export const posturePanelClass = cn(panelClass, `flex flex-col py-[1.4rem] px-[1.5rem] min-h-[19.375rem] text-chrome-fg bg-chrome border-chrome [@media(max-width:760px)]:min-h-0`);
export const approvalsPanelClass = cn(panelClass, "min-h-[19rem] pb-[0.75rem]");
export const panelHeadingClass = [
  "flex items-start justify-between gap-[1rem]",
  "[&_h3]:m-0 [&_h3]:text-fg [&_h3]:text-[0.97rem] [&_h3]:tracking-[-0.015em]",
  "[&_p]:[margin:0.25rem_0_0] [&_p]:text-fg-tertiary [&_p]:text-[0.72rem] [&_p]:leading-[1.45]",
  `[@media(max-width:430px)]:gap-[0.6rem]`,
].join(" ");
export const postureHeadingClass = cn(panelHeadingClass, "[&_h3]:text-chrome-fg [&_p]:text-chrome-muted");
export const panelTagClass = "py-[0.25rem] px-[0.45rem] text-fg-tertiary bg-surface-muted border border-edge rounded-[0.3rem] text-[0.58rem] font-[700] tracking-[0.06em] whitespace-nowrap";
export const panelNoteClass = "[margin:0.65rem_0] text-fg-tertiary text-[0.68rem] leading-[1.45]";
export const postureNoteClass = cn(panelNoteClass, "text-chrome-muted");

export const unavailableStateClass = [
  "grid justify-items-center content-center gap-[0.55rem] min-h-[14rem] p-[1.25rem] text-center",
  "[&_strong]:text-fg-secondary [&_strong]:text-[0.8rem]",
  "[&_p]:max-w-[27rem] [&_p]:m-0 [&_p]:text-fg-tertiary [&_p]:text-[0.72rem] [&_p]:leading-[1.5]",
  `[@media(max-width:760px)]:min-h-[11rem]`,
].join(" ");
export const emptyIconClass = "grid place-items-center w-[2.25rem] h-[2.25rem] text-fg-tertiary bg-surface-muted rounded-[0.65rem]";

export const postureTagClass = "py-[0.3rem] px-[0.5rem] text-chrome-accent bg-chrome-raised border border-chrome-edge rounded-[0.3rem] text-[0.58rem] font-[750] tracking-[0.06em]";
export const postureListClass = "grid gap-0 [margin:1.1rem_0_0.9rem]";
export const postureRowClass = [
  "flex items-center justify-between gap-[1rem] [padding:0.7rem_0] [border-bottom:1px_solid_var(--ob-color-chrome-border)] text-chrome-muted text-[0.75rem]",
  "[&_span]:inline-flex [&_span]:items-center [&_span]:gap-[0.55rem]",
  "[&_strong]:text-chrome-fg [&_strong]:text-[0.82rem] [&_strong]:tabular-nums",
].join(" ");
const postureDotClass = "w-[0.48rem] h-[0.48rem] flex-[0_0_auto] rounded-[50%]";
export const postureDotClasses = {
  blue: cn(postureDotClass, "bg-chrome-accent"),
  amber: cn(postureDotClass, "bg-warning"),
  violet: cn(postureDotClass, "bg-accent-strong"),
} as const;
export const postureActionClass = "inline-flex items-center gap-[0.45rem] mt-auto py-[0.65rem] px-0 text-chrome-accent bg-transparent [border:0] text-[0.75rem] font-[650] text-start min-h-0 leading-[inherit]";

export const textLinkClass = "inline-flex items-center gap-[0.4rem] py-[0.25rem] px-0 text-accent-ink bg-transparent [border:0] text-[0.72rem] font-[650] whitespace-nowrap min-h-0 leading-[inherit]";
export const tableWrapClass = "w-full mt-[0.8rem] overflow-x-auto";
export const tableClass = [
  "w-full border-collapse text-left",
  "[&_th]:py-[0.6rem] [&_th]:px-[0.65rem] [&_th]:text-fg-tertiary [&_th]:bg-surface-muted [&_th]:text-[0.59rem] [&_th]:font-[700] [&_th]:tracking-[0.07em] [&_th]:whitespace-nowrap",
  "[&_td]:py-[0.7rem] [&_td]:px-[0.65rem] [&_td]:text-fg-secondary [&_td]:[border-bottom:1px_solid_var(--ob-color-border-subtle)] [&_td]:text-[0.72rem] [&_td]:whitespace-nowrap",
  "[&_td_strong]:block [&_td_small]:block",
  "[&_td_strong]:text-fg [&_td_strong]:text-[0.72rem]",
  "[&_td_small]:mt-[0.18rem] [&_td_small]:text-fg-tertiary [&_td_small]:[font-family:ui-monospace,monospace] [&_td_small]:text-[0.62rem]",
  `[@media(max-width:760px)]:min-w-[38rem]`,
].join(" ");
export const protocolClass = "py-[0.2rem] px-[0.35rem] text-fg-secondary bg-surface-muted rounded-[0.25rem] text-[0.63rem] font-[700]";
export const tableStateClass = "[margin:0.9rem_0_0.25rem] p-[1.2rem] text-fg-tertiary text-center text-[0.75rem]";

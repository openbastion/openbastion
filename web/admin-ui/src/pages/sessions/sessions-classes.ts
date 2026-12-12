import { cn } from "@openbastion/ui";

// The live sessions workspace (section 14 of styles.css, ADR-0167, family 21), in utilities. Each
// constant keeps the weight of the rule it replaces: a child rule (`.sessions-live-search label`,
// 0,1,1) becomes a variant on its parent (`[&_label]:`, 0,1,1). A rule that overrode a primitive at
// equal weight (`.sessions-live-item` on the ghost Button, `.session-alert-tab-badge` on the Badge)
// is passed as the primitive's className: its `cn` drops the utilities it replaces. The
// breakpoints are the rules' own (1080, 760 and 430 px), written out: the scanner reads literal
// class names only; two of them on one property nest, so that the narrower one stays last.
// `align-content` is written as a property: Tailwind's `content-start` gives `flex-start`.
// The search field's border colour is written `[&_div_input]:` (0,1,2): the old rule (0,1,1) won over
// `input:hover` and `input:focus` (0,1,1) by coming after them in styles.css, which a utility never does.
// The search field's `font: inherit` is the Input's own (`inherit-font`): written again, it would come after
// the field's size and undo it.

// The tabs of the sessions page: a grid item that may shrink below its tab list.
export const sessionTabsClass = "min-w-0";
// The count of unacknowledged alerts in its tab, on a warning Badge.
export const alertTabBadgeClass = "text-[0.66rem] leading-[1.2]";

// The monospace stack of the mockup (section 09), which the identifiers in the queue and the
// detail heading read from the workspace, as `.sessions-live-workspace` declared it. The spaces after
// its commas are written `_`: without them, the property's computed value changes.
export const workspaceClass = [
  `[--ob-mock-mono:"JetBrains_Mono",_"Fira_Code",_ui-monospace,_SFMono-Regular,_Menlo,_Monaco,_Consolas,_monospace]`,
  "grid grid-cols-[minmax(17rem,318fr)_minmax(0,798fr)] gap-[1.75rem] items-stretch mt-[1.1rem]",
  "[@media(max-width:1080px)]:grid-cols-[minmax(15rem,0.85fr)_minmax(0,1.5fr)] [@media(max-width:1080px)]:gap-[1rem]",
  "[@media(max-width:1080px)]:[@media(max-width:760px)]:grid-cols-[minmax(0,1fr)] [@media(max-width:1080px)]:[@media(max-width:760px)]:gap-[0.8rem]",
].join(" ");

const panelClass = [
  "min-w-0 min-h-[39.5rem] bg-surface border border-edge rounded-[0.75rem] [box-shadow:var(--ob-shadow-sm)]",
  "[@media(max-width:760px)]:min-h-0",
].join(" ");
export const queueClass = cn(panelClass, "flex flex-col p-[1rem]");
// While a screen is open, the detail takes the whole row (`.sessions-live-workspace--screen`).
export function detailClass(screen: boolean) {
  return cn(
    panelClass,
    "py-[1.35rem] px-[1.5rem] [&_[data-slot=detail-list]]:max-w-[42rem] [@media(max-width:760px)]:p-[1rem]",
    screen && "col-[1/-1]",
  );
}

export const panelHeadingClass = [
  "flex items-start justify-between gap-[0.8rem]",
  "[&_h3]:m-0 [&_h3]:text-fg [&_h3]:text-[0.9rem] [&_h3]:tracking-[-0.015em]",
  "[&_p]:[margin:0.25rem_0_0] [&_p]:text-fg-tertiary [&_p]:text-[0.7rem]",
].join(" ");
export const detailHeadingClass = cn(
  panelHeadingClass,
  "items-center mb-[1.1rem] pb-[0.95rem] border-b border-b-edge [&_h3]:text-[1.05rem]",
  // `.sessions-live-detail-heading p code` (0,1,2) over the mockup's identifier rule.
  "[&_p_code]:font-[family-name:var(--ob-mock-mono)] [&_p_code]:font-[600] [&_p_code]:text-fg-tertiary [&_p_code]:text-[0.65rem]",
);

// The lookup form: its label, its row, and the Input and Button it holds.
export const searchClass = [
  "grid gap-[0.35rem] [margin:1rem_0_0.75rem]",
  "[&_label]:text-fg-secondary [&_label]:text-[0.68rem] [&_label]:font-[650]",
  "[&_input]:w-full [&_input]:min-w-0 [&_input]:min-h-[2.3rem] [&_input]:py-[0.45rem] [&_input]:px-[0.6rem] [&_input]:text-fg [&_input]:bg-canvas",
  "[&_input]:border [&_div_input]:border-edge [&_input]:rounded-[0.45rem] [&_input]:text-[0.73rem]",
  "[&_[data-slot=button]]:flex-[0_0_auto] [&_[data-slot=button]]:min-h-[2.3rem] [&_[data-slot=button]]:px-[0.65rem] [&_[data-slot=button]]:text-[0.7rem]",
  "[@media(max-width:430px)]:[&_[data-slot=button]]:w-full",
].join(" ");
export const searchRowClass = "flex gap-[0.4rem] min-w-0 [@media(max-width:430px)]:flex-wrap";

export const listClass = "grid [align-content:start] gap-[0.55rem] min-h-0 overflow-y-auto [@media(max-width:760px)]:max-h-[22rem]";
// On a ghost Button: `cn` replaces the primitive's display, gap, padding, colours, border, radius,
// minimum height, line height and size. The primitive's hover (0,3,0) outweighs the old
// `.sessions-live-item:hover` (0,2,0), which never applied: it has no successor.
export const itemClass = [
  "grid gap-[0.4rem] w-full min-w-0 p-[0.8rem] text-fg-secondary bg-surface border border-edge rounded-[var(--ob-login-control-radius)] text-left",
  "min-h-0 leading-[inherit] text-[length:inherit]",
  "[&[aria-current=true]]:bg-accent-subtle [&[aria-current=true]]:border-accent [&[aria-current=true]]:[box-shadow:inset_3px_0_0_var(--ob-color-accent)]",
  "[&_.reference-pill]:font-[family-name:var(--ob-mock-mono)] [&_.reference-pill]:rounded-[0.35rem]",
].join(" ");
export const itemTopClass = "flex items-center justify-between gap-[0.5rem] [&_strong]:overflow-hidden [&_strong]:text-fg [&_strong]:text-[0.78rem] [&_strong]:text-ellipsis [&_strong]:whitespace-nowrap";
export const itemAccountClass = "overflow-hidden text-accent-ink font-[family-name:var(--ob-mock-mono)] font-[600] text-[0.72rem] text-ellipsis whitespace-nowrap";
export const itemMetaClass = [
  "flex items-center justify-between gap-[0.5rem] text-fg-tertiary text-[0.62rem]",
  "[&_code]:overflow-hidden [&_code]:text-ellipsis [&_code]:font-[family-name:var(--ob-mock-mono)] [&_code]:font-[600] [&_code]:text-accent-ink [&_code]:text-[0.66rem]",
  "[&_time]:flex-[0_0_auto] [&_time]:font-[family-name:var(--ob-mock-mono)]",
].join(" ");

export const listStateClass = "m-0 py-[1rem] px-[0.35rem] text-fg-tertiary text-center text-[0.72rem]";
export const truncatedClass = "[margin:0.65rem_0_0] text-warning text-[0.68rem] leading-[1.4]";
export const decisionActionsClass = "flex flex-wrap gap-[0.65rem] mt-[1.1rem] pt-[1rem] border-t border-t-edge";

export const emptyClass = [
  "grid justify-items-center [align-content:center] min-h-[34rem] p-[2rem] text-center [@media(max-width:760px)]:min-h-[16rem]",
  "[&_h3]:m-0 [&_h3]:text-fg [&_h3]:text-[0.95rem]",
  "[&_p]:max-w-[27rem] [&_p]:[margin:0.5rem_0_0] [&_p]:text-fg-tertiary [&_p]:text-[0.75rem] [&_p]:leading-[1.55]",
].join(" ");
export const emptyIconClass = "grid place-items-center w-[2.8rem] h-[2.8rem] mb-[0.85rem] text-accent bg-accent-subtle rounded-[0.7rem]";

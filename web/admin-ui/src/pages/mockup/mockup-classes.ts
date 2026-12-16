// The mockup's simulated elements (section 09 of styles.css, ADR-0164), in utilities (ADR-0167,
// family 30). Each constant keeps the weight of the rule it replaces: a child rule
// (`.simulated-event p`, 0,1,1) becomes a variant on its parent (`[&_p]:`, 0,1,1). The monospace
// stack is read with its fallbacks, as the rules did: the variable is not always set above them.

// The panel of a simulated surface, its heading line, its title, its note and its actions.
export const simulatedPanelClass = "mt-[1.1rem] [padding:1rem_1.25rem] bg-surface border border-edge rounded-[0.75rem]";
export const simulatedPanelHeadingClass = [
  "flex items-start justify-between gap-[0.8rem] flex-wrap",
  "[&_h3]:m-0 [&_h3]:text-fg [&_h3]:text-[0.9rem]",
].join(" ");
export const simulatedPanelNoteClass = "[margin:0.25rem_0_0.75rem] text-fg-secondary text-[0.72rem]";
export const simulatedPanelActionsClass = "flex items-center gap-[0.6rem]";

// The "simulated" badge: a dashed warning border over the Badge's own, `.x[data-slot=badge]` (0,2,0).
// `.simulated-badge` (0,1,0) won over the Badge's border by coming after it, forced colors included,
// which a utility never does.
export const simulatedBadgeClass = "[&[data-slot=badge]]:[border:1px_dashed_var(--ob-color-status-warning)]";
// A muted value, and the badge of a session the administrator opened.
export const simulatedMutedClass = "text-fg-secondary";
export const simulatedOriginClass = "ml-[0.4rem]";

// The simulated sessions table: its actions cell lays its buttons out on one wrapping line,
// `.x [data-slot=table-actions]` (0,2,0), the weight of the rule it replaces.
export const simulatedSessionsTableClass = [
  "[&_[data-slot=table-actions]]:flex [&_[data-slot=table-actions]]:flex-wrap",
  "[&_[data-slot=table-actions]]:gap-[0.4rem] [&_[data-slot=table-actions]]:justify-end",
].join(" ");

// The structured audit events. `.simulated-event-details` set a secondary colour that
// `.simulated-event p` (0,1,1) always replaced: the details paragraph keeps the primary text colour.
export const simulatedEventListClass = "grid gap-[0.5rem] m-0 p-0 [list-style:none]";
export const simulatedEventClass = [
  "[padding:0.7rem_0.9rem] bg-surface-muted border border-edge rounded-[0.6rem]",
  "font-[family-name:var(--ob-mock-mono,_ui-monospace,_monospace)] text-[0.72rem]",
  "[&_p]:[margin:0.25rem_0_0] [&_p]:text-fg",
].join(" ");
export const simulatedEventTopClass = [
  "flex justify-between gap-[0.5rem]",
  "[&_code]:text-accent-ink [&_code]:font-[600] [&_time]:text-fg-secondary",
].join(" ");

// The inspection drawer, a Sheet: composed after the Sheet's classes with cn. On the right, it
// covers the whole height, square, and is not moved back to the centre as a dialog is:
// `.x[data-variant=sheet][data-side=right]` (0,3,0), the weight of the rule it replaces.
export const simulatedDrawerClass = [
  "grid [align-content:start] gap-[0.8rem]",
  "[&[data-variant=sheet][data-side=right]]:[top:0] [&[data-variant=sheet][data-side=right]]:[right:0]",
  "[&[data-variant=sheet][data-side=right]]:[bottom:0] [&[data-variant=sheet][data-side=right]]:[left:auto]",
  "[&[data-variant=sheet][data-side=right]]:w-[min(28rem,calc(100vw-1.5rem))] [&[data-variant=sheet][data-side=right]]:[max-height:none]",
  "[&[data-variant=sheet][data-side=right]]:[height:100%] [&[data-variant=sheet][data-side=right]]:[transform:none]",
  "[&[data-variant=sheet][data-side=right]]:[border-radius:0]",
].join(" ");
// The simulated stream, its facts and its command list.
export const simulatedStreamClass = [
  "grid place-items-center min-h-[10rem] text-chrome-fg bg-[var(--ob-palette-navy-900)] rounded-[0.6rem]",
  "font-[family-name:var(--ob-mock-mono,_ui-monospace,_monospace)] text-[0.75rem]",
].join(" ");
export const simulatedDrawerFactsClass = [
  "grid gap-[0.4rem] m-0",
  "[&_div]:flex [&_div]:justify-between [&_div]:gap-[1rem] [&_dt]:text-fg-secondary [&_dd]:m-0",
].join(" ");
export const simulatedActivityClass = "m-0 pl-[1.1rem] text-[0.75rem]";
// The actions of the administrative session dialog.
export const simulatedDialogActionsClass = "flex justify-end gap-[0.5rem] mt-[1rem]";

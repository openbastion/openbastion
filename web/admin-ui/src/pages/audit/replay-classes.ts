// The replay of a screen recording (VideoReplay, ReplayControls), in Tailwind utilities on the design
// tokens (ADR-0167, family 38): the event markers (`.screen-events*`, ADR-0111) and the controls under
// the frame (`.replay-controls`) of styles.css, declaration for declaration, on the legacy aliases'
// tokens; the small radius is `rounded-sm`, the token the alias named.
//
// The markers' heading and items are reached from the box and the list, as they were: variants at the
// weight of the rules they replace, `[&_h3]` and `[&_li]` (0,1,1), the current marker (0,2,1), the
// spacing between items (0,1,2). The controls' labels, `[&_label]` (0,1,1), win over the Label's own
// display (0,1,0).
//
// The controls compose after `formActionsClass` through `cn`: the rule won over the row's alignment
// by its place in the cascade, and tailwind-merge drops the row's `justify-end` the same way.
export const replayEventsClass = "mt-[var(--ob-space-3)] p-[var(--ob-space-3)] [border:1px_solid_var(--ob-color-border-control)] rounded-sm [&_h3]:m-0";

export const replayEventsListClass = [
  "[list-style:none] [margin:var(--ob-space-2)_0_0] p-0",
  "[&_li]:flex [&_li]:flex-wrap [&_li]:justify-between [&_li]:[gap:var(--ob-space-1)_var(--ob-space-3)] [&_li]:p-[var(--ob-space-2)] [&_li]:[border-inline-start:3px_solid_var(--ob-color-border-control)] [&_li]:[overflow-wrap:anywhere]",
  "[&_li[aria-current=time]]:[border-inline-start-color:var(--ob-color-chrome-accent)] [&_li[aria-current=time]]:[background:var(--ob-color-bg-surface-subtle)]",
  "[&_li+li]:mt-[var(--ob-space-1)]",
].join(" ");

// The runs of inputs (ADR-0206): the markers' list, bounded, since a session can have hundreds.
export const inputAuthorsListClass = `${replayEventsListClass} max-h-[20rem] overflow-y-auto`;

export const replayEventsNoteClass = "[margin:var(--ob-space-2)_0_0] [color:var(--ob-color-text-secondary)] [font-size:0.875rem]";

export const replayControlsClass = "flex-wrap items-center justify-start [&_label]:inline-flex [&_label]:items-center [&_label]:gap-[0.5rem]";

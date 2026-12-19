// The recorded commands of a session (GET /sessions/{id}/recording), as Tailwind utilities on the design
// tokens (ADR-0166, ADR-0167, family 43): what `.commands-card` and `.commands` of styles.css drew,
// declaration for declaration. Each class keeps the weight of the rule it replaces: a descendant rule
// becomes a variant on its parent (`.commands li`, 0,1,1, is `[&_li]:`; `.commands-card [data-slot=…]`,
// 0,2,0, is `[&_[data-slot=…]]:`), which wins over the primitives' own utilities (0,1,0) by weight.

// The card: a surface whose corners clip the list, its heading on a line of its own, its pager's corners
// following the card's.
export const recordedCommandsCardClass = [
  "overflow-hidden",
  "[&_[data-slot=section-heading]]:[padding:1rem_1.25rem] [&_[data-slot=section-heading]]:[border-bottom:1px_solid_var(--ob-color-border-subtle)]",
  "[&_[data-slot=pager]]:[border-radius:0_0_var(--ob-radius-lg)_var(--ob-radius-lg)]",
].join(" ");

// The list: the chrome's terminal colours in the monospace face, numbered in the chrome's accent, each
// entry's time dimmed before its command. Only the card renders it, so its corners and its height are the
// card's (`.commands-card .commands` set them over `.commands`): square, and 30rem at most.
export const recordedCommandsListClass = [
  "[margin:0] [padding:0.5rem_1.25rem_0.75rem_3.25rem] [background:var(--ob-color-chrome-background)] [color:var(--ob-color-chrome-text)]",
  "[font-family:var(--ob-font-family-mono)] [font-size:0.84rem] [line-height:1.7] [border-radius:0] [max-height:30rem] [overflow:auto]",
  "[&_li]:[padding:0.12rem_0] [&_li::marker]:[color:var(--ob-color-chrome-accent)]",
  "[&_time]:[color:var(--ob-color-chrome-muted)] [&_time]:[font-size:0.76rem] [&_time]:[margin-right:0.5rem]",
  "[&_code]:[color:inherit] [&_code]:[background:transparent] [&_code]:[padding:0] [&_code]:[font-size:inherit]",
].join(" ");

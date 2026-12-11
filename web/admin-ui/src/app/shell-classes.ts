// The operator shell, in Tailwind utilities on the design tokens (ADR-0166, ADR-0167, family 14).
// Each string is what styles.css computed for the element across its passes (sections 05, 08, 12 and
// 15), not the rules as written: later passes replaced most of the first one.
//
// The palette's trigger. Its last passes (12, 15) reset the padding, the width and the minimum width
// the narrow-viewport rules of sections 05 and 08 set: only `justify-content` (760 px), the hidden
// label and key (760 px) and `flex` (420 px) of those rules ever applied. Its hover is written
// `[&:hover]` (0,2,0), as `.command-trigger:hover` was: styles.css keeps `button:hover` (0,1,1),
// which must not win, and Tailwind's `hover:` would also add a `(hover: hover)` condition.
export const commandTriggerClass = [
  "inline-flex items-center gap-[0.65rem] w-full min-w-0 min-h-[2.35rem] py-[0.4rem] px-[0.7rem]",
  "text-fg-secondary bg-surface-muted border border-edge rounded-[0.5rem] whitespace-nowrap text-left text-[0.82rem]",
  "[&:hover]:text-fg [&:hover]:bg-surface-subtle [&:hover]:border-edge-control",
  "[&_kbd]:[margin-inline-start:auto] [&_kbd]:py-[0.12rem] [&_kbd]:px-[0.35rem] [&_kbd]:text-fg-secondary [&_kbd]:bg-surface [&_kbd]:border [&_kbd]:border-edge [&_kbd]:rounded-[0.25rem] [&_kbd]:inherit-font [&_kbd]:text-[0.68rem]",
  "[@media(max-width:760px)]:justify-center [@media(max-width:760px)]:[grid-column:1] [@media(max-width:760px)]:[grid-row:1]",
  "[@media(max-width:760px)]:[&>span:nth-child(2)]:hidden [@media(max-width:760px)]:[&_kbd]:hidden [@media(max-width:420px)]:[flex:0_0_2.5rem]",
].join(" ");

// The decorative arrow at the end of each palette option.
export const commandEnterClass = "grid place-items-center [flex:0_0_1.6rem] w-[1.6rem] h-[1.6rem] text-fg-tertiary bg-surface-muted border border-edge rounded-[5px]";

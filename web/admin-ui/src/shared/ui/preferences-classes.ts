// The operator preferences dialog and its shortcut help, in Tailwind utilities on the design tokens
// (ADR-0166, ADR-0167, family 12). Each string is the rule of styles.css it replaces, declaration
// for declaration (section 08). The rules that reach a descendant (the fields' labels and selects,
// the checkbox and its label, the shortcut list) stay descendant variants of their container's
// class, at the specificity of the rules they replace: the primitives they reach (`Label`,
// `Select`, `Checkbox`) carry their own utilities, which a descendant rule overrode.
//
// The checkbox's label is the label that holds a checkbox (`:has(>[data-slot=checkbox])`), at a
// specificity above the fields' other labels, as `.preferences-fields .preferences-checkbox` was.
export const preferencesBackdropClass = "fixed z-[110] inset-0 grid [place-items:center] p-[1rem] overflow-y-auto bg-overlay [backdrop-filter:blur(3px)]";
export const preferencesDialogClass = "grid gap-[1.2rem] w-[min(100%,42rem)] max-h-[min(90dvh,54rem)] p-[clamp(1rem,3vw,1.5rem)] overflow-y-auto [overscroll-behavior:contain] text-fg bg-surface border border-edge-control rounded-lg [box-shadow:var(--ob-shadow-overlay)] motion-reduce:[scroll-behavior:auto]";
export const preferencesDialogHeadClass = "flex [align-items:flex-start] justify-between gap-[1rem] [&>div]:grid [&>div]:gap-[0.35rem] [&_h2]:text-[1.25rem]";
export const preferencesCloseClass = "flex-[0_0_2.5rem] w-[2.5rem] min-h-[2.5rem] p-0 text-[1.3rem]";
export const preferencesFieldsClass = [
  "grid grid-cols-[repeat(2,minmax(0,1fr))] gap-[1rem]",
  "[&_label]:grid [&_label]:[align-content:start] [&_label]:gap-[0.35rem] [&_label]:min-w-0 [&_label]:text-fg-secondary [&_label]:text-[0.82rem] [&_label]:font-[650]",
  "[&_select]:w-full [&_select]:min-w-0",
  "[&_label:has(>[data-slot=checkbox])]:flex [&_label:has(>[data-slot=checkbox])]:items-center [&_label:has(>[data-slot=checkbox])]:gap-[0.65rem] [&_label:has(>[data-slot=checkbox])]:self-center [&_label:has(>[data-slot=checkbox])]:min-h-[2.7rem]",
  "[&_[data-slot=checkbox]]:w-[1.1rem] [&_[data-slot=checkbox]]:h-[1.1rem] [&_[data-slot=checkbox]]:[accent-color:var(--brand)]",
  "[@media(max-width:760px)]:grid-cols-[1fr_1fr] [@media(max-width:760px)]:[@media(max-width:420px)]:grid-cols-[1fr]",
].join(" ");
export const shortcutHelpClass = [
  "grid gap-[0.65rem] p-[1rem] bg-surface-muted border border-edge rounded-md",
  "[&_h3]:text-[0.9rem]",
  "[&_dl]:grid [&_dl]:gap-[0.55rem] [&_dl]:m-0",
  "[&_dl>div]:flex [&_dl>div]:items-center [&_dl>div]:justify-between [&_dl>div]:flex-wrap [&_dl>div]:gap-y-[0.5rem] [&_dl>div]:gap-x-[1rem]",
  "[&_dt]:text-fg-secondary [&_dt]:text-[0.84rem]",
  "[&_dd]:flex [&_dd]:items-center [&_dd]:gap-[0.25rem] [&_dd]:m-0",
  "[&_kbd]:py-[0.12rem] [&_kbd]:px-[0.4rem] [&_kbd]:text-fg [&_kbd]:bg-surface [&_kbd]:border [&_kbd]:border-edge-control [&_kbd]:rounded-[5px] [&_kbd]:inherit-font [&_kbd]:text-[0.75rem]",
].join(" ");
export const preferencesStorageErrorClass = "py-[0.7rem] px-[0.85rem] text-danger-strong bg-danger-subtle border border-danger rounded-sm text-[0.85rem]";

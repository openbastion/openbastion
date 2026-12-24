// The workspace of the remote screens (ScreenWorkspace), in Tailwind utilities on the design tokens
// (ADR-0167, family 35). Each string is the `.screen-workspace*` rule of styles.css it replaces,
// declaration for declaration, its narrow-screen variant included (640 px).
//
// The tab's own button and its label are reached from the tab, as they were: variants of the tab at
// the weight of the rules they replace, so `.screen-workspace-tab [role="tab"]` (0,2,0) still wins
// over the page-wide `button:hover` (0,1,1), and the chosen tab (0,3,0) over both.
//
// The panel keeps its `screen-workspace-panel` name, without a rule: the browser test of the screens
// selects the panels by it (test/integration/screen_vnc_browser_test.go). Its rule on the screen it
// holds, `.screen-workspace-panel .screen` (0,2,0), is a variant of the panel at the same weight.
export const screenWorkspaceClass = "fixed inset-0 z-[80] flex flex-col min-w-0 min-h-0 overflow-hidden bg-canvas text-fg";

export const screenWorkspaceHeaderClass = "flex items-center justify-between gap-[0.75rem] min-h-[3.5rem] [padding:0.4rem_0.75rem] border-b border-b-edge bg-surface [@media(max-width:640px)]:items-start [@media(max-width:640px)]:[padding-inline:0.4rem]";

export const screenWorkspaceTabsClass = "flex flex-[1_1_auto] gap-[0.4rem] min-w-0 overflow-x-auto";

export const screenWorkspaceTabClass = [
  "flex flex-[0_1_16rem] items-center min-w-[8rem] border border-edge rounded-[var(--ob-radius-md,0.5rem)] bg-canvas [@media(max-width:640px)]:basis-[12rem]",
  "[&_[role=tab]]:flex [&_[role=tab]]:flex-[1_1_auto] [&_[role=tab]]:items-center [&_[role=tab]]:justify-between [&_[role=tab]]:gap-[0.5rem] [&_[role=tab]]:min-w-0 [&_[role=tab]]:[padding:0.5rem_0.65rem] [&_[role=tab]]:[border:0] [&_[role=tab]]:[border-radius:inherit] [&_[role=tab]]:[color:inherit] [&_[role=tab]]:[background:transparent] [&_[role=tab]]:text-left [&_[role=tab]]:cursor-pointer",
  "[&_[role=tab][aria-selected=true]]:[background:var(--ob-color-bg-selected)] [&_[role=tab][aria-selected=true]]:[outline:2px_solid_var(--ob-color-focus)] [&_[role=tab][aria-selected=true]]:[outline-offset:-2px]",
  "[&_[role=tab]_span]:overflow-hidden [&_[role=tab]_span]:text-ellipsis [&_[role=tab]_span]:whitespace-nowrap",
  "[&_[role=tab]_small]:text-fg-tertiary [&_[role=tab]_small]:text-[0.75rem] [&_[role=tab]_small]:whitespace-nowrap",
].join(" ");

export const screenWorkspaceCountClass = "text-fg-tertiary text-[0.75rem] whitespace-nowrap";

export const screenWorkspacePanelClass = "screen-workspace-panel flex-[1_1_auto] min-w-0 min-h-0 overflow-auto p-[0.75rem] [&[hidden]]:[display:none] [&_.screen]:[max-width:none] [@media(max-width:640px)]:p-[0.35rem]";

export const screenWorkspaceNoticeClass = "[padding:0.5rem_0.75rem_0]";

export const screenWorkspaceToastClass = "fixed z-[81] top-[0.75rem] right-[0.75rem] w-[min(32rem,calc(100vw-1.5rem))]";

export const screenWorkspaceNoteClass = "[margin:0.6rem_0_0]";

export const screenWorkspaceRecordedClass = "inline-flex items-center gap-[0.25rem] text-[color:var(--ob-color-status-success-text)] text-[0.72rem] whitespace-nowrap";

export const screenWorkspaceTakeoverClass = "sticky top-0 z-[82] grid gap-2 [padding:0.75rem_1rem] border-2 border-status-warning bg-surface shadow-lg text-fg [&_p]:[margin:0]";

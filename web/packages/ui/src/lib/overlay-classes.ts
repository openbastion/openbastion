// The overlay family in Tailwind utilities on the design tokens (ADR-0166, ADR-0167). Each string
// replaces one former .ob-* rule; the shared surface is the old grouped rule of dialog, popover,
// menu and tooltip contents. `[outline:none]` keeps the shorthand: it also resets the colour and
// width a :focus-visible rule would set, as `outline: none` did.
export const overlayClass = "fixed inset-0 z-[1000] bg-overlay forced-colors:bg-[Canvas] forced-colors:opacity-[0.8]";
export const overlaySurfaceClass = "z-[1001] text-fg bg-surface border border-edge rounded-lg [box-shadow:var(--ob-shadow-overlay)] focus:[outline:none] forced-colors:border-[color:CanvasText]";
export const dialogContentClass = `${overlaySurfaceClass} fixed top-[50%] left-[50%] grid gap-3 w-[min(32rem,calc(100vw-2rem))] max-h-[min(85vh,48rem)] overflow-auto p-[1.25rem] [transform:translate(-50%,-50%)] motion-reduce:[scroll-behavior:auto]`;
export const alertDialogContentClass = "w-[min(28rem,calc(100vw-2rem))]";
export const dialogTitleClass = "m-0 text-fg text-[1.05rem] font-[650] leading-[1.35]";
export const dialogDescriptionClass = "m-0 text-fg-secondary text-[0.88rem] leading-[1.5]";
export const menuContentClass = `${overlaySurfaceClass} min-w-[12rem] max-w-[min(22rem,calc(100vw-1rem))] max-h-[min(22rem,var(--radix-dropdown-menu-content-available-height))] overflow-auto p-[0.3rem]`;
export const menuItemClass = "flex items-center min-h-[2.25rem] gap-2 py-[0.4rem] px-[0.65rem] text-fg rounded-sm text-[0.86rem] leading-[1.35] cursor-default [outline:none] select-none data-highlighted:text-fg data-highlighted:bg-surface-muted data-disabled:opacity-[0.5] data-disabled:pointer-events-none forced-colors:data-highlighted:[outline:1px_solid_Highlight]";
export const menuLabelClass = "py-[0.4rem] px-[0.65rem] text-fg-tertiary text-[0.75rem] font-[650]";
export const menuSeparatorClass = "h-px m-[0.3rem] bg-edge";
export const popoverContentClass = `${overlaySurfaceClass} w-[min(20rem,calc(100vw-1rem))] p-[0.9rem] [outline:none]`;
export const tooltipContentClass = `${overlaySurfaceClass} max-w-[min(18rem,calc(100vw-1rem))] py-[0.35rem] px-[0.55rem] rounded-sm text-[0.76rem] leading-[1.35]`;
// Sheet and drawer are a dialog content with these on top: tailwind-merge drops what they replace
// (top and left under inset, the width, the radius), as the old later rules won in the cascade.
// The dialog's centring translate is replaced too: a sheet anchored by inset and still moved by
// (-50%, -50%) sat half off the screen, its top above the viewport. Full height, its rows start at
// the top instead of sharing the height between them.
export const sheetContentClass = "fixed z-[1001] grid content-start gap-3 overflow-auto p-[1.25rem] [transform:none] text-fg bg-surface [box-shadow:var(--ob-shadow-overlay)] focus:[outline:none] motion-reduce:[scroll-behavior:auto] forced-colors:border-[color:CanvasText]";
export const sheetSideClass = {
  right: "inset-[0_0_0_auto] w-[min(28rem,calc(100vw-1.5rem))] max-h-none rounded-none border-l border-l-edge",
  left: "inset-[0_auto_0_0] w-[min(28rem,calc(100vw-1.5rem))] max-h-none rounded-none border-r border-r-edge",
  top: "inset-[0_0_auto] max-h-[80vh] border-b border-b-edge",
  bottom: "inset-[auto_0_0] max-h-[80vh] border-t border-t-edge",
} as const;
export const drawerContentClass = "fixed inset-[auto_0_0] z-[1001] grid gap-3 max-h-[min(85vh,48rem)] overflow-auto p-[1.25rem] [transform:none] text-fg bg-surface border border-edge rounded-[var(--ob-radius-lg)_var(--ob-radius-lg)_0_0] [box-shadow:var(--ob-shadow-overlay)] focus:[outline:none] motion-reduce:[scroll-behavior:auto] forced-colors:border-[color:CanvasText]";

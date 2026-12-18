// The remote screen when it fills the display (ADR-0071), in Tailwind utilities on the design tokens
// (ADR-0167, family 35): `.screen:fullscreen` and `.screen:fullscreen .screen-canvas` of styles.css,
// declaration for declaration, set on the screen's root, which keeps its `screen` class.
//
// Both stay variants of the root, at the weight of the rules they replace: (0,2,0) for the root, so
// it still wins over the root's top margin (0,1,0, family 39); (0,3,0) for the canvas, so it still wins
// over the limits of the frame shown at its own size (0,1,0, family 39; 0,2,0 before it).
//
// Here rather than in @openbastion/screen, which neither application scans for classes: the screen
// imports it as it imports `formActionsClass`.
export const remoteScreenFullscreenClass = [
  "[&:fullscreen]:flex [&:fullscreen]:flex-col [&:fullscreen]:justify-center [&:fullscreen]:w-[100vw] [&:fullscreen]:h-[100vh] [&:fullscreen]:box-border [&:fullscreen]:m-0 [&:fullscreen]:p-[1rem] [&:fullscreen]:[background:var(--ob-color-bg-canvas)]",
  "[&:fullscreen_.screen-canvas]:max-w-full [&:fullscreen_.screen-canvas]:max-h-[calc(100vh-7rem)] [&:fullscreen_.screen-canvas]:mx-auto",
].join(" ");

// The floating controls over the remote screen (ADR-0197 increment 2), in Tailwind utilities on the
// design tokens (ADR-0167, family 37): each string is the `.screen-hud*` rule of styles.css it
// replaces, declaration for declaration, its narrow-screen (760 px) and reduced-motion variants included.
//
// The collapsed state stays the `is-collapsed` class the screen toggles on the controls' root, without
// a rule of its own: the root's variant `[&.is-collapsed]` keeps the weight of `.screen-hud.is-collapsed`
// (0,2,0). The parts it folds away reach it from below, at (0,2,0) for a part and (0,4,0) for the
// buttons, where the rules they replace weighed (0,3,0) and (0,5,0): what they override, the part's
// own display (0,1,0) and the Button's (0,1,0), weighs less either way.
//
// The buttons of a row are reached from the row, as they were: `[&>[data-slot=button]]` keeps the
// weight of `.screen-hud-main > [data-slot="button"]` (0,2,0), which wins over the Button's own size
// (0,1,0). The pin, which stays when the rest folds away, is told apart by `data-hud="pin"`.
//
// Below 760 px the rule asked for the medium radius of the old aliases, which foundation.css never
// defines: the declaration was invalid at computed-value time and the corners were square (family 37
// wrote 0). The owner chose the radius it asked for, 6 px, as for the account filter (family 13,
// 18 December 2026): `rounded-md`, the `--ob-radius-md` token, never the alias, which the Tailwind
// theme would then define on :root.
//
// The recorded mark's dot drops the rule's hard-coded fallback colour: foundation.css defines the
// success token on :root for every theme, so the fallback never applied (and no colour is written
// outside the design tokens, check-app-colors.mjs).
export const remoteScreenHudClass = [
  "sticky z-[20] top-[0.65rem] grid justify-items-center w-fit max-w-[min(100%,76rem)] [margin:0_auto_-4.25rem] p-[0.35rem]",
  "[color:var(--ob-color-text-primary)] [background:color-mix(in_srgb,var(--ob-color-bg-surface)_94%,transparent)] [border:1px_solid_var(--ob-color-border-subtle)] rounded-[999px]",
  "[box-shadow:var(--ob-shadow-overlay)] [backdrop-filter:blur(14px)] [transition:opacity_180ms_ease,transform_180ms_ease] motion-reduce:[transition:none]",
  "[&.is-collapsed]:[margin-bottom:-3.2rem] [&.is-collapsed]:[transform:translateY(-0.2rem)]",
  "[@media(max-width:760px)]:sticky [@media(max-width:760px)]:top-[0.25rem] [@media(max-width:760px)]:max-w-[calc(100vw-1rem)] [@media(max-width:760px)]:rounded-md",
].join(" ");

const hudRowClass = [
  "flex items-center justify-center flex-wrap gap-[0.3rem]",
  "[&>[data-slot=button]]:min-h-[2rem] [&>[data-slot=button]]:[padding:0.3rem_0.55rem] [&>[data-slot=button]]:[font-size:0.76rem] [&>[data-slot=button]]:whitespace-nowrap",
].join(" ");

export const remoteScreenHudMainClass = [
  hudRowClass,
  "[.is-collapsed_&]:justify-center [.is-collapsed_&>[data-slot=button]:not([data-hud=pin])]:hidden",
  "[@media(max-width:760px)]:gap-[0.15rem]",
].join(" ");

export const remoteScreenHudPanelClass = `${hudRowClass} max-w-full [padding:0.35rem_0.2rem_0.1rem]`;

export const remoteScreenHudIdentityClass = [
  "grid gap-[0.05rem] min-w-[5rem] [padding:0_0.45rem] [font-size:0.76rem] [.is-collapsed_&]:hidden [@media(max-width:760px)]:min-w-0",
  "[&_span]:[color:var(--ob-color-text-secondary)] [&_span]:[font-size:0.68rem] [&_span]:[font-variant-numeric:tabular-nums]",
].join(" ");

export const remoteScreenHudRemainingClass = "[color:var(--ob-color-text-secondary)] [font-size:0.68rem] [font-variant-numeric:tabular-nums] [.is-collapsed_&]:hidden";

export const remoteScreenHudRecordedClass = [
  "inline-flex items-center gap-[0.35rem] [padding:0.35rem_0.55rem] [color:var(--ob-color-status-success-text,var(--ob-color-text-primary))]",
  "[background:var(--ob-color-bg-surface-subtle)] [border:1px_solid_var(--ob-color-border-subtle)] rounded-[999px] [font-size:0.72rem] [font-weight:650] whitespace-nowrap",
  "[&>span]:[color:var(--ob-color-status-success)] [&>span]:[font-size:0.62rem]",
].join(" ");

export const remoteScreenHudMetricsClass = [
  "[margin:0.05rem_0_0] [padding:0_0.55rem_0.1rem] [color:var(--ob-color-text-secondary)] [font-size:0.66rem] [font-variant-numeric:tabular-nums] text-center whitespace-nowrap",
  "[.is-collapsed_&]:hidden [@media(max-width:760px)]:max-w-[calc(100vw-2rem)] [@media(max-width:760px)]:overflow-hidden [@media(max-width:760px)]:text-ellipsis",
].join(" ");

// The row of buttons the screen shows without the floating controls (`.screen-toolbar-fallback`).
export const remoteScreenToolbarFallbackClass = "[margin-bottom:0.5rem]";

// The clipboard of the remote screen (ADR-0096), in the live screen and in the replay of a recording,
// in Tailwind utilities on the design tokens (ADR-0167, family 38): `.screen-clipboard` and
// `.screen-clipboard-history` of styles.css, declaration for declaration, on the legacy aliases'
// tokens (`--ob-space-*`, `--ob-color-border-control`); the small radius is `rounded-sm`, the token
// the alias named, so that no class names a variable of the Tailwind theme.
//
// The field, the history's items and their text are reached from the box and the list, as they were:
// variants at the weight of the rules they replace, `[&_textarea]` (0,1,1) over the field's own
// utilities (0,1,0), `[&_li+li]` (0,1,2), `[&_pre]` (0,1,1).
//
// Both keep their names, without a rule: the browser tests of the RDP clipboard select the box and
// the history's items by them (test/integration/screen_rdp_clipboard_browser_test.go and
// screen_rdp_operator_paste_browser_test.go), as they select the draft by `screen-clipboard-draft`.
export const remoteScreenClipboardClass = [
  "screen-clipboard mt-[var(--ob-space-3)] p-[var(--ob-space-3)] [border:1px_solid_var(--ob-color-border-control)] rounded-sm",
  "[&_textarea]:block [&_textarea]:w-full [&_textarea]:mt-[var(--ob-space-1)] [&_textarea]:[font-family:var(--ob-font-family-mono)]",
].join(" ");

export const remoteScreenClipboardHistoryClass = [
  "screen-clipboard-history [list-style:none] [margin:var(--ob-space-2)_0_0] p-0 [&_li+li]:mt-[var(--ob-space-2)]",
  "[&_pre]:max-h-[8rem] [&_pre]:[margin:var(--ob-space-1)_0_0] [&_pre]:overflow-auto [&_pre]:whitespace-pre-wrap [&_pre]:[overflow-wrap:anywhere] [&_pre]:[font-family:var(--ob-font-family-mono)]",
].join(" ");

// The remote screen and its canvas (ADR-0071), in Tailwind utilities on the design tokens (ADR-0167,
// family 39): `.screen`, `.screen-canvas` and its states, `.screen-display-actual` and the canvas's
// focus outline, its forced-colors outline included, declaration for declaration.
//
// The root keeps its `screen` class and the canvas its `screen-canvas` class, without rules of their
// own: the fullscreen variants above reach the canvas through it, the User Portal's screen panel
// reaches the root through `screen`, and the browser tests in Go select `canvas.screen-canvas`.
// `pointer-drawn` stays the state class the screen sets when the frames carry the target's pointer:
// the variant `[&.pointer-drawn]` keeps the weight of `.screen-canvas.pointer-drawn` (0,2,0), and
// `[&[hidden]]` that of `.screen-canvas[hidden]` (0,2,0), each above the canvas's own cursor and display.
//
// The frame shown at its own size is a second string, composed after the first by `cn`, which drops
// the limits it replaces: no rule has to win by its place any more. The fullscreen variant (0,3,0)
// still wins over it, as it won over `.screen-display-actual .screen-canvas-actual` (0,2,0).
//
// The canvas's focus outline and its forced-colors outline are variants at (0,2,0), the weight of
// `.screen-canvas:focus-visible`: above the page's `:focus-visible` (0,1,0) of styles.css.
export const remoteScreenClass = "screen mt-[1rem]";
export const remoteScreenActualClass = "overflow-x-auto";
export const remoteScreenCanvasClass = [
  "screen-canvas block max-w-full max-h-[calc(100vh-10rem)] h-auto object-contain mt-[0.75rem] [background:var(--ob-color-chrome-background)] [border:1px_solid_var(--ob-color-border-control)] rounded-sm cursor-default touch-none",
  "[&.pointer-drawn]:cursor-none [&[hidden]]:hidden",
  "focus-visible:[outline:2px_solid_var(--ob-color-chrome-accent)] focus-visible:[outline-offset:2px] forced-colors:focus-visible:[outline:2px_solid_Highlight]",
].join(" ");
export const remoteScreenCanvasActualClass = "max-w-none max-h-none w-auto h-auto";

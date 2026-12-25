import { cn, skipLinkClass } from "@openbastion/ui";

// The User Portal's own layout, in Tailwind utilities on the design tokens (ADR-0167, family 44).
// Each string is the `.portal-*` rule of the former `src/app/portal.css` it replaces, declaration
// for declaration: same properties, same values, same tokens. A rule that reached a descendant is a
// variant of its container at the weight it needs, as the family 11 note did for a screen's classes.
//
// Where a token differs from Tailwind's own step, the value is written as it was: the weight 600 of
// `font-semibold` is not `--ob-font-weight-semibold` (650), so it is `font-[600]`; `text-md` is
// 0.875rem, so a 1rem title is `text-[1rem]`. `align-items: start`, `align-items: end` and
// `align-content: start` are written as properties: `items-start`, `items-end` and `content-start`
// do not render them (families 8, 9 and 12).
//
// The elements a test or the browser tests select by carry a `data-slot`, not one of these classes
// (ADR-0167, decision 3): `resource-card-foot`, `resume-grid`, `terminal-body`, `terminal-main`.
//
// The navigation chrome is written here too — the skip link, the phone's bar, the one control it
// holds and the trail it carries — so a width change is made in one place. The bar and the drawer
// share one boundary: the bar exists below 761 px, the width at which the shared sidebar stops being
// a drawer (`AppSidebar`, `max-width: 760px`). A guard keeps the pair together
// (`portal-navigation.test.ts`), and keeps `PortalShell` free of any class written in place.

// ---------------------------------------------------------------------------
// Geometry of the validated mockups (docs/ui/proposition-ui-ux, charte 09): 14 px base,
// 25 px page title, 16 px section title, 12 px cards, 8 px controls, 6 px pills, 228 px
// sidebar, 24/28 px content. Scoped to the portal workspace (AppShell className) so the
// Admin UI keeps its own shell; the shared primitives are restyled from the main landmark
// only, at the weight needed to pass their own classes (ADR-0167).
// ---------------------------------------------------------------------------
export const portalWorkspaceClass = [
  "text-[0.875rem]",
  // Content column, 24 px / 28 px (phone: 16 px), on the canvas.
  "[&_[data-slot=app-main]]:pt-[1.5rem] [&_[data-slot=app-main]]:px-[1.75rem] [&_[data-slot=app-main]]:pb-[2rem]",
  "[@media(max-width:760px)]:[&_[data-slot=app-main]]:px-[1rem]",
  // Titles.
  "[&_main_h1]:text-[1.5625rem] [&_main_h1]:font-[700] [&_main_h1]:leading-[1.2] [&_main_h1]:tracking-[-0.015em]",
  "[&_main_h2]:text-[1rem] [&_main_h2]:font-[650]",
  "[&_main_h3]:text-[0.90625rem] [&_main_h3]:font-[650]",
  "[&_main_article_h2]:text-[0.90625rem] [&_main_article_h2]:font-[650]",
  // Notices: 9 px radius, 11/14 px padding, 13 px.
  "[&_main_[data-slot=alert]]:gap-[0.625rem] [&_main_[data-slot=alert]]:py-[0.6875rem] [&_main_[data-slot=alert]]:px-[0.875rem]",
  "[&_main_[data-slot=alert]]:rounded-[0.5625rem] [&_main_[data-slot=alert]]:text-[0.8125rem]",
  // Buttons: 36 px high, 8 px radius, 13.5 px/600.
  "[&_main_[data-slot=button]]:min-h-[2.25rem] [&_main_[data-slot=button]]:py-0 [&_main_[data-slot=button]]:px-[0.9375rem]",
  "[&_main_[data-slot=button]]:gap-[0.4375rem] [&_main_[data-slot=button]]:rounded-[var(--ob-reference-control-radius)]",
  "[&_main_[data-slot=button]]:text-[0.84375rem] [&_main_[data-slot=button]]:font-[600]",
  // Fields: 38 px high, 8 px radius, 13.5 px.
  "[&_main_[data-slot=input]]:min-h-[2.375rem] [&_main_[data-slot=input]]:py-0 [&_main_[data-slot=input]]:px-[0.75rem]",
  "[&_main_[data-slot=input]]:rounded-[var(--ob-reference-control-radius)] [&_main_[data-slot=input]]:text-[0.84375rem] [&_main_[data-slot=input]]:font-[400]",
  "[&_main_select]:min-h-[2.375rem] [&_main_select]:py-0 [&_main_select]:pl-[0.75rem] [&_main_select]:pr-[2rem]",
  "[&_main_select]:rounded-[var(--ob-reference-control-radius)] [&_main_select]:text-[0.84375rem] [&_main_select]:font-[400]",
  "[&_main_textarea]:rounded-[var(--ob-reference-control-radius)] [&_main_textarea]:text-[0.84375rem]",
  // Badges: 22 px pill, 6 px radius, 12 px/600, no frame on the coloured tones.
  "[&_main_[data-slot=badge]]:min-h-[1.375rem] [&_main_[data-slot=badge]]:py-0 [&_main_[data-slot=badge]]:px-[0.5rem]",
  "[&_main_[data-slot=badge]]:gap-[0.375rem] [&_main_[data-slot=badge]]:rounded-[var(--ob-reference-pill-radius)]",
  "[&_main_[data-slot=badge]]:text-[0.75rem] [&_main_[data-slot=badge]]:font-[600]",
  "[&_main_[data-slot=badge][data-tone=info]]:[border:0] [&_main_[data-slot=badge][data-tone=success]]:[border:0]",
  "[&_main_[data-slot=badge][data-tone=warning]]:[border:0] [&_main_[data-slot=badge][data-tone=danger]]:[border:0]",
  // Tables (mockup 03): 11 px/650 header on the muted surface, 13.5 px cells.
  "[&_main_[data-slot=table-container]]:[border:0] [&_main_[data-slot=table-container]]:rounded-[var(--ob-reference-card-radius)]",
  "[&_main_[data-slot=table]]:text-[0.84375rem]",
  "[&_main_[data-slot=table-head]]:h-[2.25rem] [&_main_[data-slot=table-head]]:py-0 [&_main_[data-slot=table-head]]:px-[0.875rem]",
  "[&_main_[data-slot=table-head]]:text-[0.6875rem] [&_main_[data-slot=table-head]]:font-[650]",
  "[&_main_[data-slot=table-cell]]:py-[0.75rem] [&_main_[data-slot=table-cell]]:px-[0.875rem] [&_main_[data-slot=table-cell]]:text-[0.84375rem]",
  "[&_main_[data-slot=table-cell]_code]:text-[0.75rem]",
  "[&_main_[data-slot=table-caption]]:text-[0.78125rem]",
].join(" ");

export const portalSidebarClass = "w-[14.25rem] pt-[1.25rem] px-[0.875rem] pb-[1rem]";

export const portalBrandClass = [
  "gap-[0.6875rem] min-h-0 mt-0 mx-[0.375rem] mb-[1.375rem]",
  "[&>:first-child]:w-[2.125rem] [&>:first-child]:h-[2.125rem] [&>:first-child]:rounded-[0.4375rem]",
  "[&>:first-child]:bg-accent [&>:first-child]:text-on-accent",
  "[&_strong]:text-[1.0625rem] [&_strong]:font-[650] [&_strong]:tracking-[-0.01em] [&_strong]:leading-[1.2]",
  "[&_small]:mt-[0.125rem] [&_small]:text-[0.625rem] [&_small]:[font-weight:600] [&_small]:tracking-[0.12em]",
].join(" ");

export const portalNavigationClass = [
  "[&_[data-slot=app-navigation-group]]:gap-[0.1875rem]",
  "[&_h2]:mt-0 [&_h2]:mr-0 [&_h2]:mb-[0.5rem] [&_h2]:ml-[0.5rem] [&_h2]:text-[0.65625rem] [&_h2]:font-[650] [&_h2]:tracking-[0.1em]",
  "[&_button]:min-h-[2.5rem] [&_button]:py-0 [&_button]:px-[0.625rem] [&_button]:gap-[0.6875rem]",
  "[&_button]:rounded-[0.5rem] [&_button]:text-[0.875rem] [&_button]:font-[500]",
  "[&_button_svg]:w-[1.1875rem] [&_button_svg]:h-[1.1875rem]",
  "[&_button[aria-current=page]]:text-chrome-fg [&_button[aria-current=page]]:font-[600]",
  "[&_button[aria-current=page]]:ps-[calc(0.625rem-2px)]",
  "[&_button[aria-current=page]_svg]:text-chrome-accent",
].join(" ");

// Below 761 px only: there the shared sidebar is a drawer, and this bar holds the one control that
// opens it. Wide screens keep the validated layout, which has no top bar.
export const portalMobileHeaderClass = "[@media(min-width:761px)]:hidden";

export const portalHeaderTrailClass = "flex min-w-0 items-center gap-2 text-sm";

export const portalHeaderTrailBrandClass = "font-semibold";

export const portalHeaderTrailSeparatorClass = "text-fg-tertiary";

export const portalHeaderTrailCurrentClass = "min-w-0 truncate";

export const portalMobileMenuButtonClass = "inline-flex h-10 w-10 items-center justify-center rounded-sm border border-edge bg-surface text-fg [&:hover]:bg-surface-muted";

// The portal places its skip link out of the viewport to the left, and brings it in on focus, under
// the shared link's colours (ADR-0167, family 19; these were the portal's own .skip-link rules).
export const portalSkipLinkClass = cn(skipLinkClass, "absolute left-[-9999px] [&:focus]:left-[var(--ob-space-4,1rem)] [&:focus]:top-[var(--ob-space-4,1rem)] [&:focus]:z-[10]");

// A card of the mockups: 12 px radius, 1 px subtle border, no shadow.
export const portalCardClass = "min-w-0 bg-surface border border-edge rounded-[var(--ob-reference-card-radius)]";

// Hubs drawn directly on the canvas (mockups 02 and 03): title row, controls, cards.
export const portalPageClass = "grid gap-[0.875rem] [align-content:start]";

export const portalTableCardClass = "min-w-0 overflow-hidden rounded-[var(--ob-reference-card-radius)] border border-edge bg-surface";

export const portalTableContainerClass = "[border:0] rounded-[var(--ob-reference-card-radius)]";

export const portalTableActionsClass = "[&_[data-slot=button][data-variant]]:min-h-[1.875rem] [&_[data-slot=button][data-variant]]:px-[0.6875rem] [&_[data-slot=button][data-variant]]:text-[0.78125rem] [&_div]:justify-end";

export const portalSessionsLayoutClass = "grid gap-[1rem] [align-items:start] [@media(min-width:64rem)]:[grid-template-columns:minmax(0,1fr)_28.25rem]";

export const portalSessionsMainClass = "grid gap-[0.75rem] min-w-0";

export const portalTicketPanelClass = [
  "bg-surface border-edge text-fg p-[1.125rem] gap-[0.75rem] rounded-[var(--ob-reference-card-radius)]",
  "[&_[data-testid=ssh-ticket]]:inline-block [&_[data-testid=ssh-ticket]]:py-[0.5625rem] [&_[data-testid=ssh-ticket]]:px-[0.75rem]",
  "[&_[data-testid=ssh-ticket]]:rounded-[0.5rem] [&_[data-testid=ssh-ticket]]:border [&_[data-testid=ssh-ticket]]:border-dashed [&_[data-testid=ssh-ticket]]:border-accent",
  "[&_[data-testid=ssh-ticket]]:bg-accent-subtle [&_[data-testid=ssh-ticket]]:text-accent-ink [&_[data-testid=ssh-ticket]]:text-[0.9375rem]",
  "[&_[data-testid=ssh-ticket]]:font-[600] [&_[data-testid=ssh-ticket]]:tracking-[0.04em]",
].join(" ");

export const portalHomeLayoutClass = "grid gap-[1rem] [align-items:start]";

export const portalHomeClass = "grid gap-[0.625rem] max-w-[40rem] py-[1.25rem] px-[1.375rem]";

export const portalResourcesClass = "grid gap-[0.875rem] py-[1.25rem] px-[1.375rem] [&_code]:[overflow-wrap:anywhere]";

// The label column may shrink below its max-content (`minmax(0, max-content)`) and the value column
// keeps its own content's minimum (`minmax(auto, 1fr)`): the profile's long labels ("Application
// d'authentification") wrap instead of pushing the surface 16 px past the right edge at 375 px, and
// the badges of the value column, which cannot wrap, stay whole. On a wide screen both tracks still
// take their max-content and the free space, so the rendering there does not change.
export const portalIdentityClass = "grid grid-cols-[minmax(0,max-content)_minmax(auto,1fr)] gap-x-4 gap-y-[0.375rem] m-0 text-[0.84375rem] [&_dt]:font-[600] [&_dt]:[color:var(--ob-color-text-label)] [&_dd]:m-0 [&_dd]:[overflow-wrap:anywhere] [&_dd_code]:text-[0.78125rem]";

export const portalSidebarFooterClass = [
  "grid gap-[0.375rem] pt-[0.25rem] px-[0.125rem]",
  "[&>span]:mb-[0.25rem] [&>span]:text-[0.9375rem] [&>span]:text-chrome-muted",
  "[&_label>span]:text-[0.78125rem] [&_label>span]:text-chrome-muted",
  "[&_select]:min-h-[2.25rem] [&_select]:py-0 [&_select]:pl-[0.75rem] [&_select]:pr-[2rem] [&_select]:rounded-[0.375rem]",
  "[&_select]:bg-surface [&_select]:text-fg [&_select]:text-[0.84375rem] [&_select]:font-[500] [&_select]:[border:0]",
].join(" ");

export const portalSidebarSignOutClass = "w-full justify-center min-h-0 py-[0.375rem] px-[0.5rem] text-[0.84375rem] text-chrome-muted [border:0] bg-transparent [&:hover:not(:disabled)]:text-chrome-fg [&:hover:not(:disabled)]:bg-chrome-raised [&:hover:not(:disabled)]:border-transparent";

export const portalThemeClass = "grid gap-[0.25rem]";

export const portalSectionHeadClass = "flex flex-wrap items-center justify-between gap-2";

// A name that opens the object's own address (ADR-0137, ADR-0183): a button, since it navigates in
// the application, drawn in the portal's link ink so it reads as one.
export const portalLinkButtonClass = "justify-self-start p-0 border-0 bg-none text-accent underline cursor-pointer font-inherit text-[length:inherit] font-[weight:inherit] text-left";

// A resource name that opens its own address: the card or table title of the mockups, in the
// body ink rather than the link accent.
export const portalCardTitleButtonClass = "p-0 border-0 bg-none text-fg no-underline cursor-pointer font-inherit text-[length:inherit] font-[weight:inherit] text-left [&:hover]:underline";

export const portalStarButtonClass = "[&[data-slot=button][data-variant]]:min-h-0 [&[data-slot=button][data-variant]]:h-[1.5rem] [&[data-slot=button][data-variant]]:w-[1.5rem] [&[data-slot=button][data-variant]]:p-0 [&[data-slot=button][data-variant]]:[border:0] [&[data-slot=button][data-variant]]:bg-transparent [&[data-slot=button][data-variant]]:text-[1.125rem] [&[data-slot=button][data-variant]]:leading-none [&[data-slot=button][data-variant]]:text-fg-tertiary [&[data-slot=button][data-variant][aria-pressed=true]]:text-warning [&[data-slot=button][data-variant]:hover:not(:disabled)]:bg-transparent";

export const portalSearchClass = "grid gap-[0.3125rem] w-full max-w-[18.75rem] [&>span]:text-[0.8125rem] [&>span]:font-[600] [&>span]:[color:var(--ob-color-text-label)] [&>label]:text-[0.8125rem] [&>label]:font-[600] [&>label]:[color:var(--ob-color-text-label)]";

export const portalProtocolFilterClass = "grid gap-[0.3125rem] w-[7.5rem] [&>span]:text-[0.8125rem] [&>span]:font-[600] [&>span]:[color:var(--ob-color-text-label)]";

export const portalCountClass = "m-0 text-[0.78125rem]";

export const portalSegmentedClass = "inline-flex [align-items:center] gap-0 ml-auto border border-edge rounded-[0.5rem] bg-surface p-[3px]";

export const portalSegmentButtonClass = "[&[data-slot=button][data-variant]]:min-h-[1.75rem] [&[data-slot=button][data-variant]]:px-[0.75rem] [&[data-slot=button][data-variant]]:rounded-[0.375rem] [&[data-slot=button][data-variant]]:text-[0.8125rem] [&[data-slot=button][data-variant]]:font-[600] [&[data-slot=button][data-variant]]:text-fg-secondary [&[data-slot=button][data-variant]]:bg-transparent [&[data-slot=button][data-variant]]:[border:0] [&[data-slot=button][data-variant][aria-pressed=true]]:bg-accent-subtle [&[data-slot=button][data-variant][aria-pressed=true]]:text-accent";

export const portalActionsClass = "flex flex-wrap items-center gap-2";

export const portalConfirmClass = "grid gap-[0.5rem] max-w-[22rem] [&_p]:m-0 [&_p]:text-[0.84375rem]";

export const portalRequestsClass = "grid gap-6";

export const portalFormClass = "grid gap-4 max-w-[36rem]";

export const portalFieldClass = "grid gap-[0.3125rem] [&_p]:m-0 [&>label]:text-[0.8125rem] [&>label]:font-[600] [&>label]:[color:var(--ob-color-text-label)]";

export const portalFieldErrorClass = "text-danger-strong font-[600]";

export const portalRequestListClass = "list-none p-0 m-0 grid gap-4";

export const portalRequestClass = "[&_h3]:m-0 [&_p]:[margin:var(--ob-space-1)_0] [&_p]:[overflow-wrap:anywhere]";

export const portalRequestTitleClass = "m-0 text-[1rem]";

export const portalTimelineClass = "[margin:var(--ob-space-2)_0_0] pl-6 [&_[aria-current=step]]:font-[600]";

export const portalLanguageClass = "grid gap-[0.25rem]";

export const portalResourceControlsClass = "flex flex-wrap [align-items:end] gap-[0.625rem]";

export const portalFavoriteFilterClass = "inline-flex items-center gap-[0.5rem] min-h-[2.375rem] text-[0.84375rem] [color:var(--ob-color-text-primary)] [&_input]:w-[1rem] [&_input]:h-[1rem]";

export const portalResourceGridClass = "grid [grid-template-columns:repeat(auto-fit,minmax(min(100%,22rem),1fr))] gap-[0.875rem]";

export const portalResourceCardClass = [
  "grid [align-content:start] gap-[0.625rem] min-w-0 py-[0.875rem] px-[1rem] bg-surface border border-edge rounded-[var(--ob-reference-card-radius)]",
  "[&_h2]:m-0 [&_h2]:text-[0.90625rem] [&_h2]:font-[650] [&_h2]:leading-[1.2] [&_code]:[overflow-wrap:anywhere]",
  "[&>code]:text-fg-secondary [&>code]:[background:none] [&>code]:p-0 [&>code]:text-[0.75rem]",
].join(" ");

export const portalResourceCardHeadClass = "flex [align-items:center] justify-between gap-[0.625rem]";

export const portalResourceCardFootClass = [
  "flex flex-wrap items-center justify-between gap-[0.375rem] [&_p]:m-0",
  // The protocol tag of the mockup: mono 11.5 px, 21 px high, 5 px radius.
  "[&_[data-slot=badge][data-tone=neutral]]:min-h-[1.3125rem] [&_[data-slot=badge][data-tone=neutral]]:rounded-[0.3125rem]",
  "[&_[data-slot=badge][data-tone=neutral]]:px-[0.4375rem] [&_[data-slot=badge][data-tone=neutral]]:font-mono",
  "[&_[data-slot=badge][data-tone=neutral]]:text-[0.71875rem] [&_[data-slot=badge][data-tone=neutral]]:font-[500] [&_[data-slot=badge][data-tone=neutral]]:[color:var(--ob-color-text-label)]",
  // One action per card, small (30 px), pushed to the right.
  "[&_[data-slot=button][data-variant]]:ml-auto [&_[data-slot=button][data-variant]]:min-h-[1.875rem] [&_[data-slot=button][data-variant]]:px-[0.6875rem] [&_[data-slot=button][data-variant]]:text-[0.78125rem]",
].join(" ");

export const portalResumeGridClass = "grid [grid-template-columns:repeat(auto-fill,minmax(min(100%,18rem),1fr))] gap-[0.875rem]";

export const portalResumeCardClass = [
  "grid [align-content:space-between] gap-[0.375rem] min-w-0 py-[0.875rem] px-[1rem] bg-surface border border-edge rounded-[var(--ob-reference-card-radius)]",
  "[&_h3]:m-0 [&_p]:m-0",
].join(" ");

export const portalResumeCardBodyClass = "grid gap-[0.375rem]";

export const portalPendingClass = "items-center justify-between flex-wrap [&_h3]:m-0 [&_h3]:text-[0.95rem]";

export const portalHomeFavoritesClass = "m-0 pl-[1.25rem] [&_button]:text-accent [&_button]:underline";

export const portalResumeActionClass = "grid gap-2 min-w-0";

export const portalTerminalClass = "grid gap-3 min-w-0 [&_h1]:m-0 [&_p]:m-0";

export const portalSftpClass = "grid gap-3 min-w-0 [&_h1]:m-0 [&_p]:m-0";

export const portalSftpToolbarClass = "flex flex-wrap items-center justify-between gap-2";

export const portalSftpPathClass = "flex flex-wrap [align-items:baseline] gap-2 min-w-0 [overflow-wrap:anywhere] [&_code]:text-fg-secondary";

export const portalTerminalBodyClass = "grid gap-4 [align-items:start] min-w-0 [@media(min-width:64rem)]:[&:has(>aside)]:[grid-template-columns:minmax(0,1fr)_minmax(18rem,26rem)]";

export const portalTerminalMainClass = "grid gap-3 min-w-0";

export const portalTerminalToolbarClass = "flex flex-wrap [align-items:end] gap-2 [&_label]:grid [&_label]:gap-1 [&_label]:[min-width:min(100%,18rem)]";

export const portalTerminalStatusClass = "[overflow-wrap:anywhere] text-fg-secondary";

// The panes of one tab (ADR-0201): alone, two side by side, or two rows of two. On a narrow screen
// they follow one another. The grid has the height one terminal had, shared by its rows.
export const portalTerminalPanesClass = [
  "grid gap-3 min-w-0 [grid-template-columns:minmax(0,1fr)]",
  "[@media(min-width:64rem)]:h-[min(68vh,52rem)] [@media(min-width:64rem)]:min-h-[20rem] [@media(min-width:64rem)]:[grid-auto-rows:minmax(0,1fr)]",
  "[@media(min-width:64rem)]:[&:not([data-panes='1'])]:[grid-template-columns:repeat(2,minmax(0,1fr))]",
].join(" ");

// The pane that has the keyboard is outlined; its header says so in words too.
export const portalTerminalPaneClass = [
  "flex flex-col gap-2 min-w-0 min-h-0",
  "[&[data-focused=true]>[role=region]]:[outline:2px_solid_var(--ob-color-focus)] [&[data-focused=true]>[role=region]]:[outline-offset:-1px]",
].join(" ");

export const portalTerminalPaneHeadClass = "flex flex-wrap items-center gap-2 [&>span]:text-fg-secondary";

export const portalTerminalHostClass = "min-w-0 flex-[1_1_auto] h-[min(60vh,32rem)] min-h-[12rem] [@media(min-width:64rem)]:h-0 [@media(min-width:64rem)]:min-h-0 overflow-hidden p-2 border border-edge rounded-md bg-[#101820]";

// The element the terminal keeps for itself, moved from page to page inside a host.
export const portalTerminalScreenClass = "h-full min-w-0 [&_.xterm]:h-full [&_.xterm-viewport]:overscroll-contain [&_.xterm-viewport]:overflow-hidden! [&_.xterm-viewport]:bg-transparent!";

export const portalTerminalBarClass = "flex flex-wrap items-center gap-2 min-w-0 [&_[role=tablist]]:flex-wrap [&_[role=tablist]]:max-w-full";

export const portalTerminalPickerClass = "grid gap-2 min-w-0 p-3 border border-edge rounded-md bg-surface-subtle [&_ul]:grid [&_ul]:gap-2 [&_ul]:m-0 [&_ul]:p-0 [&_ul]:list-none [&_code]:[overflow-wrap:anywhere] [&_p]:m-0";

export const portalTerminalsOpenClass = "flex flex-wrap items-center justify-between gap-2 mb-3 py-2 px-3 border border-edge rounded-md bg-surface-subtle";

export const portalSnippetsClass = [
  "grid gap-3 min-w-0 p-4 border border-edge rounded-md bg-surface-subtle",
  "[&_h2]:m-0 [&_h3]:m-0 [&_p]:m-0 [&_h2]:text-[1.05rem]",
].join(" ");

export const portalSnippetsHeadClass = "flex flex-wrap [align-items:start] justify-between gap-2";

export const portalSnippetListClass = "grid gap-3 list-none m-0 p-0";

export const portalSnippetCardClass = "grid gap-2 min-w-0 p-3 border border-edge rounded-md [&_h3]:text-[0.95rem] [&_h3]:[overflow-wrap:anywhere]";

export const portalSnippetPreviewClass = [
  "min-w-0 m-0 p-2 [overflow-wrap:anywhere] whitespace-pre-wrap rounded-sm bg-surface-muted",
  "[&_code]:[white-space:inherit] [&_code]:[overflow-wrap:anywhere]",
].join(" ");

export const portalSnippetFormClass = [
  "grid gap-3 max-w-[42rem] pt-3 border-t border-t-edge",
  "[&_textarea]:w-full [&_textarea]:min-h-[5rem] [&_textarea]:p-2 [&_textarea]:text-fg [&_textarea]:bg-surface",
  "[&_textarea]:border [&_textarea]:border-edge-control [&_textarea]:rounded-sm [&_textarea]:inherit-font [&_textarea]:resize-y",
].join(" ");

export const portalSnippetNoticeClass = "text-success font-[600]";

export const portalShadowNoticeClass = "grid gap-2 [&_p]:m-0";

export const portalShadowActionsClass = "flex flex-wrap gap-2";

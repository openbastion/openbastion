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

export const portalHomeLayoutClass = "grid gap-4 [align-items:start]";

export const portalHomeClass = "grid gap-4 max-w-[48rem] py-5 px-6";

export const portalResourcesClass = "grid gap-4 py-5 px-6 [&_code]:[overflow-wrap:anywhere]";

export const portalIdentityClass = "grid grid-cols-[max-content_1fr] gap-x-4 gap-y-2 m-0 [&_dt]:font-[600] [&_dd]:m-0 [&_dd]:[overflow-wrap:anywhere]";

export const portalSidebarFooterClass = "grid gap-2 [&_label>span]:text-chrome-muted [&_[data-variant=ghost]]:text-chrome-muted";

export const portalThemeClass = "grid gap-1";

export const portalSectionHeadClass = "flex flex-wrap items-center justify-between gap-2";

export const portalSearchClass = "grid gap-1 max-w-[28rem]";

export const portalActionsClass = "flex flex-wrap items-center gap-2";

export const portalConfirmClass = "grid gap-2 max-w-[22rem] [&_p]:m-0";

export const portalRequestsClass = "grid gap-6";

export const portalFormClass = "grid gap-4 max-w-[36rem]";

export const portalFieldClass = "grid gap-1 [&_p]:m-0";

export const portalFieldErrorClass = "text-danger-strong font-[600]";

export const portalRequestListClass = "list-none p-0 m-0 grid gap-4";

export const portalRequestClass = "[&_h3]:m-0 [&_p]:[margin:var(--ob-space-1)_0] [&_p]:[overflow-wrap:anywhere]";

export const portalRequestTitleClass = "m-0 text-[1.05rem]";

export const portalTimelineClass = "[margin:var(--ob-space-2)_0_0] pl-6 [&_[aria-current=step]]:font-[600]";

export const portalLanguageClass = "grid gap-1 [&_span]:text-[0.78rem]";

export const portalResourceControlsClass = "flex flex-wrap [align-items:end] gap-3";

export const portalFavoriteFilterClass = "inline-flex items-center gap-2 min-h-[2.5rem]";

export const portalResourceGridClass = "grid [grid-template-columns:repeat(auto-fit,minmax(min(100%,17rem),1fr))] gap-3";

export const portalResourceCardClass = [
  "grid [align-content:start] gap-3 min-w-0 p-4 border border-edge rounded-md",
  "[&_h2]:m-0 [&_h2]:text-[1rem] [&_code]:[overflow-wrap:anywhere]",
  "[&>code]:text-fg-secondary [&>code]:[background:none] [&>code]:p-0 [&>code]:text-[0.8125rem]",
].join(" ");

export const portalResourceCardHeadClass = "flex [align-items:start] justify-between gap-2";

export const portalResourceCardFootClass = "flex flex-wrap items-center justify-between gap-2 [&_p]:m-0";

export const portalResumeGridClass = "grid [grid-template-columns:repeat(auto-fill,minmax(min(100%,17rem),1fr))] gap-3";

export const portalResumeCardClass = [
  "grid [align-content:space-between] gap-3 min-w-0 p-4 border border-edge rounded-md",
  "[&_h3]:m-0 [&_p]:m-0",
].join(" ");

export const portalResumeCardBodyClass = "grid gap-1";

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

export const portalTerminalHostClass = [
  "min-w-0 h-[min(68vh,52rem)] min-h-[20rem] overflow-hidden p-2 border border-edge rounded-md bg-[#101820]",
  "[&_.xterm]:h-full [&_.xterm-viewport]:overscroll-contain",
].join(" ");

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

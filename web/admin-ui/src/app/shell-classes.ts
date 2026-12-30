// The operator shell, in Tailwind utilities on the design tokens (ADR-0166, ADR-0167, family 14).
// Each string is what styles.css computed for the element across its passes (sections 05, 08, 12 and
// 15), not the rules as written: later passes replaced most of the first one.
//
// The palette's trigger. Its last passes (12, 15) reset the padding, the width and the minimum width
// the narrow-viewport rules of sections 05 and 08 set: only `justify-content` (760 px), the hidden
// label and key (760 px) and `flex` (420 px) of those rules ever applied. Its hover is written
// `[&:hover]` (0,2,0), as `.command-trigger:hover` was: the page keeps `button:hover` (0,1,1, foundation.css),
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

// The header's square buttons (notifications, help, mobile navigation; family 15). Their hover is
// written `[&:hover]` (0,2,0), as `.icon-button:hover` was, so that the page's `button:hover`
// (0,1,1) does not win. The hover keeps the secondary text colour: `.app-header .icon-button`
// (0,2,0), later in styles.css, set it back over `.icon-button:hover`, and these buttons only live
// in the header.
const iconButtonBaseClass = [
  "items-center justify-center gap-[0.45rem] min-h-[2.5rem] py-[0.4rem] px-[0.7rem]",
  "text-fg-secondary bg-surface border border-edge rounded-sm",
  "[&:hover]:bg-surface-muted [&:hover]:border-edge-control",
].join(" ");

export const iconButtonClass = `inline-flex ${iconButtonBaseClass}`;

// The mobile navigation toggle: hidden until 760 px; at 420 px, a fixed 2.5 rem square.
export const mobileMenuToggleClass = [
  `hidden [@media(max-width:760px)]:inline-flex ${iconButtonBaseClass}`,
  "[@media(max-width:420px)]:[flex:0_0_2.5rem] [@media(max-width:420px)]:w-[2.5rem] [@media(max-width:420px)]:min-w-[2.5rem]",
  "[@media(max-width:420px)]:min-h-[2.5rem] [@media(max-width:420px)]:px-[0.25rem]",
].join(" ");

// The environment's mark (the sidebar's workspace card and menu, the header's badge): a green dot
// with a soft halo. In the badge it is smaller and loses the halo.
export const environmentMarkClass = "w-[0.5rem] h-[0.5rem] [flex:0_0_auto] rounded-[50%] bg-success [box-shadow:0_0_0_0.2rem_color-mix(in_srgb,var(--ob-color-status-success)_18%,transparent)]";
export const environmentBadgeMarkClass = "w-[0.42rem] h-[0.42rem] [flex:0_0_auto] rounded-[50%] bg-success [box-shadow:none]";

// The environment's badge in the header, hidden under 760 px.
export const environmentBadgeClass = [
  "inline-flex items-center gap-[0.55rem] min-h-[1.65rem] py-[0.2rem] px-[0.7rem] text-accent-ink bg-accent-subtle rounded-[0.35rem]",
  "text-[0.72rem] font-[650] whitespace-nowrap [@media(max-width:760px)]:hidden",
].join(" ");

// The notifications menu and its panel (an empty state until notifications exist).
export const notificationsMenuClass = "relative";
export const notificationsPanelClass = [
  "absolute z-[50] top-[calc(100%+0.65rem)] right-0 grid gap-[0.85rem] w-[min(23rem,calc(100vw-2rem))] p-[1rem]",
  "text-fg bg-surface border border-edge rounded-[0.75rem] [box-shadow:var(--ob-shadow-overlay)]",
].join(" ");
export const notificationsHeadingClass = [
  "flex items-center justify-between gap-[0.75rem] pb-[0.75rem]",
  "[border-width:0_0_1px] [border-style:none_none_solid] [border-color:currentcolor_currentcolor_var(--ob-color-border-subtle)]",
  "[&_strong]:text-[0.9rem] [&_span]:text-fg-tertiary [&_span]:text-[0.72rem]",
].join(" ");
export const notificationsEmptyClass = [
  "grid justify-items-center gap-[0.45rem] py-[1rem] px-[0.35rem] text-center text-fg-tertiary",
  "[&_svg]:text-fg-secondary [&_strong]:text-fg [&_strong]:text-[0.82rem] [&_p]:max-w-[19rem] [&_p]:text-[0.74rem] [&_p]:leading-[1.5]",
].join(" ");

// The workspace selector of the sidebar (family 17). The card had two passes (sections 12 and 15):
// the second made it a flex row and reset its margin and padding; the first kept its background,
// border and corners. The card's hover is the page's `button:hover` (0,1,1, foundation.css), as before: nothing
// here sets one. A collapsed sidebar hides the selector and, in its own rule, the card.
export const workspaceSelectorClass =
  "relative grid gap-[0.45rem] mt-0 mx-0 mb-[1.25rem] [@media(max-width:760px)]:mb-[1rem] [.sidebar-collapsed_&]:hidden";
export const workspaceLabelClass = "px-[0.15rem] text-chrome-muted text-[0.58rem] font-[700] tracking-[0.1em]";
export const workspaceCardClass = [
  "flex items-center gap-[0.65rem] w-full min-h-[3.45rem] m-0 py-[0.55rem] px-[0.65rem] text-chrome-fg text-start cursor-pointer",
  "bg-chrome-raised border border-chrome-edge rounded-[0.6rem] [.sidebar-collapsed_&]:hidden",
].join(" ");
export const workspaceCopyClass =
  "grid gap-[0.15rem] min-w-0 flex-1 [&_strong]:text-chrome-fg [&_strong]:text-[0.82rem] [&_small]:text-chrome-muted [&_small]:text-[0.66rem]";
export const workspaceChevronClass = "flex-none text-chrome-muted";
export const workspaceMenuClass = [
  "absolute z-[30] inset-x-0 top-[calc(100%+0.35rem)] grid gap-[0.55rem] p-[0.7rem]",
  "text-chrome-fg bg-chrome-raised border border-chrome-edge rounded-[var(--ob-login-control-radius)] [box-shadow:var(--ob-shadow-overlay)]",
  "[&_p]:m-0 [&_p]:text-chrome-muted [&_p]:text-[0.66rem] [&_p]:leading-[1.45]",
].join(" ");
export const workspaceMenuCaptionClass = "text-chrome-muted text-[0.58rem] font-[700] tracking-[0.08em]";
export const workspaceMenuCurrentClass =
  "flex items-center gap-[0.55rem] text-[0.76rem] font-[650] [&>svg]:ms-auto [&>svg]:text-chrome-accent";

// The operator menu's content (family 17): the trigger's avatar, identity and chevron, then the
// panel's summary, sections and items. The trigger lives in the sidebar only, so its sidebar pass
// (chrome colours) is the computed one; a collapsed sidebar keeps only the avatar.
export const operatorAvatarClass =
  "grid place-items-center w-[2.15rem] h-[2.15rem] rounded-[999px] text-[0.7rem] font-[700] tracking-[0.02em] text-chrome-fg bg-chrome-raised border border-chrome-edge";
export const operatorIdentityClass = [
  "grid gap-[0.12rem] min-w-0 [.sidebar-collapsed_&]:hidden",
  "[&_strong]:max-w-[11rem] [&_strong]:overflow-hidden [&_strong]:text-[0.8rem] [&_strong]:text-ellipsis [&_strong]:whitespace-nowrap",
  "[&_small]:text-chrome-muted [&_small]:text-[0.7rem]",
].join(" ");
export const operatorChevronClass = "flex-none text-chrome-muted [.sidebar-collapsed_&]:hidden";
export const userMenuSummaryClass = [
  "grid gap-[0.2rem] pt-[0.55rem] px-[0.65rem] pb-[0.7rem] [border-bottom:1px_solid_var(--ob-color-border-subtle)]",
  "[&_strong]:text-fg [&_strong]:text-[0.85rem] [&_span]:text-fg-tertiary [&_span]:text-[0.72rem] [&_span]:[overflow-wrap:anywhere]",
].join(" ");
// The section widens the language switcher, by its attribute, at the weight of the rules it replaces
// (0,2,0 and 0,2,1).
export const userMenuSectionClass = [
  "grid gap-[0.45rem] py-[0.5rem] px-[0.65rem]",
  "[&>span]:text-fg-tertiary [&>span]:text-[0.7rem] [&>span]:font-[700] [&>span]:tracking-[0.06em] [&>span]:uppercase",
  "[&_[data-language-switcher]]:w-full [&_[data-language-switcher]_select]:w-full",
].join(" ");
// Items: `border: 0` is written as such (Tailwind's `border-0` would set a solid style). The
// sign-out item draws a top border instead and drops the corners; its border is written side by
// side, so that no two utilities of the same weight set the same property.
const userMenuItemBaseClass = [
  "flex items-center gap-[0.6rem] w-full min-h-[2.4rem] pb-[0.45rem] px-[0.65rem]",
  "text-fg-secondary bg-transparent text-left text-[0.8rem] [&:hover]:text-fg [&:hover]:bg-surface-muted",
].join(" ");
export const userMenuItemClass = `${userMenuItemBaseClass} pt-[0.45rem] [border:0] rounded-[0.4rem]`;
export const userMenuSignoutClass =
  `${userMenuItemBaseClass} mt-[0.2rem] pt-[0.65rem] [border-inline:0] [border-bottom:0] [border-top:1px_solid_var(--ob-color-border-subtle)] [border-radius:0]`;

// A screen's render error, inside the shell (ADR-0137 §5; section 09 of styles.css, ADR-0167, family 30).
export const routeErrorClass = [
  "max-w-[32rem] [margin:3rem_auto] p-[1.5rem] text-center text-fg bg-surface border border-danger rounded-[0.75rem]",
  "[&_p]:text-fg-secondary",
].join(" ");

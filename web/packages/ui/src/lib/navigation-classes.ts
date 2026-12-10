// Navigation and disclosure primitives in Tailwind utilities on the design tokens (ADR-0166,
// ADR-0167, family 5). Each string is the rule of primitives.css it replaces, declaration for
// declaration. Three conversions keep the computed style unchanged:
// - `border: 0` resets width, style and colour; `border-0` would leave the style `solid`, so a
//   lone `border: 0` is `[border:0]`. Followed by one side (`border: 0; border-bottom: …`), it is
//   written as three non-competing properties: Tailwind sorts arbitrary properties by class name,
//   and `[border-bottom:…]` would come out before `[border:0]`.
// - `:hover` is `[&:hover]:`, not `hover:`, which Tailwind wraps in `@media (hover: hover)`.
// - `font: inherit` is `inherit-font` with size, weight and line height inherited (or set) beside it.
// - `@media (max-width: 48rem)` is `[@media(max-width:48rem)]:`, the bound included; `max-md:` would
//   be `(width < 48rem)`. Written whole in each string: Tailwind finds a class by scanning this source,
//   and a variant joined by interpolation (`${narrow}flex-wrap`) is never seen whole, so never built.
const focusRing = "focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px]";
const inheritFont = "inherit-font font-[weight:inherit] leading-[inherit]";

export const accordionClass = "grid w-full";
export const accordionItemClass = "border-b border-b-edge";
export const accordionHeaderClass = "m-0";
export const accordionTriggerClass = `flex items-center justify-between w-full min-h-[2.75rem] py-[0.65rem] px-0 text-fg bg-transparent [border:0] text-left ${inheritFont} text-[length:inherit] cursor-pointer ${focusRing}`;
export const accordionContentClass = "overflow-hidden p-[0_0_0.8rem] text-fg-secondary text-[0.88rem]";

export const collapsibleClass = "min-w-0";
export const collapsibleContentClass = "overflow-hidden";

export const breadcrumbListClass = "flex items-center flex-wrap gap-[0.5rem] m-0 p-0 list-none text-fg-tertiary text-[0.82rem]";
export const breadcrumbLinkClass = "text-fg-secondary no-underline [&:hover]:text-fg [&:hover]:underline";
export const breadcrumbPageClass = "text-fg font-[600]";
export const breadcrumbSeparatorClass = "text-fg-tertiary";

export const tabsClass = "min-w-0";
export const tabsListClass = "flex items-center gap-[0.2rem] min-w-0 border-b border-b-edge";
export const tabsTriggerClass = `min-h-[2.5rem] py-[0.55rem] px-[0.8rem] text-fg-secondary bg-transparent [border-width:0_0_2px] [border-style:none_none_solid] [border-color:currentcolor_currentcolor_transparent] ${inheritFont} text-[0.86rem] cursor-pointer data-[state=active]:text-fg data-[state=active]:border-b-accent data-[state=active]:font-[650] ${focusRing} forced-colors:data-[state=active]:[outline:1px_solid_Highlight]`;
export const tabsContentClass = "pt-[0.9rem] [outline:none]";

export const menubarClass = `flex items-center gap-[0.2rem] [@media(max-width:48rem)]:flex-wrap`;
// The menubar and navigation menu triggers shared one rule.
export const menuTriggerClass = `inline-flex items-center min-h-[2.25rem] py-[0.45rem] px-[0.65rem] text-fg-secondary bg-transparent [border:0] rounded-sm ${inheritFont} text-[0.86rem] cursor-pointer data-[state=open]:text-fg data-[state=open]:bg-surface-muted [&:hover]:text-fg [&:hover]:bg-surface-muted ${focusRing}`;
export const navigationMenuListClass = `flex items-center gap-[0.25rem] m-0 p-0 list-none [@media(max-width:48rem)]:flex-wrap`;
export const navigationMenuContentClass = "absolute top-[100%] left-0 w-max min-w-[12rem] p-[0.75rem] text-fg bg-surface border border-edge rounded-md [box-shadow:var(--ob-shadow-overlay)]";
export const navigationMenuLinkClass = "block py-[0.55rem] px-[0.7rem] text-fg-secondary rounded-sm no-underline [&:hover]:text-fg [&:hover]:bg-surface-muted focus-visible:text-fg focus-visible:bg-surface-muted";
// Its Radix viewport is reached by a rule of primitives.css (a descendant, by attribute).
export const navigationMenuViewportClass = "relative [perspective:1200px]";

export const sidebarClass = `flex flex-col min-w-0 w-[16rem] h-full text-fg bg-canvas [border-right:1px_solid_var(--ob-color-border-subtle)] data-[side=right]:[border-right:0] data-[side=right]:[border-left:1px_solid_var(--ob-color-border-subtle)] data-collapsed:w-[4rem] [@media(max-width:48rem)]:w-[min(18rem,85vw)]`;
export const sidebarEdgeClass = "flex items-center gap-[0.5rem] p-[0.85rem]";
export const sidebarContentClass = "flex-1 min-h-0 overflow-auto py-[0.4rem] px-[0.55rem]";
export const sidebarGroupClass = "grid gap-[0.35rem] m-[0_0_1rem]";
// Hidden in a collapsed sidebar by a rule of primitives.css (a descendant, by attribute).
export const sidebarGroupLabelClass = "m-0 py-[0.35rem] px-[0.5rem] text-fg-tertiary text-[0.7rem] font-[700] tracking-[0.06em] uppercase";
export const sidebarMenuClass = "grid gap-[0.15rem] m-0 p-0 list-none";
export const sidebarMenuButtonClass = `flex items-center w-full min-h-[2.4rem] gap-[0.65rem] py-[0.45rem] px-[0.6rem] text-fg-secondary bg-transparent [border:0] rounded-sm ${inheritFont} text-[0.86rem] text-left no-underline cursor-pointer [&:hover]:text-fg [&:hover]:bg-surface-muted data-active:text-fg data-active:bg-surface-muted data-active:font-[650] ${focusRing} forced-colors:data-active:[outline:1px_solid_Highlight]`;

export const paginationContentClass = "flex items-center gap-[0.25rem] m-0 p-0 list-none";
export const paginationLinkClass = `inline-flex items-center justify-center min-w-[2.25rem] min-h-[2.25rem] p-[0.4rem] text-fg-secondary bg-transparent [border:1px_solid_transparent] rounded-sm ${inheritFont} text-[length:inherit] cursor-pointer [&:hover]:text-fg [&:hover]:bg-surface-muted data-active:text-fg data-active:bg-surface-muted data-active:border-edge-control data-active:font-[650] ${focusRing} forced-colors:data-active:[outline:1px_solid_Highlight]`;
export const paginationEllipsisClass = "inline-flex items-center justify-center min-w-[2rem] text-fg-tertiary";

export const commandClass = "grid min-w-0 gap-[0.5rem]";
export const commandInputClass = `w-full min-h-[2.5rem] py-[0.55rem] px-[0.75rem] text-fg bg-surface border border-edge-control rounded-sm ${inheritFont} text-[length:inherit]`;
export const commandListClass = "grid max-h-[min(20rem,60vh)] overflow-auto gap-[0.15rem]";
export const commandGroupClass = "grid gap-[0.15rem]";
export const commandItemClass = `flex items-center min-h-[2.25rem] py-[0.45rem] px-[0.65rem] text-fg bg-transparent [border:0] rounded-sm ${inheritFont} text-[0.86rem] text-left cursor-pointer [&:hover]:bg-surface-muted focus-visible:bg-surface-muted ${focusRing}`;
export const commandEmptyClass = "p-[0.8rem] text-fg-tertiary text-[0.84rem]";
export const commandSeparatorClass = "w-full m-[0.3rem_0] [border-width:1px_0_0] [border-style:solid_none_none] [border-color:var(--ob-color-border-subtle)_currentcolor_currentcolor]";

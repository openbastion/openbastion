import { type ReactNode } from "react";
import { cn } from "../lib/cn";

export type AppHeaderProps = {
  breadcrumbs?: ReactNode;
  // The command/search trigger. The header only places it: opening a palette is an interaction
  // the application owns (ADR-0137 §8, incrément 4).
  search?: ReactNode;
  // Contents of the trailing action cluster (environment badge, notifications, help, mobile
  // navigation toggle), in the order the application chooses.
  actions?: ReactNode;
  children?: ReactNode;
  inert?: boolean;
  className?: string;
};

// The header's classes are what styles.css computed for it across its passes (sections 03, 08, 12 and
// 15; ADR-0167, family 15), not the rules as written. The last pass made it a grid: the flex
// properties of the first ones no longer lay anything out, and only `justify-content`, `color` and
// the 760 px columns and gap of the earlier passes survived. Its narrower rules (760 px padding,
// 420 px gap and padding) sat before that last pass, which replaced them: they never applied.
// A `nav` placed in the header (AppBreadcrumbs, a navigation landmark) keeps the descendant rules
// it had, at their specificity (0,1,1), `.app-header nav`.
const headerClass = [
  "sticky top-0 z-[20] grid grid-cols-[minmax(10rem,1fr)_minmax(14rem,19.5rem)_auto] items-center justify-between",
  "gap-[clamp(0.75rem,2vw,1.75rem)] min-h-[4rem] py-[0.65rem] px-[clamp(1.25rem,2.25vw,2rem)] text-fg bg-surface",
  "[border-width:0_0_1px] [border-style:none_none_solid] [border-color:currentcolor_currentcolor_var(--ob-color-border-subtle)]",
  "[@media(max-width:760px)]:grid-cols-[minmax(0,1fr)_auto] [@media(max-width:760px)]:gap-[0.65rem]",
  "[&_:focus-visible]:[outline-color:var(--ob-color-focus)]",
  "[&_nav]:flex [&_nav]:gap-[0.25rem] [&_nav]:flex-1 [&_nav]:min-w-0 [&_nav]:overflow-x-auto [&_nav]:[scrollbar-width:none] [&_nav::-webkit-scrollbar]:hidden",
  "[@media(max-width:760px)]:[&_nav]:order-3 [@media(max-width:760px)]:[&_nav]:basis-full [@media(max-width:760px)]:[&_nav]:flex-wrap",
  "[@media(max-width:760px)]:[&_nav]:overflow-visible [@media(max-width:760px)]:[&_nav]:pb-[0.1rem]",
].join(" ");

// The trailing cluster. `[justify-self:end]`, as `justify-self-end` computes `flex-end`. `flex: 1` (420 px) lays nothing out on a grid item, but it is what was
// computed; its 760 px and 420 px gaps sat before the last pass, which reset the gap.
const headerActionsClass = [
  "flex items-center justify-end gap-[0.55rem] min-w-0 [justify-self:end]",
  "[@media(max-width:760px)]:[grid-column:2] [@media(max-width:760px)]:[grid-row:1] [@media(max-width:420px)]:flex-1",
].join(" ");

export function AppHeader({ breadcrumbs, search, actions, children, inert = false, className }: AppHeaderProps) {
  return (
    <header className={cn(headerClass, className)} inert={inert}>
      {breadcrumbs}
      {search}
      {actions ? <div data-slot="app-header-actions" className={headerActionsClass}>{actions}</div> : null}
      {children}
    </header>
  );
}

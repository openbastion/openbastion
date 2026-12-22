import { type ReactNode } from "react";
import { cn } from "../lib/cn";
import { AppBrandMark } from "./AppBrandMark";

function Chevron({ direction }: { direction: "left" | "right" }) {
  return (
    <svg
      viewBox="0 0 24 24"
      width="16"
      height="16"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      {direction === "left" ? <path d="m15 18-6-6 6-6" /> : <path d="m9 18 6-6-6-6" />}
    </svg>
  );
}

export type AppSidebarBrandProps = {
  name: string;
  tagline?: string;
  mark?: ReactNode;
  collapsed?: boolean;
  expandLabel: string;
  collapseLabel: string;
  onToggleCollapse?: () => void;
  controlsId?: string;
  expandIcon?: ReactNode;
  collapseIcon?: ReactNode;
  className?: string;
};

// The brand block's classes (ADR-0167, family 16), as styles.css computed them (sections 03 and 12).
// The mark is its first child: in the sidebar it is the dark chrome tile, 2 rem wide. Collapsed, the
// block centres the mark, hides the name, and the control leaves the row for the corner below it
// (`.sidebar-collapsed .sidebar-brand .sidebar-collapse-toggle`, 0,3,0, at every width).
const sidebarBrandClass = [
  "flex items-center gap-[0.65rem] min-h-[2.65rem] mt-0 mx-[0.1rem] mb-[1rem]",
  "[&>:first-child]:w-[2rem] [&>:first-child]:h-[2rem] [&>:first-child]:[flex:0_0_auto] [&>:first-child]:text-chrome-fg [&>:first-child]:bg-chrome-raised",
  "[.sidebar-collapsed_&]:justify-center [.sidebar-collapsed_&]:mx-0",
].join(" ");
const sidebarBrandCopyClass = [
  "grid gap-[0.1rem] min-w-0 [.sidebar-collapsed_&]:hidden",
  "[&_strong]:text-chrome-fg [&_strong]:text-[0.94rem] [&_strong]:tracking-[-0.02em]",
  "[&_small]:text-chrome-muted [&_small]:text-[0.56rem] [&_small]:font-[700] [&_small]:tracking-[0.12em]",
].join(" ");
// Hidden on a phone while the navigation is open, unless the sidebar is also collapsed: the
// collapsed rule, more specific, showed it there; its own 760 px hiding never applied.
const sidebarCollapseToggleClass = [
  "w-[2.5rem] min-h-[2.5rem] p-0 text-chrome-muted bg-transparent border border-transparent rounded-sm [margin-inline-start:auto] [flex:0_0_auto]",
  "[&:hover]:text-chrome-fg [&:hover]:bg-chrome-raised [&:hover]:border-transparent",
  "[.sidebar-collapsed_&]:inline-flex [.sidebar-collapsed_&]:absolute [.sidebar-collapsed_&]:top-[3.5rem] [.sidebar-collapsed_&]:right-[0.55rem]",
  "[.sidebar-collapsed_&]:w-[1.8rem] [.sidebar-collapsed_&]:min-h-[1.8rem]",
  "[@media(max-width:760px)]:[.mobile-navigation-open:not(.sidebar-collapsed)_&]:hidden",
].join(" ");

// The top of the sidebar: the mark, the product name and its tagline, and the control that
// collapses the navigation. Collapsing is a presentation choice the application persists; the
// shell only announces it (aria-expanded) and reports the click.
export function AppSidebarBrand({
  name,
  tagline,
  mark,
  collapsed = false,
  expandLabel,
  collapseLabel,
  onToggleCollapse,
  controlsId,
  expandIcon,
  collapseIcon,
  className,
}: AppSidebarBrandProps) {
  return (
    <div className={cn(sidebarBrandClass, className)}>
      {mark ?? <AppBrandMark />}
      <span className={sidebarBrandCopyClass}>
        <strong>{name}</strong>
        {tagline ? <small>{tagline}</small> : null}
      </span>
      {onToggleCollapse ? (
        <button
          type="button"
          data-slot="sidebar-collapse-toggle"
          className={sidebarCollapseToggleClass}
          aria-label={collapsed ? expandLabel : collapseLabel}
          aria-controls={controlsId}
          aria-expanded={!collapsed}
          onClick={onToggleCollapse}
        >
          {collapsed ? (expandIcon ?? <Chevron direction="right" />) : (collapseIcon ?? <Chevron direction="left" />)}
        </button>
      ) : null}
    </div>
  );
}

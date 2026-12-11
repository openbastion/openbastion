import { type ReactNode, type Ref } from "react";
import { cn } from "../lib/cn";
import { AppContent } from "./AppContent";
import { navigationBackdropClass } from "./AppMobileNavigation";

export type AppShellProps = {
  sidebar: ReactNode;
  header?: ReactNode;
  // A notice every screen must see, kept outside the screen (see AppContent).
  banner?: ReactNode;
  footer?: ReactNode;
  children: ReactNode;
  collapsed?: boolean;
  mobileOpen?: boolean;
  onMobileClose?: () => void;
  // The "skip to content" link, in the application's language.
  skipLink?: ReactNode;
  mainId?: string;
  // The focusable main landmark, for an application that moves the focus there after a navigation.
  mainRef?: Ref<HTMLElement>;
  // Replaces the default backdrop when the application mounts its own modal behaviour
  // (AppMobileNavigation renders the backdrop itself, and must stay mounted while closed).
  mobileBehavior?: ReactNode;
  className?: string;
};

// The workspace grid (ADR-0167, family 18). Its two states stay as classes, `sidebar-collapsed` and
// `mobile-navigation-open`: the sidebar, the navigation and the menus read them as ancestor variants.
// The collapsed columns follow the prop, the element's own state. On a phone the grid is a block: the
// sidebar is a drawer over the content. Reduced motion stops the animation (motion-reduce: a media
// variant, after the base utilities).
export const workspaceClass =
  "grid grid-cols-[14.5rem_minmax(0,1fr)] grid-rows-[auto_auto] min-h-[100vh] [transition:grid-template-columns_180ms_var(--ease)] motion-reduce:[transition:none] [@media(max-width:760px)]:block";
export const workspaceCollapsedClass = "grid-cols-[4.5rem_minmax(0,1fr)]";

// The "skip to content" link (ADR-0167, family 19), which the application renders (skipLink): above the
// viewport until it takes the focus. Under forced colours the browser forces the outline's colour, so the
// accent needs no forced-colours counterpart.
export const skipLinkClass = [
  "fixed z-[100] top-[0.5rem] left-[0.5rem] py-[0.65rem] px-[0.9rem] text-chrome-fg bg-chrome rounded-sm [transform:translateY(-160%)]",
  "[&:focus]:[transform:translateY(0)] [&:focus-visible]:outline-chrome-accent",
].join(" ");

// The workspace grid: the sidebar landmark, the scrolling content column and the footer. It
// renders structure only — no router, no translation, no application state (ADR-0137 §8). The
// application owns every interaction and passes the slots already wired.
export function AppShell({
  sidebar,
  header,
  banner,
  footer,
  children,
  collapsed = false,
  mobileOpen = false,
  onMobileClose,
  skipLink,
  mainId = "main-content",
  mainRef,
  mobileBehavior,
  className,
}: AppShellProps) {
  return (
    <>
      {skipLink}
      <div
        data-slot="app-workspace"
        className={cn(
          workspaceClass,
          collapsed && workspaceCollapsedClass,
          collapsed && "sidebar-collapsed",
          mobileOpen && "mobile-navigation-open",
          className,
        )}
      >
        {mobileBehavior ?? (mobileOpen ? (
          <button
            type="button"
            data-slot="navigation-backdrop"
            className={navigationBackdropClass}
            aria-hidden="true"
            tabIndex={-1}
            onClick={onMobileClose}
          />
        ) : null)}
        {sidebar}
        <AppContent ref={mainRef} header={header} banner={banner} id={mainId} inert={mobileOpen}>
          {children}
        </AppContent>
        {footer}
      </div>
    </>
  );
}

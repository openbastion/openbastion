import { forwardRef, type ReactNode } from "react";
import { Sidebar } from "../components/Sidebar";
import { cn } from "../lib/cn";

export type AppSidebarProps = {
  id?: string;
  label?: string;
  collapsed?: boolean;
  // On a narrow viewport the sidebar is a modal dialog; the shell owns the backdrop and the
  // focus trap (incrément 4), the sidebar only exposes the right roles.
  mobileOpen?: boolean;
  // The brand block (AppSidebarBrand) and the workspace/context selector (incrément 4).
  brand?: ReactNode;
  context?: ReactNode;
  // The navigation itself (AppNavigation).
  children: ReactNode;
  footer?: ReactNode;
  userMenu?: ReactNode;
  className?: string;
};

// The frame of the shell's sidebar (ADR-0167, family 18), over the Sidebar primitive's classes:
// tailwind-merge drops the primitive's width, height, colours and border for these, as the later
// rules of styles.css used to win over them; the primitive's own phone width goes with its plain
// width (cn, ADR-0167 decision 4).
// - Wide: fixed to the left of the viewport, the grid's first column, 14.5rem, 4.5rem collapsed.
// - Phone (760px and below): a drawer under the 4rem header, hidden off-screen until the workspace
//   carries `mobile-navigation-open`. Collapsed, it keeps 4.5rem: the collapsed width (data-collapsed,
//   0,2,0) outweighs the phone's (0,1,0), as `.app-workspace.sidebar-collapsed > .app-sidebar` did.
// - The collapsed width follows data-collapsed, which the shell sets from the same state as the
//   workspace's `sidebar-collapsed`. The drawer slides only without reduced motion,
//   and reduced motion sets none at every width, as the rule it replaces did.
// - Its focus outlines take the chrome's accent: `[&_:focus-visible]:` (0,2,0), the weight of the rule of
//   styles.css it replaces (`[data-app-sidebar] :focus-visible`, ADR-0167, family 44), above the page's
//   `:focus-visible` (0,1,0).
export const appSidebarClass = [
  "[grid-column:1] [grid-row:1] fixed top-0 bottom-0 left-0 z-[2] w-[14.5rem] h-auto min-h-0 overflow-x-hidden overflow-y-auto",
  "pt-[1.1rem] px-[1rem] pb-[0.85rem] [:root[data-density=compact]_&]:py-[0.65rem]",
  "text-chrome-muted bg-chrome [border-right:1px_solid_var(--ob-color-chrome-border)]",
  "forced-colors:[border-top-color:CanvasText] forced-colors:[border-bottom-color:CanvasText] forced-colors:[border-left-color:CanvasText]",
  "data-collapsed:w-[4.5rem]",
  "[@media(max-width:760px)]:top-[4rem] [@media(max-width:760px)]:z-[41] [@media(max-width:760px)]:max-h-[calc(100vh-4rem)] [@media(max-width:760px)]:w-[min(19rem,calc(100vw-3rem))]",
  "[@media(max-width:760px)]:[box-shadow:var(--shadow)] [@media(max-width:760px)]:invisible [@media(max-width:760px)]:[transform:translateX(-105%)]",
  "[@media(max-width:760px)]:[.mobile-navigation-open_&]:visible [@media(max-width:760px)]:[.mobile-navigation-open_&]:[transform:translateX(0)]",
  // `visibility` waits only on the way out. While opening, the drawer must be visible in the frame it
  // renders: AppMobileNavigation moves the focus onto its first control in an effect, and the browser
  // refuses a focus on a `visibility: hidden` element — measured, the focus stayed on the page and only
  // landed once the transition had ended.
  "[@media(max-width:760px)_and_(prefers-reduced-motion:no-preference)]:[transition:transform_180ms_var(--ease),visibility_0s_linear_180ms]",
  "[@media(max-width:760px)_and_(prefers-reduced-motion:no-preference)]:[.mobile-navigation-open_&]:[transition:transform_180ms_var(--ease),visibility_0s] motion-reduce:[transition:none]",
  "[&_:focus-visible]:[outline-color:var(--ob-color-chrome-accent)]",
].join(" ");

// The sidebar landmark, built on the Sidebar primitive. Slots only: the brand, the context
// selector, the navigation, the console state and the user menu are supplied by the caller.
export const AppSidebar = forwardRef<HTMLElement, AppSidebarProps>(function AppSidebar(
  {
    id = "admin-navigation",
    label = "Navigation principale",
    collapsed = false,
    mobileOpen = false,
    brand,
    context,
    children,
    footer,
    userMenu,
    className,
  },
  ref,
) {
  return (
    <Sidebar
      ref={ref}
      id={id}
      label={label}
      collapsed={collapsed}
      role={mobileOpen ? "dialog" : undefined}
      aria-modal={mobileOpen ? "true" : undefined}
      data-app-sidebar=""
      className={cn(appSidebarClass, className)}
    >
      {brand}
      {context}
      {children}
      {footer}
      {userMenu}
    </Sidebar>
  );
});
AppSidebar.displayName = "AppSidebar";

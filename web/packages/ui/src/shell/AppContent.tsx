import { forwardRef, type ReactNode } from "react";
import { cn } from "../lib/cn";

export type AppContentProps = {
  header?: ReactNode;
  // A notice every screen must see (for example capabilities that could not be read). Kept
  // outside the screen so a page cannot hide it.
  banner?: ReactNode;
  children: ReactNode;
  id?: string;
  inert?: boolean;
  className?: string;
};

// The content column, in the grid's second column, and the main landmark that grows in it (ADR-0167,
// family 18). On a phone the main landmark's padding narrows.
export const appContentClass = "[grid-column:2] [grid-row:1] flex flex-col min-w-0 min-h-0 bg-canvas";
export const appMainClass =
  "flex-[1_0_auto] w-full max-w-none min-w-0 m-0 pt-[1.75rem] px-[clamp(1.25rem,2.8vw,2.6rem)] pb-[3.5rem] bg-canvas [@media(max-width:760px)]:pt-[1.25rem] [@media(max-width:760px)]:px-[1rem] [@media(max-width:760px)]:pb-[3rem]";

// The scrolling column of the shell: the header, then the single main landmark every screen
// renders into. The main element is focusable programmatically (-1) so navigation can move the
// focus there without adding a tab stop.
export const AppContent = forwardRef<HTMLElement, AppContentProps>(function AppContent(
  { header, banner, children, id = "main-content", inert = false, className },
  ref,
) {
  return (
    <div data-slot="app-content" className={cn(appContentClass, className)}>
      {header}
      <main ref={ref} id={id} data-slot="app-main" className={appMainClass} tabIndex={-1} inert={inert}>
        {banner}
        {children}
      </main>
    </div>
  );
});
AppContent.displayName = "AppContent";

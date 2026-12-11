import { ReactNode, RefObject, useEffect, useRef } from "react";
import { useAppDismissable } from "../hooks/use-app-dismissable";

export interface AppUserMenuProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Content of the trigger (avatar, identity, chevron…): provided, translated, by the application. */
  trigger: ReactNode;
  /** Accessible name of the panel. */
  label: string;
  /** Panel content: identity summary, sections, items. The application owns the actions. */
  children: ReactNode;
  id?: string;
  triggerRef?: RefObject<HTMLButtonElement | null>;
  /** False while another surface took the focus (a dialog opened from the menu): no focus return. */
  restoreFocus?: boolean;
}

// Tailwind utilities on the design tokens (ADR-0166, ADR-0167, family 17). Each string is what
// styles.css computed across its two passes (section 12, then the sidebar pass of section 15) and
// the collapsed sidebar, not the rules as written. The hover and the open state are written
// `[&:hover]` and `aria-expanded:` (0,2,0), as the rules they replace: styles.css keeps
// `button:hover` (0,1,1), which must not win.
export const userMenuClass =
  "relative mt-[0.75rem] pt-[0.65rem] [border-width:1px_0_0] [border-style:solid_none_none] [border-color:var(--ob-color-chrome-border)_currentcolor_currentcolor]";

export const userMenuTriggerClass = [
  "flex items-center justify-start gap-[0.65rem] w-full min-h-[2.55rem] py-[0.35rem] px-[0.25rem]",
  "text-chrome-fg bg-transparent border border-transparent rounded-[var(--ob-login-control-radius)] text-left",
  "[&:hover]:bg-chrome-raised [&:hover]:border-chrome-edge aria-expanded:bg-chrome-raised aria-expanded:border-chrome-edge",
  "[.sidebar-collapsed_&]:justify-center",
].join(" ");

// Above the trigger, as wide as the sidebar. A collapsed sidebar is too narrow: from 761 px the
// panel leaves it, fixed beside the rail; below, the sidebar is a full drawer and keeps the panel.
export const userMenuPanelClass = [
  "absolute z-[50] top-auto right-0 bottom-[calc(100%+0.6rem)] left-0 grid gap-[0.35rem] box-border w-auto max-w-none max-h-[min(80vh,34rem)] p-[0.6rem]",
  "overflow-auto overscroll-contain bg-surface border border-edge rounded-[0.75rem] [box-shadow:var(--ob-shadow-overlay)]",
  "[@media(min-width:761px)]:[.sidebar-collapsed_&]:fixed [@media(min-width:761px)]:[.sidebar-collapsed_&]:right-auto",
  "[@media(min-width:761px)]:[.sidebar-collapsed_&]:bottom-[0.75rem] [@media(min-width:761px)]:[.sidebar-collapsed_&]:left-[calc(4.5rem+0.5rem)]",
  "[@media(min-width:761px)]:[.sidebar-collapsed_&]:w-[min(18rem,calc(100vw-6rem))] [@media(min-width:761px)]:[.sidebar-collapsed_&]:max-w-[calc(100vw-6rem)]",
].join(" ");

/**
 * A disclosure menu anchored on a trigger: Escape and an outside press close it, and the focus returns
 * to the trigger. It knows no action, label or role; the application renders them as children.
 */
export function AppUserMenu({ open, onOpenChange, trigger, label, children, id = "operator-menu", triggerRef, restoreFocus = true }: AppUserMenuProps) {
  const container = useRef<HTMLDivElement>(null);
  const ownTrigger = useRef<HTMLButtonElement>(null);
  const button = triggerRef ?? ownTrigger;
  const wasOpen = useRef(false);

  useAppDismissable({ open, onClose: () => onOpenChange(false), containerRef: container });

  useEffect(() => {
    if (wasOpen.current && !open && restoreFocus) button.current?.focus();
    wasOpen.current = open;
  }, [open, restoreFocus, button]);

  return (
    <div className={userMenuClass} data-slot="app-user-menu" ref={container}>
      <button
        ref={button}
        type="button"
        className={userMenuTriggerClass}
        data-slot="app-user-menu-trigger"
        aria-haspopup="true"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => onOpenChange(!open)}
      >
        {trigger}
      </button>
      {open ? (
        <div className={userMenuPanelClass} data-slot="app-user-menu-panel" id={id} aria-label={label}>
          {children}
        </div>
      ) : null}
    </div>
  );
}

import { RefObject, useEffect, useRef } from "react";

export interface AppMobileNavigationProps {
  open: boolean;
  onClose: () => void;
  /** The navigation container that behaves as a modal dialog while open. */
  containerRef: RefObject<HTMLElement | null>;
  /** The control that opened it: receives the focus back when it closes. */
  returnFocusRef: RefObject<HTMLElement | null>;
  /** Controls excluded from the focus cycle (e.g. the desktop collapse toggle). */
  excludeSelector?: string;
  className?: string;
}

// The backdrop of the phone navigation (ADR-0167, family 19): it exists only on a phone, where the
// sidebar is a drawer under the header. Its hover keeps the overlay over the native button's hover
// (an attribute-weight variant, as the rule it replaces).
export const navigationBackdropClass = [
  "[@media(max-width:760px)]:fixed [@media(max-width:760px)]:z-[40] [@media(max-width:760px)]:[inset:4rem_0_0]",
  "[@media(max-width:760px)]:w-full [@media(max-width:760px)]:h-[calc(100vh-4rem)] [@media(max-width:760px)]:p-0",
  "[@media(max-width:760px)]:bg-overlay [@media(max-width:760px)]:[border:0] [@media(max-width:760px)]:[border-radius:0]",
  "[@media(max-width:760px)]:[&:hover]:bg-overlay",
].join(" ");

const focusableSelector =
  'button:not([disabled]), a[href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

/**
 * The modal behaviour of an off-canvas navigation: focus moves in on open, Tab cycles inside the
 * container, Escape and the backdrop close, and the focus returns to the opening control. Renders the
 * backdrop only; the application keeps its own container markup (`role="dialog"` while open).
 */
export function AppMobileNavigation({ open, onClose, containerRef, returnFocusRef, excludeSelector, className = navigationBackdropClass }: AppMobileNavigationProps) {
  const wasOpen = useRef(false);
  const latestClose = useRef(onClose);
  latestClose.current = onClose;

  useEffect(() => {
    if (wasOpen.current && !open) returnFocusRef.current?.focus();
    wasOpen.current = open;
  }, [open, returnFocusRef]);

  useEffect(() => {
    if (!open) return;
    const container = containerRef.current;
    const focusable = () => Array.from(container?.querySelectorAll<HTMLElement>(focusableSelector) ?? [])
      .filter((item) => !excludeSelector || !item.matches(excludeSelector));
    focusable()[0]?.focus();
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        latestClose.current();
        return;
      }
      if (event.key !== "Tab") return;
      const items = focusable();
      if (items.length === 0) {
        event.preventDefault();
        return;
      }
      const first = items[0];
      const last = items[items.length - 1];
      const outside = !container?.contains(document.activeElement);
      if (event.shiftKey && (document.activeElement === first || outside)) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && (document.activeElement === last || outside)) {
        event.preventDefault();
        first.focus();
      }
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [open, containerRef, excludeSelector]);

  if (!open) return null;
  return <button type="button" data-slot="navigation-backdrop" className={className} aria-hidden="true" tabIndex={-1} onClick={onClose} />;
}

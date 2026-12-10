import { forwardRef, useState, type ButtonHTMLAttributes } from "react";
import { cn } from "../lib/cn";
import { Button } from "./Button";

// Tailwind utilities on the design tokens (ADR-0166), after those of Button (they win).
export const toggleClass = "inline-flex items-center justify-center min-w-[2.25rem] min-h-[2.25rem] py-[0.45rem] px-[0.65rem] text-fg-secondary bg-transparent border border-transparent rounded-sm inherit-font text-[length:inherit] font-[weight:inherit] leading-[inherit] cursor-pointer data-[state=on]:text-fg data-[state=on]:bg-surface-muted data-[state=on]:border-edge-control disabled:opacity-[0.5] disabled:cursor-not-allowed forced-colors:border-[color:CanvasText]";

export type ToggleProps = ButtonHTMLAttributes<HTMLButtonElement> & { pressed?: boolean; defaultPressed?: boolean; onPressedChange?: (pressed: boolean) => void };
export const Toggle = forwardRef<HTMLButtonElement, ToggleProps>(function Toggle({ pressed, defaultPressed = false, onPressedChange, className, onClick, ...props }, ref) {
  const [internalPressed, setInternalPressed] = useState(defaultPressed);
  const active = pressed ?? internalPressed;
  return <Button {...props} ref={ref} type={props.type ?? "button"} aria-pressed={active} data-state={active ? "on" : "off"} className={cn(toggleClass, className)} onClick={(event) => { onClick?.(event); if (event.defaultPrevented || props.disabled) return; const next = !active; if (pressed === undefined) setInternalPressed(next); onPressedChange?.(next); }} />;
});
Toggle.displayName = "Toggle";

import { forwardRef, type HTMLAttributes } from "react";
import { cn } from "../lib/cn";

export type ScrollAreaProps = HTMLAttributes<HTMLDivElement> & { label: string; axis?: "vertical" | "horizontal" | "both" };

// Tailwind utilities on the design tokens (ADR-0166, ADR-0167): data-slot="scroll-area" and
// data-axis. Tailwind writes the overflow shorthand before its longhands, as the old rules did.
const base = "max-w-full max-h-full overflow-auto overscroll-contain [scrollbar-color:var(--ob-color-border-control)_transparent] [scrollbar-width:thin] focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px] forced-colors:border-[color:CanvasText]";
const axes = {
  horizontal: "overflow-x-auto overflow-y-hidden",
  vertical: "overflow-x-hidden overflow-y-auto",
  both: "overflow-auto",
} as const;

export const ScrollArea = forwardRef<HTMLDivElement, ScrollAreaProps>(function ScrollArea({ label, axis = "vertical", className, ...props }, ref) {
  return <div {...props} ref={ref} role="region" aria-label={label} tabIndex={0} data-slot="scroll-area" data-axis={axis} className={cn(base, axes[axis], className)} />;
});
ScrollArea.displayName = "ScrollArea";

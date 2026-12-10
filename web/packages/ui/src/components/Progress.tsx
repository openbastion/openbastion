import { forwardRef, type ProgressHTMLAttributes } from "react";
import { cn } from "../lib/cn";

export type ProgressProps = ProgressHTMLAttributes<HTMLProgressElement> & { label: string };

// Tailwind utilities on the design tokens (ADR-0166, ADR-0167): data-slot="progress".
const base = "block w-full h-[0.65rem] overflow-hidden [accent-color:var(--ob-color-accent)] rounded-[999px]";

export const Progress = forwardRef<HTMLProgressElement, ProgressProps>(function Progress({ className, max = 100, label, ...props }, ref) {
  return <progress {...props} ref={ref} max={max} aria-label={label} data-slot="progress" className={cn(base, className)} />;
});
Progress.displayName = "Progress";

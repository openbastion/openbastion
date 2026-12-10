import { forwardRef, type SelectHTMLAttributes } from "react";
import { cn } from "../lib/cn";

export type SelectProps = SelectHTMLAttributes<HTMLSelectElement>;
// Tailwind utilities on the design tokens (ADR-0166).
const base = "aria-invalid:border-danger [&[aria-invalid=true]:focus-visible]:[outline-color:var(--ob-color-status-danger)] block w-full min-w-0 min-h-[2.5rem] pt-[0.5rem] pr-[2rem] pb-[0.5rem] pl-[0.7rem] text-fg bg-surface border border-edge-control rounded-sm inherit-font text-[length:inherit] font-[weight:inherit] leading-[inherit] focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px] disabled:opacity-[0.55] disabled:cursor-not-allowed forced-colors:border-[color:CanvasText]";
export const Select = forwardRef<HTMLSelectElement, SelectProps>(function Select({ className, ...props }, ref) {
  return <select {...props} ref={ref} data-slot="select" className={cn(base, className)} />;
});
Select.displayName = "Select";

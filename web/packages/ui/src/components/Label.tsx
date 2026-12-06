import { forwardRef, type LabelHTMLAttributes } from "react";
import { cn } from "../lib/cn";

export type LabelProps = LabelHTMLAttributes<HTMLLabelElement>;
// Tailwind utilities on the design tokens (ADR-0166).
const base = "inline-block text-fg-secondary text-[0.84rem] font-[600]";
export const Label = forwardRef<HTMLLabelElement, LabelProps>(function Label({ className, ...props }, ref) {
  return <label {...props} ref={ref} data-slot="label" className={cn(base, className)} />;
});
Label.displayName = "Label";

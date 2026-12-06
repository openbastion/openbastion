import { forwardRef, type InputHTMLAttributes } from "react";
import { cn } from "../lib/cn";

// Tailwind utilities on the design tokens (ADR-0166).
const base = "focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px] [accent-color:var(--ob-color-accent)] w-[1rem] h-[1rem]";

export type CheckboxProps = Omit<InputHTMLAttributes<HTMLInputElement>, "type">;
export const Checkbox = forwardRef<HTMLInputElement, CheckboxProps>(function Checkbox({ className, ...props }, ref) {
  return <input {...props} ref={ref} type="checkbox" data-slot="checkbox" className={cn(base, className)} />;
});
Checkbox.displayName = "Checkbox";

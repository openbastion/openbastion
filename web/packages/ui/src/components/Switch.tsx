import { forwardRef, type InputHTMLAttributes } from "react";
import { cn } from "../lib/cn";
import { Input } from "./Input";

// Tailwind utilities on the design tokens (ADR-0166), after those of Input: of two that set the
// same property, this component's win, as its rules followed .ob-input in the cascade.
const own = "focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px] [accent-color:var(--ob-color-accent)] w-[2.5rem] h-[1.35rem]";

export type SwitchProps = Omit<InputHTMLAttributes<HTMLInputElement>, "type">;
export const Switch = forwardRef<HTMLInputElement, SwitchProps>(function Switch({ className, role = "switch", ...props }, ref) {
  return <Input {...props} ref={ref} type="checkbox" role={role} className={cn(own, className)} />;
});
Switch.displayName = "Switch";

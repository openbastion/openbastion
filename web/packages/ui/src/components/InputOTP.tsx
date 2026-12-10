import { forwardRef, type InputHTMLAttributes } from "react";
import { cn } from "../lib/cn";
import { Input } from "./Input";

// Tailwind utilities on the design tokens (ADR-0166), after those of Input: of two that set the
// same property, this component's win, as its rules followed .ob-input in the cascade.
const own = "focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px] disabled:opacity-[0.55] disabled:cursor-not-allowed w-[min(100%,_20rem)] min-h-[2.75rem] py-[0.5rem] px-[0.75rem] text-fg bg-surface border border-edge-control rounded-sm inherit-font font-[weight:inherit] leading-[inherit] text-[1.2rem] tabular-nums tracking-[0.45em] text-center forced-colors:border-[color:CanvasText]";

export type InputOTPProps = Omit<InputHTMLAttributes<HTMLInputElement>, "type" | "maxLength"> & {
  length?: number;
};
export const InputOTP = forwardRef<HTMLInputElement, InputOTPProps>(function InputOTP({ length = 6, inputMode = "numeric", autoComplete = "one-time-code", pattern = "[0-9]*", className, ...props }, ref) {
  const boundedLength = Number.isInteger(length) && length > 0 && length <= 32 ? length : 6;
  return <Input {...props} ref={ref} type="text" inputMode={inputMode} autoComplete={autoComplete} pattern={pattern} maxLength={boundedLength} className={cn(own, className)} />;
});
InputOTP.displayName = "InputOTP";

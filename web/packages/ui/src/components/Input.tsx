import { forwardRef, type InputHTMLAttributes } from "react";
import { cn } from "../lib/cn";

export type InputProps = InputHTMLAttributes<HTMLInputElement>;
// Tailwind utilities on the design tokens (ADR-0166).
const base = "block w-full min-w-0 py-[0.55rem] px-[0.7rem] text-fg bg-surface border border-edge-control rounded-sm inherit-font text-[length:inherit] font-[weight:inherit] leading-[inherit] min-h-[2.5rem] focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px] disabled:opacity-[0.55] disabled:cursor-not-allowed forced-colors:[border-color:CanvasText] aria-invalid:border-danger [&[aria-invalid=true]:focus-visible]:[outline-color:var(--ob-color-status-danger)]";
export const Input = forwardRef<HTMLInputElement, InputProps>(function Input({ className, ...props }, ref) {
  return <input {...props} ref={ref} data-slot="input" className={cn(base, className)} />;
});
Input.displayName = "Input";

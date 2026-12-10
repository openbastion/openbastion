import { forwardRef, type TextareaHTMLAttributes } from "react";
import { cn } from "../lib/cn";

// Tailwind utilities on the design tokens (ADR-0166).
const base = "block w-full min-w-0 py-[0.55rem] px-[0.7rem] text-fg bg-surface border border-edge-control rounded-sm inherit-font text-[length:inherit] font-[weight:inherit] leading-[inherit] min-h-[6rem] resize-y focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px] disabled:opacity-[0.55] disabled:cursor-not-allowed forced-colors:border-[color:CanvasText] aria-invalid:border-danger [&[aria-invalid=true]:focus-visible]:[outline-color:var(--ob-color-status-danger)]";

export type TextareaProps = TextareaHTMLAttributes<HTMLTextAreaElement>;
export const Textarea = forwardRef<HTMLTextAreaElement, TextareaProps>(function Textarea({ className, ...props }, ref) {
  return <textarea {...props} ref={ref} data-slot="textarea" className={cn(base, className)} />;
});
Textarea.displayName = "Textarea";

import { forwardRef, type ButtonHTMLAttributes } from "react";
import { cn } from "../lib/cn";

export type ButtonVariant = "primary" | "secondary" | "danger" | "ghost" | "icon";
export type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & { variant?: ButtonVariant };

// Tailwind utilities on the design tokens (ADR-0166). The page reaches a button through
// data-slot="button" and data-variant, never through a style class.
const base = "inline-flex items-center justify-center gap-[0.45rem] min-h-[2.5rem] py-[0.45rem] px-[0.85rem] text-fg bg-surface border border-edge-control rounded-sm inherit-font text-[0.88rem] font-[550] leading-[1.25] no-underline cursor-pointer [transition:background-color_var(--ob-motion-duration-fast)_var(--ob-motion-ease-standard),_border-color_var(--ob-motion-duration-fast)_var(--ob-motion-ease-standard),_color_var(--ob-motion-duration-fast)_var(--ob-motion-ease-standard)] [&:hover:not(:disabled)]:text-fg [&:hover:not(:disabled)]:bg-surface-muted [&:hover:not(:disabled)]:border-edge-control [&:active:not(:disabled)]:[transform:scale(0.98)] focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px] disabled:opacity-[0.5] disabled:cursor-not-allowed motion-reduce:[transition:none] motion-reduce:[&:active:not(:disabled)]:[transform:none] forced-colors:focus-visible:outline-[color:Highlight]";
const variants: Record<ButtonVariant, string> = {
  primary: "text-on-accent bg-accent border-accent [&:hover:not(:disabled)]:text-on-accent [&:hover:not(:disabled)]:bg-accent-strong [&:hover:not(:disabled)]:border-accent-strong",
  secondary: "",
  danger: "text-action-danger bg-surface border-action-danger [&:hover:not(:disabled)]:text-danger [&:hover:not(:disabled)]:bg-danger-subtle [&:hover:not(:disabled)]:border-danger",
  ghost: "text-fg-secondary bg-transparent border-transparent [&:hover:not(:disabled)]:text-fg [&:hover:not(:disabled)]:bg-surface-muted [&:hover:not(:disabled)]:border-transparent",
  icon: "w-[2.5rem] min-w-[2.5rem] p-0",
};

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(function Button(
  { variant = "secondary", type = "button", className, ...props }, ref,
) {
  return <button {...props} ref={ref} type={type} data-slot="button" data-variant={variant} className={cn(base, variants[variant], className)} />;
});
Button.displayName = "Button";

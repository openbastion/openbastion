import type { HTMLAttributes } from "react";
import { cn } from "../lib/cn";

export type BadgeTone = "neutral" | "info" | "success" | "warning" | "danger";
export type BadgeProps = HTMLAttributes<HTMLSpanElement> & { tone?: BadgeTone };

// Tailwind utilities on the design tokens (ADR-0166, ADR-0167). The page reaches a badge through
// data-slot="badge" and data-tone, never through a style class.
const base = "inline-flex items-center gap-[0.3rem] min-h-[1.5rem] py-[0.14rem] px-[0.5rem] text-fg-secondary bg-surface-subtle border border-edge rounded-[999px] text-[0.74rem] font-[600] leading-[1.25] whitespace-nowrap tabular-nums forced-colors:border-[color:CanvasText]";
const tones: Record<BadgeTone, string> = {
  neutral: "",
  info: "text-accent bg-accent-subtle border-accent",
  success: "text-success bg-success-subtle border-success",
  warning: "text-warning bg-warning-subtle border-warning",
  danger: "text-danger bg-danger-subtle border-danger",
};

export function Badge({ tone = "neutral", className, ...props }: BadgeProps) {
  return <span {...props} data-slot="badge" data-tone={tone} className={cn(base, tones[tone], className)} />;
}

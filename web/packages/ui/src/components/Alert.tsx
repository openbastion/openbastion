import type { HTMLAttributes } from "react";
import { cn } from "../lib/cn";

export type AlertTone = "info" | "success" | "warning" | "danger";
export type AlertProps = HTMLAttributes<HTMLDivElement> & { tone?: AlertTone; role?: "alert" | "status" | "region" };

// Tailwind utilities on the design tokens (ADR-0166, ADR-0167). `noticeClass` alone is the
// untoned notice an application still draws as a plain element.
export const noticeClass = "flex items-start gap-[0.55rem] py-[0.7rem] px-[0.9rem] text-fg-secondary bg-surface-muted border border-edge rounded-md text-[0.88rem] leading-[1.45] forced-colors:border-[color:CanvasText]";
const tones: Record<AlertTone, string> = {
  info: "text-accent bg-accent-subtle border-accent",
  success: "text-success bg-success-subtle border-success",
  warning: "text-warning bg-warning-subtle border-warning",
  danger: "text-danger bg-danger-subtle border-danger",
};

export function Alert({ tone = "info", role, className, ...props }: AlertProps) {
  const resolvedRole = role ?? (tone === "danger" ? "alert" : "status");
  return (
    <div
      {...props}
      data-slot="alert"
      data-tone={tone}
      className={cn(noticeClass, tones[tone], className)}
      role={resolvedRole}
      aria-live={resolvedRole === "alert" ? "assertive" : resolvedRole === "status" ? "polite" : undefined}
    />
  );
}

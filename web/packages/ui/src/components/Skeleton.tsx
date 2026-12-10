import type { HTMLAttributes } from "react";
import { cn } from "../lib/cn";

export type SkeletonProps = HTMLAttributes<HTMLSpanElement>;

// Tailwind utilities on the design tokens (ADR-0166, ADR-0167). Exported for AppLoadingState, whose
// lines are hidden placeholders and not each a status of their own.
export const skeletonClass = "block min-h-[1rem] rounded-sm bg-surface-muted";

export function Skeleton({ className, "aria-label": label = "Chargement", ...props }: SkeletonProps) {
  return <span {...props} data-slot="skeleton" className={cn(skeletonClass, className)} role="status" aria-label={label} />;
}

import type { HTMLAttributes } from "react";
import { cn } from "../lib/cn";

export type CardProps = HTMLAttributes<HTMLDivElement>;

// Tailwind utilities on the design tokens (ADR-0166, ADR-0167). The page reaches a card through
// data-slot="card", never through a style class.
const base = "min-w-0 p-[1rem] text-fg bg-surface border border-edge rounded-lg [box-shadow:var(--ob-shadow-sm)] forced-colors:border-[color:CanvasText]";

export function Card({ className, ...props }: CardProps) {
  return <div {...props} data-slot="card" className={cn(base, className)} />;
}

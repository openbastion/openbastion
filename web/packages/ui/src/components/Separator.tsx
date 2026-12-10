import type { HTMLAttributes } from "react";
import { cn } from "../lib/cn";

export type SeparatorProps = HTMLAttributes<HTMLDivElement> & { orientation?: "horizontal" | "vertical" };

// Tailwind utilities on the design tokens (ADR-0166, ADR-0167): data-slot="separator", and the
// orientation is aria-orientation.
const base = "flex-none bg-edge forced-colors:bg-[CanvasText]";
const orientations = {
  horizontal: "w-full h-px",
  vertical: "w-px min-h-[1rem] self-stretch",
} as const;

export function Separator({ orientation = "horizontal", className, ...props }: SeparatorProps) {
  return <div {...props} role="separator" aria-orientation={orientation} data-slot="separator" className={cn(base, orientations[orientation], className)} />;
}

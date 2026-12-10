import type { HTMLAttributes, ReactNode } from "react";
import { cn } from "../lib/cn";

export type AspectRatioValue = "square" | "video" | "photo" | "portrait";
export type AspectRatioProps = HTMLAttributes<HTMLDivElement> & { ratio?: AspectRatioValue; children: ReactNode };

// Tailwind utilities on the design tokens (ADR-0166, ADR-0167): data-slot="aspect-ratio" and
// data-ratio. The child fills the frame (`*:`, the same weight as the old `> *` rule).
const base = "relative w-full overflow-hidden *:w-full *:h-full *:object-cover";
const ratios: Record<AspectRatioValue, string> = {
  square: "aspect-[1/1]",
  video: "aspect-[16/9]",
  photo: "aspect-[4/3]",
  portrait: "aspect-[3/4]",
};

export function AspectRatio({ ratio = "video", className, ...props }: AspectRatioProps) {
  return <div {...props} data-slot="aspect-ratio" data-ratio={ratio} className={cn(base, ratios[ratio], className)} />;
}

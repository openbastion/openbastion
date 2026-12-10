import { forwardRef, useState, type HTMLAttributes, type ReactNode } from "react";
import { cn } from "../lib/cn";
import { isSafeImageSource } from "../lib/image-helpers.js";

export type AvatarProps = HTMLAttributes<HTMLSpanElement> & { src?: string; alt?: string; fallback: ReactNode; size?: "sm" | "md" | "lg" };

// Tailwind utilities on the design tokens (ADR-0166, ADR-0167): data-slot="avatar" and data-size.
// The image keeps the weight of the old `.ob-avatar img` rule (`[&_img]:`).
const base = "inline-flex flex-[0_0_auto] items-center justify-center overflow-hidden text-fg bg-surface-muted border border-edge rounded-[50%] font-[650] [&_img]:w-full [&_img]:h-full [&_img]:object-cover forced-colors:[border-color:CanvasText]";
const sizes = {
  sm: "w-[1.75rem] h-[1.75rem] text-[0.65rem]",
  md: "w-[2.5rem] h-[2.5rem] text-[0.8rem]",
  lg: "w-[3.25rem] h-[3.25rem] text-[0.95rem]",
} as const;

export const Avatar = forwardRef<HTMLSpanElement, AvatarProps>(function Avatar({ src, alt = "", fallback, size = "md", className, ...props }, ref) {
  const [failed, setFailed] = useState(false);
  const showImage = Boolean(src && isSafeImageSource(src) && !failed);
  return <span {...props} ref={ref} data-slot="avatar" data-size={size} className={cn(base, sizes[size], className)}>{showImage ? <img src={src} alt={alt} onError={() => setFailed(true)} /> : <span aria-label={alt || undefined}>{fallback}</span>}</span>;
});
Avatar.displayName = "Avatar";

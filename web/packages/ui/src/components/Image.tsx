import { forwardRef, useState, type ImgHTMLAttributes } from "react";
import { cn } from "../lib/cn";
import { resolveImageSource } from "../lib/image-helpers.js";

export type ImageProps = Omit<ImgHTMLAttributes<HTMLImageElement>, "src"> & { src?: string; fallback?: string; placeholder?: string };

// Tailwind utilities on the design tokens (ADR-0166, ADR-0167): data-slot="image", or
// "image-placeholder" when no safe source is left.
const imageClass = "block max-w-full h-auto object-contain";
const placeholderClass = "inline-flex items-center justify-center min-w-[3rem] min-h-[var(--ob-login-submit-height)] p-[0.5rem] text-fg-tertiary bg-surface-muted border border-dashed border-edge-control rounded-sm text-[0.78rem] text-center forced-colors:border-[color:CanvasText]";

export const Image = forwardRef<HTMLImageElement, ImageProps>(function Image({ src, fallback, placeholder = "Image indisponible", alt = "", className, onError, ...props }, ref) {
  const [failedSources, setFailedSources] = useState<string[]>([]);
  const safeSrc = [resolveImageSource(src), resolveImageSource(fallback)].find((candidate) => candidate && !failedSources.includes(candidate)) ?? null;
  if (!safeSrc) return <span data-slot="image-placeholder" className={cn(placeholderClass, className)} role="img" aria-label={alt || placeholder}>{placeholder}</span>;
  return <img {...props} ref={ref} src={safeSrc} alt={alt} data-slot="image" className={cn(imageClass, className)} onError={(event) => { setFailedSources((current) => current.includes(safeSrc) ? current : [...current, safeSrc]); onError?.(event); }} />;
});
Image.displayName = "Image";

import { useEffect, useRef, type HTMLAttributes } from "react";
import { cn } from "../lib/cn";
import { toastClass, toastCloseClass, toastCopyClass, toastDescriptionClass, toastTitleClass } from "../lib/content-classes";
import type { ToastVariant } from "../hooks/use-toast";

export type ToastProps = HTMLAttributes<HTMLDivElement> & { title: string; description?: string; variant?: ToastVariant; duration?: number; onDismiss?: () => void; closeLabel?: string };
export function Toast({ title, description, variant = "default", duration = 5000, onDismiss, closeLabel = "Fermer la notification", className, ...props }: ToastProps) {
  const dismissRef = useRef(onDismiss);
  useEffect(() => { dismissRef.current = onDismiss; }, [onDismiss]);
  useEffect(() => {
    if (!onDismiss || duration <= 0) return;
    const timer = window.setTimeout(() => dismissRef.current?.(), duration);
    return () => window.clearTimeout(timer);
  }, [duration, Boolean(onDismiss)]);
  return <div {...props} role={variant === "danger" ? "alert" : "status"} aria-atomic="true" data-variant={variant} data-slot="toast" className={cn(toastClass, className)}><div data-slot="toast-copy" className={toastCopyClass}><strong data-slot="toast-title" className={toastTitleClass}>{title}</strong>{description ? <p data-slot="toast-description" className={toastDescriptionClass}>{description}</p> : null}</div>{onDismiss ? <button type="button" data-slot="toast-close" className={toastCloseClass} aria-label={closeLabel} onClick={onDismiss}>×</button> : null}</div>;
}

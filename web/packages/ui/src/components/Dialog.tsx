import { forwardRef, type HTMLAttributes, type ReactElement, type ReactNode } from "react";
import * as Primitive from "@radix-ui/react-dialog";
import { cn } from "../lib/cn";
import { overlayClass, dialogContentClass, dialogTitleClass, dialogDescriptionClass } from "../lib/overlay-classes";

export type DialogProps = { open?: boolean; defaultOpen?: boolean; onOpenChange?: (open: boolean) => void; modal?: boolean; children: ReactNode };
export function Dialog({ open, defaultOpen, onOpenChange, modal = true, children }: DialogProps) {
  return <Primitive.Root open={open} defaultOpen={defaultOpen} onOpenChange={onOpenChange} modal={modal}>{children}</Primitive.Root>;
}
export type DialogTriggerProps = { children: ReactElement };
export function DialogTrigger({ children }: DialogTriggerProps) {
  return <Primitive.Trigger asChild>{children}</Primitive.Trigger>;
}
export type DialogCloseProps = { children: ReactElement };
export function DialogClose({ children }: DialogCloseProps) {
  return <Primitive.Close asChild>{children}</Primitive.Close>;
}
export type DialogContentProps = HTMLAttributes<HTMLDivElement> & { overlayClassName?: string; onOpenAutoFocus?: (event: Event) => void; onCloseAutoFocus?: (event: Event) => void };
export const DialogContent = forwardRef<HTMLDivElement, DialogContentProps>(function DialogContent({ className, overlayClassName, children, ...props }, ref) {
  return (
    <Primitive.Portal>
      <Primitive.Overlay data-slot="dialog-overlay" className={cn(overlayClass, overlayClassName)} />
      <Primitive.Content data-slot="dialog-content" {...props} ref={ref} className={cn(dialogContentClass, className)}>{children}</Primitive.Content>
    </Primitive.Portal>
  );
});
DialogContent.displayName = "DialogContent";
export type DialogTitleProps = HTMLAttributes<HTMLHeadingElement>;
export const DialogTitle = forwardRef<HTMLHeadingElement, DialogTitleProps>(function DialogTitle({ className, ...props }, ref) {
  return <Primitive.Title {...props} ref={ref} data-slot="dialog-title" className={cn(dialogTitleClass, className)} />;
});
DialogTitle.displayName = "DialogTitle";
export type DialogDescriptionProps = HTMLAttributes<HTMLParagraphElement>;
export const DialogDescription = forwardRef<HTMLParagraphElement, DialogDescriptionProps>(function DialogDescription({ className, ...props }, ref) {
  return <Primitive.Description {...props} ref={ref} data-slot="dialog-description" className={cn(dialogDescriptionClass, className)} />;
});
DialogDescription.displayName = "DialogDescription";

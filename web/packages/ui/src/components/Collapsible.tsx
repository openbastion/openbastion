import type { ReactElement, ReactNode } from "react";
import * as Primitive from "@radix-ui/react-collapsible";
import { cn } from "../lib/cn";
import { collapsibleClass, collapsibleContentClass } from "../lib/navigation-classes";

export type CollapsibleProps = { open?: boolean; defaultOpen?: boolean; onOpenChange?: (open: boolean) => void; disabled?: boolean; children: ReactNode; className?: string };
export function Collapsible({ open, defaultOpen, onOpenChange, disabled, children, className }: CollapsibleProps) { return <Primitive.Root open={open} defaultOpen={defaultOpen} onOpenChange={onOpenChange} disabled={disabled} data-slot="collapsible" className={cn(collapsibleClass, className)}>{children}</Primitive.Root>; }
export type CollapsibleTriggerProps = { children: ReactElement };
export function CollapsibleTrigger({ children }: CollapsibleTriggerProps) { return <Primitive.Trigger asChild>{children}</Primitive.Trigger>; }
export type CollapsibleContentProps = React.HTMLAttributes<HTMLDivElement>;
export function CollapsibleContent({ className, ...props }: CollapsibleContentProps) { return <Primitive.Content {...props} data-slot="collapsible-content" className={cn(collapsibleContentClass, className)} />; }

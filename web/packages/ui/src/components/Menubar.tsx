import { forwardRef, type HTMLAttributes, type ReactNode } from "react";
import * as Primitive from "@radix-ui/react-menubar";
import { cn } from "../lib/cn";
import { menubarClass, menuTriggerClass } from "../lib/navigation-classes";
import { menuContentClass, menuItemClass, menuSeparatorClass } from "../lib/overlay-classes";

export type MenubarProps = { children: ReactNode; loop?: boolean; dir?: "ltr" | "rtl"; className?: string };
export function Menubar({ children, className, ...props }: MenubarProps) { return <Primitive.Root {...props} data-slot="menubar" className={cn(menubarClass, className)}>{children}</Primitive.Root>; }
export type MenubarMenuProps = { children: ReactNode };
export function MenubarMenu({ children }: MenubarMenuProps) { return <Primitive.Menu>{children}</Primitive.Menu>; }
export type MenubarTriggerProps = { children: ReactNode; className?: string; disabled?: boolean };
export function MenubarTrigger({ children, className, ...props }: MenubarTriggerProps) { return <Primitive.Trigger {...props} data-slot="menubar-trigger" className={cn(menuTriggerClass, className)}>{children}</Primitive.Trigger>; }
export type MenubarContentProps = HTMLAttributes<HTMLDivElement> & { align?: "start" | "center" | "end"; sideOffset?: number };
export const MenubarContent = forwardRef<HTMLDivElement, MenubarContentProps>(function MenubarContent({ className, ...props }, ref) { return <Primitive.Portal><Primitive.Content {...props} ref={ref} data-slot="menu-content" className={cn(menuContentClass, className)} /></Primitive.Portal>; });
MenubarContent.displayName = "MenubarContent";
export type MenubarItemProps = HTMLAttributes<HTMLDivElement> & { disabled?: boolean; onSelect?: () => void };
export const MenubarItem = forwardRef<HTMLDivElement, MenubarItemProps>(function MenubarItem({ className, ...props }, ref) { return <Primitive.Item {...props} ref={ref} data-slot="menu-item" className={cn(menuItemClass, className)} />; });
MenubarItem.displayName = "MenubarItem";
export type MenubarSeparatorProps = HTMLAttributes<HTMLDivElement>;
export const MenubarSeparator = forwardRef<HTMLDivElement, MenubarSeparatorProps>(function MenubarSeparator({ className, ...props }, ref) { return <Primitive.Separator {...props} ref={ref} data-slot="menu-separator" className={cn(menuSeparatorClass, className)} />; });
MenubarSeparator.displayName = "MenubarSeparator";

import { forwardRef, type AnchorHTMLAttributes, type HTMLAttributes, type ReactNode } from "react";
import * as Primitive from "@radix-ui/react-navigation-menu";
import { cn } from "../lib/cn";
import { menuTriggerClass, navigationMenuContentClass, navigationMenuLinkClass, navigationMenuListClass, navigationMenuViewportClass } from "../lib/navigation-classes";

export type NavigationMenuProps = { children: ReactNode; value?: string; defaultValue?: string; onValueChange?: (value: string) => void; dir?: "ltr" | "rtl"; orientation?: "horizontal" | "vertical"; delayDuration?: number; skipDelayDuration?: number; className?: string };
export function NavigationMenu({ children, className, ...props }: NavigationMenuProps) { return <Primitive.Root {...props} data-slot="navigation-menu" className={className}>{children}</Primitive.Root>; }
export type NavigationMenuListProps = HTMLAttributes<HTMLUListElement>;
export const NavigationMenuList = forwardRef<HTMLUListElement, NavigationMenuListProps>(function NavigationMenuList({ className, ...props }, ref) { return <Primitive.List {...props} ref={ref} data-slot="navigation-menu-list" className={cn(navigationMenuListClass, className)} />; });
NavigationMenuList.displayName = "NavigationMenuList";
export type NavigationMenuItemProps = HTMLAttributes<HTMLLIElement> & { value?: string };
export const NavigationMenuItem = forwardRef<HTMLLIElement, NavigationMenuItemProps>(function NavigationMenuItem({ className, ...props }, ref) { return <Primitive.Item {...props} ref={ref} data-slot="navigation-menu-item" className={className} />; });
NavigationMenuItem.displayName = "NavigationMenuItem";
export type NavigationMenuTriggerProps = HTMLAttributes<HTMLButtonElement>;
export const NavigationMenuTrigger = forwardRef<HTMLButtonElement, NavigationMenuTriggerProps>(function NavigationMenuTrigger({ className, ...props }, ref) { return <Primitive.Trigger {...props} ref={ref} data-slot="navigation-menu-trigger" className={cn(menuTriggerClass, className)} />; });
NavigationMenuTrigger.displayName = "NavigationMenuTrigger";
export type NavigationMenuContentProps = HTMLAttributes<HTMLDivElement>;
export const NavigationMenuContent = forwardRef<HTMLDivElement, NavigationMenuContentProps>(function NavigationMenuContent({ className, ...props }, ref) { return <Primitive.Content {...props} ref={ref} data-slot="navigation-menu-content" className={cn(navigationMenuContentClass, className)} />; });
NavigationMenuContent.displayName = "NavigationMenuContent";
export type NavigationMenuLinkProps = Omit<AnchorHTMLAttributes<HTMLAnchorElement>, "onSelect"> & { active?: boolean; onSelect?: () => void };
export const NavigationMenuLink = forwardRef<HTMLAnchorElement, NavigationMenuLinkProps>(function NavigationMenuLink({ className, onSelect, ...props }, ref) { return <Primitive.Link {...props} ref={ref} onSelect={onSelect ? () => onSelect() : undefined} data-slot="navigation-menu-link" className={cn(navigationMenuLinkClass, className)} />; });
NavigationMenuLink.displayName = "NavigationMenuLink";
export function NavigationMenuViewport({ className }: { className?: string }) { return <div data-slot="navigation-menu-viewport" className={cn(navigationMenuViewportClass, className)}><Primitive.Viewport /></div>; }

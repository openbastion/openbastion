import { forwardRef, type AnchorHTMLAttributes, type HTMLAttributes, type ReactNode } from "react";
import { cn } from "../lib/cn";
import { breadcrumbLinkClass, breadcrumbListClass, breadcrumbPageClass, breadcrumbSeparatorClass } from "../lib/navigation-classes";

export type BreadcrumbProps = HTMLAttributes<HTMLElement> & { children: ReactNode; label?: string };
export const Breadcrumb = forwardRef<HTMLElement, BreadcrumbProps>(function Breadcrumb({ className, label = "Fil d’Ariane", ...props }, ref) { return <nav {...props} ref={ref} aria-label={label} data-slot="breadcrumb" className={className} />; });
Breadcrumb.displayName = "Breadcrumb";
export type BreadcrumbListProps = HTMLAttributes<HTMLOListElement>;
export const BreadcrumbList = forwardRef<HTMLOListElement, BreadcrumbListProps>(function BreadcrumbList({ className, ...props }, ref) { return <ol {...props} ref={ref} data-slot="breadcrumb-list" className={cn(breadcrumbListClass, className)} />; });
BreadcrumbList.displayName = "BreadcrumbList";
export type BreadcrumbItemProps = HTMLAttributes<HTMLLIElement>;
export const BreadcrumbItem = forwardRef<HTMLLIElement, BreadcrumbItemProps>(function BreadcrumbItem({ className, ...props }, ref) { return <li {...props} ref={ref} data-slot="breadcrumb-item" className={className} />; });
BreadcrumbItem.displayName = "BreadcrumbItem";
export type BreadcrumbLinkProps = AnchorHTMLAttributes<HTMLAnchorElement>;
export const BreadcrumbLink = forwardRef<HTMLAnchorElement, BreadcrumbLinkProps>(function BreadcrumbLink({ className, ...props }, ref) { return <a {...props} ref={ref} data-slot="breadcrumb-link" className={cn(breadcrumbLinkClass, className)} />; });
BreadcrumbLink.displayName = "BreadcrumbLink";
export type BreadcrumbPageProps = HTMLAttributes<HTMLSpanElement>;
export const BreadcrumbPage = forwardRef<HTMLSpanElement, BreadcrumbPageProps>(function BreadcrumbPage({ className, ...props }, ref) { return <span {...props} ref={ref} aria-current="page" data-slot="breadcrumb-page" className={cn(breadcrumbPageClass, className)} />; });
BreadcrumbPage.displayName = "BreadcrumbPage";
export function BreadcrumbSeparator({ children = "/" }: { children?: ReactNode }) { return <li data-slot="breadcrumb-separator" className={breadcrumbSeparatorClass} aria-hidden="true">{children}</li>; }

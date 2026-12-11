import { Fragment } from "react";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "../components/Breadcrumb";
import { cn } from "../lib/cn";
import type { AppBreadcrumbItem } from "./types";

export type AppBreadcrumbsProps = {
  items: AppBreadcrumbItem[];
  label?: string;
  className?: string;
};

// The trail's classes (ADR-0167, family 15): what styles.css computed for `.topbar-breadcrumb` across
// its passes (sections 12 and 15). A `strong` in it, the current destination in the shell's own
// trail, is truncated on one line. Hidden under 760 px, where the header keeps only its search and
// actions.
export const breadcrumbTrailClass = [
  "flex items-center gap-[0.7rem] min-w-0 text-fg-tertiary text-[0.82rem] [@media(max-width:760px)]:hidden",
  "[&_strong]:overflow-hidden [&_strong]:text-fg [&_strong]:font-[650] [&_strong]:text-ellipsis [&_strong]:whitespace-nowrap",
].join(" ");

// Built on the Breadcrumb primitive: a real navigation landmark, an ordered list, and the last
// item marked as the current page. The application supplies the trail (workspace, destination),
// the shell only renders it.
export function AppBreadcrumbs({ items, label = "Fil d’Ariane", className }: AppBreadcrumbsProps) {
  return (
    <Breadcrumb label={label} className={cn(breadcrumbTrailClass, className)}>
      <BreadcrumbList>
        {items.map((item, index) => (
          <Fragment key={`${item.label}-${index}`}>
            {index > 0 ? <BreadcrumbSeparator /> : null}
            <BreadcrumbItem>
              {item.href ? (
                <BreadcrumbLink href={item.href}>{item.label}</BreadcrumbLink>
              ) : index === items.length - 1 ? (
                <BreadcrumbPage>{item.label}</BreadcrumbPage>
              ) : (
                <span>{item.label}</span>
              )}
            </BreadcrumbItem>
          </Fragment>
        ))}
      </BreadcrumbList>
    </Breadcrumb>
  );
}

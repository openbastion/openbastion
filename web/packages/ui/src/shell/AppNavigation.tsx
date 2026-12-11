import { type ReactNode } from "react";
import { cn } from "../lib/cn";
import type { AppNavigationItemDescriptor, AppNavigationResource, AppNavigationSection } from "./types";

export type AppNavigationProps = {
  label: string;
  sections: AppNavigationSection[];
  favorites?: { label: string; items: AppNavigationItemDescriptor[] };
  resources?: { label: string; items: AppNavigationResource[] };
  collapsed?: boolean;
  onSelect?: (id: string) => void;
  onToggleFavorite?: (id: string) => void;
  // Accessible names for the favorite toggle, in the application's language. Without them the
  // toggle falls back to the destination label, which is still a usable name.
  favoriteActionLabel?: (item: AppNavigationItemDescriptor) => string;
  favoriteTitle?: (item: AppNavigationItemDescriptor) => string;
  favoriteIcon?: ReactNode;
  favoriteIconActive?: ReactNode;
  className?: string;
};

// The navigation's classes (ADR-0167, family 16), as styles.css computed them across its passes
// (sections 03, 08 and 12). The states come from the workspace: `.sidebar-collapsed` and
// `.mobile-navigation-open` on it, `data-density="compact"` on the root, each a variant at the
// specificity of the rule it replaces.
const navigationClass = "grid gap-[1.35rem] [.sidebar-collapsed_&]:gap-[1rem] [:root[data-density=compact]_&]:gap-[0.75rem]";
const navigationGroupClass = "grid gap-[0.3rem] [:root[data-density=compact]_&]:gap-[0.1rem]";
// External resources, after a rule; collapsed, their title and links leave (the title at every
// width: `.sidebar-collapsed .nav-resources .nav-group-title`, 0,3,0, beat the phone's
// `display: initial`).
const navigationResourcesClass = [
  "grid gap-[0.2rem] pt-[1.05rem] [:root[data-density=compact]_&]:gap-[0.1rem]",
  "[border-width:1px_0_0] [border-style:solid_none_none] [border-color:var(--ob-color-chrome-border)_currentcolor_currentcolor]",
  "[.sidebar-collapsed_&_h2]:hidden",
].join(" ");
// Hidden when the sidebar is collapsed on a wide screen; on a phone, collapsed or opened, it shows
// as `display: initial`, the value the phone rules wrote.
const navigationGroupTitleClass = [
  "mt-0 mr-0 mb-[0.4rem] ml-[0.65rem] text-chrome-muted text-[0.6rem] font-[700] tracking-[0.11em] uppercase",
  "[@media(max-width:760px)]:[.mobile-navigation-open_&]:[display:initial] [@media(max-width:760px)]:[.sidebar-collapsed_&]:[display:initial]",
  "[@media(min-width:761px)]:[.sidebar-collapsed_&]:hidden",
].join(" ");
const navigationEntryClass = "relative flex items-center gap-[0.2rem] min-w-0";
// The destination. Its hover is written `[&:hover]` and steps aside for the current page, which
// came after it in styles.css; `button:hover` (0,1,1) must not win. The current page's transparent
// border is written side by side, so that no rule of the same weight sets the accent's side back.
const navigationItemClass = [
  "flex items-center justify-start gap-[0.8rem] w-full min-h-[2.55rem] py-[0.5rem] px-[0.65rem] text-chrome-muted text-left bg-transparent",
  "border border-transparent rounded-sm text-[0.79rem] flex-1 min-w-0 [&_svg]:[flex:0_0_auto]",
  "[&:hover:not([aria-current=page])]:text-chrome-fg [&:hover:not([aria-current=page])]:bg-chrome-raised [&:hover:not([aria-current=page])]:border-transparent",
  "aria-[current=page]:text-chrome-accent aria-[current=page]:bg-chrome-accent-subtle aria-[current=page]:[border-block-color:transparent] aria-[current=page]:[border-inline-end-color:transparent]",
  "aria-[current=page]:[border-inline-start:3px_solid_var(--ob-color-chrome-accent)] aria-[current=page]:ps-[calc(0.65rem-2px)] aria-[current=page]:font-[650]",
  "[@media(min-width:761px)]:[.sidebar-collapsed_&]:justify-center [@media(min-width:761px)]:[.sidebar-collapsed_&]:px-[0.35rem]",
  "[:root[data-density=compact]_&]:min-h-[2.5rem] [:root[data-density=compact]_&]:py-[0.35rem]",
].join(" ");
const navigationItemLabelClass = [
  "overflow-hidden text-ellipsis whitespace-nowrap",
  "[@media(max-width:760px)]:[.mobile-navigation-open_&]:[display:initial] [@media(max-width:760px)]:[.sidebar-collapsed_&]:[display:initial]",
  "[@media(min-width:761px)]:[.sidebar-collapsed_&]:hidden",
].join(" ");
// The favorite star: shown when its entry is hovered (with a pointer that hovers), focused, on a
// touch screen, and in the opened phone navigation; hidden when the sidebar is collapsed on a wide
// screen. Pressed, it takes the accent, unless hovered (the hover came later in styles.css).
const navigationFavoriteToggleClass = [
  "absolute [inset-inline-end:-0.05rem] top-1/2 z-[1] grid place-items-center w-[1.5rem] min-w-[1.5rem] h-[1.9rem] p-0 [transform:translateY(-50%)]",
  "text-chrome-muted bg-transparent border border-transparent rounded-sm opacity-0 pointer-events-none [transition:opacity_120ms_ease-out]",
  "[&:focus-visible]:opacity-100 [&:focus-visible]:pointer-events-auto",
  "[@media(hover:hover)]:[[data-slot=app-navigation-entry]:hover_&]:opacity-100 [@media(hover:hover)]:[[data-slot=app-navigation-entry]:hover_&]:pointer-events-auto",
  "[@media(hover:none)]:opacity-100 [@media(hover:none)]:pointer-events-auto",
  "[&[aria-pressed=true]:not(:hover)]:text-chrome-accent",
  "[&:hover]:text-chrome-fg [&:hover]:bg-chrome-raised [&:hover]:border-transparent",
  "[@media(max-width:760px)]:[.mobile-navigation-open_&]:grid [@media(max-width:760px)]:[.mobile-navigation-open_&]:opacity-100 [@media(max-width:760px)]:[.mobile-navigation-open_&]:pointer-events-auto",
  "[@media(min-width:761px)]:[.sidebar-collapsed_&]:hidden [:root[data-density=compact]_&]:min-h-[2.5rem]",
].join(" ");
const resourceLinkClass = [
  "flex items-center gap-[0.75rem] min-h-[2.4rem] py-[0.45rem] px-[0.65rem] text-chrome-muted rounded-sm text-[0.78rem] no-underline [&_svg]:[flex:0_0_auto]",
  "[&:hover]:text-chrome-fg [&:hover]:bg-chrome-raised [.sidebar-collapsed_&]:hidden",
].join(" ");

function NavigationItem({
  item,
  collapsed,
  onSelect,
  onToggleFavorite,
  favoriteActionLabel,
  favoriteTitle,
  favoriteIcon = "☆",
  favoriteIconActive = "★",
}: {
  item: AppNavigationItemDescriptor;
  collapsed: boolean;
  onSelect?: (id: string) => void;
  onToggleFavorite?: (id: string) => void;
  favoriteActionLabel?: (item: AppNavigationItemDescriptor) => string;
  favoriteTitle?: (item: AppNavigationItemDescriptor) => string;
  favoriteIcon?: ReactNode;
  favoriteIconActive?: ReactNode;
}) {
  const Icon = item.icon;
  return (
    <div data-slot="app-navigation-entry" className={navigationEntryClass}>
      <button
        type="button"
        className={navigationItemClass}
        aria-label={item.label}
        aria-current={item.active ? "page" : undefined}
        title={collapsed && item.description ? `${item.label} — ${item.description}` : undefined}
        onClick={onSelect ? () => onSelect(item.id) : undefined}
      >
        {Icon ? <Icon size={18} /> : null}
        <span className={navigationItemLabelClass}>{item.label}</span>
      </button>
      {onToggleFavorite ? (
        <button
          type="button"
          className={navigationFavoriteToggleClass}
          aria-label={favoriteActionLabel ? favoriteActionLabel(item) : item.label}
          aria-pressed={Boolean(item.favorite)}
          title={favoriteTitle ? favoriteTitle(item) : undefined}
          onClick={() => onToggleFavorite(item.id)}
        >
          {item.favorite ? favoriteIconActive : favoriteIcon}
        </button>
      ) : null}
    </div>
  );
}

// The navigation landmark: favorites first, then the declared sections, then external resources.
// Every destination, its order, its icon and its favorite state come from the caller; the shell
// adds the landmarks, the current-page marker and the collapsed behaviour.
export function AppNavigation({
  label,
  sections,
  favorites,
  resources,
  collapsed = false,
  onSelect,
  onToggleFavorite,
  favoriteActionLabel,
  favoriteTitle,
  favoriteIcon,
  favoriteIconActive,
  className,
}: AppNavigationProps) {
  return (
    <nav aria-label={label} className={cn(navigationClass, className)}>
      {favorites && favorites.items.length > 0 ? (
        <div data-slot="app-navigation-group" className={navigationGroupClass}>
          <h2 className={navigationGroupTitleClass}>{favorites.label}</h2>
          {favorites.items.map((item) => (
            <NavigationItem
              key={`favorite-${item.id}`}
              item={item}
              collapsed={collapsed}
              onSelect={onSelect}
              onToggleFavorite={onToggleFavorite}
              favoriteActionLabel={favoriteActionLabel}
              favoriteTitle={favoriteTitle}
              favoriteIcon={favoriteIcon}
              favoriteIconActive={favoriteIconActive}
            />
          ))}
        </div>
      ) : null}
      {sections.map((section) => (
        <div data-slot="app-navigation-group" className={navigationGroupClass} key={section.id}>
          <h2 className={navigationGroupTitleClass}>{section.label}</h2>
          {section.items.map((item) => (
            <NavigationItem
              key={item.id}
              item={item}
              collapsed={collapsed}
              onSelect={onSelect}
              onToggleFavorite={onToggleFavorite}
              favoriteActionLabel={favoriteActionLabel}
              favoriteTitle={favoriteTitle}
              favoriteIcon={favoriteIcon}
              favoriteIconActive={favoriteIconActive}
            />
          ))}
        </div>
      ))}
      {resources && resources.items.length > 0 ? (
        <div data-slot="app-navigation-group" className={navigationResourcesClass}>
          <h2 className={navigationGroupTitleClass}>{resources.label}</h2>
          {resources.items.map((resource) => {
            const Icon = resource.icon;
            return (
              <a
                key={resource.id}
                className={resourceLinkClass}
                href={resource.href}
                target={resource.external ? "_blank" : undefined}
                rel={resource.external ? "noreferrer" : undefined}
              >
                {Icon ? <Icon size={16} /> : null}
                {resource.label}
              </a>
            );
          })}
        </div>
      ) : null}
    </nav>
  );
}

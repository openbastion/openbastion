import { ReactNode, useRef, useState } from "react";
import { AppHeader, AppMobileNavigation, AppNavigation, AppShell, AppSidebar, AppSidebarBrand, Button, Select, cn, skipLinkClass, type AppNavigationSection, type AppThemePreference } from "@openbastion/ui";
import { Approval, AuditTrail, ChevronLeft, SessionApproval as Decide, ChevronRight, Dashboard, Menu, PrivilegedAccess, Session, Shield, User } from "@openbastion/icons";
import { Who } from "../shared/api";
import { text } from "../shared/text";
import { LegalNotice } from "../shared/LegalNotice";
import { LanguageSwitcher } from "../shared/i18n/LanguageSwitcher";
import { portalSidebarFooterClass, portalThemeClass } from "./portal-classes";

// The portal places its skip link out of the viewport to the left, and brings it in on focus, under the
// shared link's colours (ADR-0167, family 19; these were the portal's own .skip-link rules).
const portalSkipLinkClass = cn(skipLinkClass, "absolute left-[-9999px] [&:focus]:left-[var(--ob-space-4,1rem)] [&:focus]:top-[var(--ob-space-4,1rem)] [&:focus]:z-[10]");

// The phone's bar, below 761 px only: there the shared sidebar is a drawer, and this header holds
// the one control that opens it. Wide screens keep the validated layout, which has no top bar.
const mobileHeaderClass = "[@media(min-width:761px)]:hidden";
const mobileMenuButtonClass = "inline-flex h-10 w-10 items-center justify-center rounded-sm border border-edge bg-surface text-fg [&:hover]:bg-surface-muted";

export type Destination = "home" | "resources" | "requests" | "sessions" | "approvals" | "activity" | "profile";

// The portal's workspace, on the shared shell (ADR-0075 § 3.1): its own destinations, labels and
// state; the shell renders structure only. A destination appears with the lot that delivers it —
// a capability the API does not offer yet stays absent (ADR-0075 § 9). No breadcrumb and no command
// palette, unlike the Admin UI: the portal has two levels, and the Admin UI's commands are not its
// own (docs/ui/audit-ux-ui-2026-12.md, C8).
export function PortalShell({ who, destination, onNavigate, theme, onTheme, onSignOut, children }: {
  who: Who | null;
  destination: Destination;
  onNavigate: (d: Destination) => void;
  theme: AppThemePreference;
  onTheme: (t: AppThemePreference) => void;
  onSignOut: () => void;
  children: ReactNode;
}) {
  const [collapsed, setCollapsed] = useState(false);
  // Below 761 px the shared sidebar is a drawer (AppSidebar): closed until this header's button
  // opens it, with the focus trap and the return of the focus that AppMobileNavigation provides.
  const [mobileOpen, setMobileOpen] = useState(false);
  const sidebarRef = useRef<HTMLElement>(null);
  const menuButton = useRef<HTMLButtonElement>(null);
  const sections: AppNavigationSection[] = [{
    id: "mine",
    label: text.nav.main,
    items: [
      { id: "home", label: text.nav.home, description: text.nav.homeDescription, icon: Dashboard, active: destination === "home" },
      { id: "resources", label: text.nav.resources, description: text.nav.resourcesDescription, icon: PrivilegedAccess, active: destination === "resources" },
      { id: "requests", label: text.nav.requests, description: text.nav.requestsDescription, icon: Approval, active: destination === "requests" },
      { id: "sessions", label: text.nav.sessions, description: text.nav.sessionsDescription, icon: Session, active: destination === "sessions" },
      { id: "approvals", label: text.nav.approvals, description: text.nav.approvalsDescription, icon: Decide, active: destination === "approvals" },
      { id: "activity", label: text.nav.activity, description: text.nav.activityDescription, icon: AuditTrail, active: destination === "activity" },
      { id: "profile", label: text.nav.profile, description: text.nav.profileDescription, icon: User, active: destination === "profile" },
    ],
  }];
  const current = sections[0].items.find((item) => item.active);
  return (
    <AppShell
      collapsed={collapsed}
      mobileOpen={mobileOpen}
      mobileBehavior={(
        <AppMobileNavigation
          open={mobileOpen}
          onClose={() => setMobileOpen(false)}
          containerRef={sidebarRef}
          returnFocusRef={menuButton}
          excludeSelector='[data-slot="sidebar-collapse-toggle"]'
        />
      )}
      header={(
        <AppHeader
          className={mobileHeaderClass}
          breadcrumbs={(
            <span className="flex min-w-0 items-center gap-2 text-sm">
              <strong className="font-semibold">{text.brand}</strong>
              <span aria-hidden="true" className="text-fg-tertiary">/</span>
              <strong className="min-w-0 truncate">{current?.label}</strong>
            </span>
          )}
          actions={(
            <button
              ref={menuButton}
              type="button"
              className={mobileMenuButtonClass}
              aria-label={mobileOpen ? text.menu.close : text.menu.open}
              aria-expanded={mobileOpen}
              aria-controls="portal-navigation"
              onClick={() => setMobileOpen((open) => !open)}
            >
              <Menu size={18} />
            </button>
          )}
        />
      )}
      footer={<LegalNotice />}
      skipLink={<a data-slot="skip-link" className={portalSkipLinkClass} href="#main-content">{text.skip}</a>}
      sidebar={(
        <AppSidebar
          ref={sidebarRef}
          id="portal-navigation"
          label={text.nav.label}
          collapsed={collapsed}
          mobileOpen={mobileOpen}
          brand={(
            <AppSidebarBrand
              name={text.brand}
              tagline={text.tagline}
              mark={<Shield size={22} />}
              collapsed={collapsed}
              expandLabel={text.sidebar.expand}
              collapseLabel={text.sidebar.collapse}
              controlsId="portal-navigation"
              expandIcon={<ChevronRight size={16} />}
              collapseIcon={<ChevronLeft size={16} />}
              onToggleCollapse={() => setCollapsed((c) => !c)}
            />
          )}
          footer={(
            <div className={portalSidebarFooterClass}>
              <span>{who?.username}</span>
              <LanguageSwitcher />
              <label className={portalThemeClass}>
                <span>{text.theme.label}</span>
                <Select value={theme} onChange={(e) => onTheme(e.target.value as AppThemePreference)}>
                  <option value="system">{text.theme.system}</option>
                  <option value="light">{text.theme.light}</option>
                  <option value="dark">{text.theme.dark}</option>
                </Select>
              </label>
              <Button type="button" variant="ghost" onClick={onSignOut}>{text.signOut}</Button>
            </div>
          )}
        >
          <AppNavigation label={text.nav.sections} sections={sections} collapsed={collapsed} onSelect={(id) => { setMobileOpen(false); onNavigate(id as Destination); }} />
        </AppSidebar>
      )}
    >
      {children}
    </AppShell>
  );
}

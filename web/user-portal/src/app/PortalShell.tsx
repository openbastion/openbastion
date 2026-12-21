import { ReactNode, useRef, useState } from "react";
import { AppHeader, AppMobileNavigation, AppNavigation, AppShell, AppSidebar, AppSidebarBrand, Button, Select, type AppNavigationSection, type AppThemePreference } from "@openbastion/ui";
import { Approval, AuditTrail, ChevronLeft, SessionApproval as Decide, ChevronRight, Dashboard, Menu, Notifications, PrivilegedAccess, Security, Session, Shield, User } from "@openbastion/icons";
import { Who } from "../shared/api";
import { text } from "../shared/text";
import { LegalNotice } from "../shared/LegalNotice";
import { LanguageSwitcher } from "../shared/i18n/LanguageSwitcher";
// Every class the shell places comes from `portal-classes.ts`, the portal's one module of layout
// classes: the navigation chrome (skip link, phone's bar, menu control, trail) is written there.
import {
  portalBrandClass,
  portalHeaderTrailBrandClass,
  portalHeaderTrailClass,
  portalHeaderTrailCurrentClass,
  portalHeaderTrailSeparatorClass,
  portalMobileHeaderClass,
  portalMobileMenuButtonClass,
  portalNavigationClass,
  portalSidebarClass,
  portalSidebarFooterClass,
  portalSidebarSignOutClass,
  portalSkipLinkClass,
  portalThemeClass,
  portalWorkspaceClass,
} from "./portal-classes";

export type Destination = "home" | "resources" | "requests" | "sessions" | "approvals" | "activity" | "notifications" | "security" | "profile";

// The portal's workspace, on the shared shell (ADR-0075 § 3.1): its own destinations, labels and
// state; the shell renders structure only. A destination appears with the lot that delivers it —
// a capability the API does not offer yet stays absent (ADR-0075 § 9). No breadcrumb and no command
// palette, unlike the Admin UI: the portal has two levels, and the Admin UI's commands are not its
// own (docs/ui/audit-ux-ui-2026-12.md, C8).
//
// Two sections, as the portal now has two kinds of destination: what the caller does with their
// accesses ("Espace personnel") and what belongs to their account ("Mon compte" — notifications,
// security, profile). The security gestures live at their own addresses (ADR-0137, ADR-0183), so
// the profile no longer carries them.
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
  const sections: AppNavigationSection[] = [
    {
      id: "mine",
      label: text.nav.main,
      items: [
        { id: "home", label: text.nav.home, description: text.nav.homeDescription, icon: Dashboard, active: destination === "home" },
        { id: "resources", label: text.nav.resources, description: text.nav.resourcesDescription, icon: PrivilegedAccess, active: destination === "resources" },
        { id: "requests", label: text.nav.requests, description: text.nav.requestsDescription, icon: Approval, active: destination === "requests" },
        { id: "sessions", label: text.nav.sessions, description: text.nav.sessionsDescription, icon: Session, active: destination === "sessions" },
        { id: "approvals", label: text.nav.approvals, description: text.nav.approvalsDescription, icon: Decide, active: destination === "approvals" },
        { id: "activity", label: text.nav.activity, description: text.nav.activityDescription, icon: AuditTrail, active: destination === "activity" },
      ],
    },
    {
      id: "account",
      label: text.nav.account,
      items: [
        { id: "notifications", label: text.nav.notifications, description: text.nav.notificationsDescription, icon: Notifications, active: destination === "notifications" },
        { id: "security", label: text.nav.security, description: text.nav.securityDescription, icon: Security, active: destination === "security" },
        { id: "profile", label: text.nav.profile, description: text.nav.profileDescription, icon: User, active: destination === "profile" },
      ],
    },
  ];
  const current = sections.flatMap((section) => section.items).find((item) => item.active);
  return (
    <AppShell
      className={portalWorkspaceClass}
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
          className={portalMobileHeaderClass}
          breadcrumbs={(
            <span className={portalHeaderTrailClass}>
              <strong className={portalHeaderTrailBrandClass}>{text.brand}</strong>
              <span aria-hidden="true" className={portalHeaderTrailSeparatorClass}>/</span>
              <strong className={portalHeaderTrailCurrentClass}>{current?.label}</strong>
            </span>
          )}
          actions={(
            <button
              ref={menuButton}
              type="button"
              className={portalMobileMenuButtonClass}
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
          className={portalSidebarClass}
          brand={(
            <AppSidebarBrand
              className={portalBrandClass}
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
              <Button type="button" variant="ghost" className={portalSidebarSignOutClass} onClick={onSignOut}>{text.signOut}</Button>
            </div>
          )}
        >
          <AppNavigation className={portalNavigationClass} label={text.nav.sections} sections={sections} collapsed={collapsed} onSelect={(id) => { setMobileOpen(false); onNavigate(id as Destination); }} />
        </AppSidebar>
      )}
    >
      {children}
    </AppShell>
  );
}

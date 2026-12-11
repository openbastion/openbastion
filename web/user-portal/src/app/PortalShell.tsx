import { ReactNode, useState } from "react";
import { AppNavigation, AppShell, AppSidebar, AppSidebarBrand, Button, Select, cn, skipLinkClass, type AppNavigationSection, type AppThemePreference } from "@openbastion/ui";
import { Approval, AuditTrail, ChevronLeft, SessionApproval as Decide, ChevronRight, Dashboard, PrivilegedAccess, Session, Shield, User } from "@openbastion/icons";
import { Who } from "../shared/api";
import { text } from "../shared/text";
import { LanguageSwitcher } from "../shared/i18n/LanguageSwitcher";

// The portal places its skip link out of the viewport to the left, and brings it in on focus, under the
// shared link's colours (ADR-0167, family 19; these were the portal's own .skip-link rules).
const portalSkipLinkClass = cn(skipLinkClass, "absolute left-[-9999px] [&:focus]:left-[var(--ob-space-4,1rem)] [&:focus]:top-[var(--ob-space-4,1rem)] [&:focus]:z-[10]");

export type Destination = "home" | "resources" | "requests" | "sessions" | "approvals" | "activity" | "profile";

// The portal's workspace, on the shared shell (ADR-0075 § 3.1): its own destinations, labels and
// state; the shell renders structure only. A destination appears with the lot that delivers it —
// a capability the API does not offer yet stays absent (ADR-0075 § 9).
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
  return (
    <AppShell
      collapsed={collapsed}
      skipLink={<a data-slot="skip-link" className={portalSkipLinkClass} href="#main-content">{text.skip}</a>}
      sidebar={(
        <AppSidebar
          id="portal-navigation"
          label={text.nav.label}
          collapsed={collapsed}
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
            <div className="portal-sidebar-footer">
              <span className="portal-user">{who?.username}</span>
              <LanguageSwitcher />
              <label className="portal-theme">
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
          <AppNavigation label={text.nav.sections} sections={sections} collapsed={collapsed} onSelect={(id) => onNavigate(id as Destination)} />
        </AppSidebar>
      )}
    >
      {children}
    </AppShell>
  );
}

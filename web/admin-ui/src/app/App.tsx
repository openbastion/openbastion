import { ReactNode, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { BrowserRouter, MemoryRouter, Navigate, Route, Routes, useLocation, useNavigate, useParams } from "react-router";
import { Api, claims } from "../shared/api";
import { SignedInContext } from "../shared/session";
import { Login } from "../pages/login/Login";
import { FederatedCallback } from "../pages/login/FederatedCallback";
import { Accounts } from "../pages/accounts/Accounts";
import { Overview } from "../pages/overview/Overview";
import { AuditCompliance } from "../pages/audit/AuditCompliance";
import { SecurityCenter } from "../pages/security/SecurityCenter";
import { Infrastructure, type InfrastructureView } from "../pages/infrastructure/Infrastructure";
import { Settings } from "../pages/settings/Settings";
import { Sessions } from "../pages/sessions/Sessions";
import type { View as AccountsView } from "../pages/accounts/Accounts";
import type { View as SessionsView } from "../pages/sessions/Sessions";
import type { View as AuditView } from "../pages/audit/AuditCompliance";
import type { SettingsTab } from "../pages/settings/Settings";
import { LegalNotice } from "../shared/LegalNotice";
import { AppShell } from "./AppShell";
import { Tab, openingView, routerBasename, tabAllowed, tabFromPath, tabPath, viewPath, destinations } from "./navigation";
import { CapabilityGate, NotFound, RouteBoundary, ViewGate } from "./RouteStates";
import type { TokenClaims } from "../shared/api";
import { readOperatorPreferences } from "../shared/operatorPreferences";
import { Capabilities, CapabilitiesContext, capabilitiesFrom, parseCapabilities, useCapabilities } from "../shared/capabilities";
import { LoginApprovalInbox } from "@openbastion/auth-ui";
import { useAppTranslation } from "../shared/i18n";

export function App({
  api: given,
  location = window.location,
  navigate = (u: string) => window.location.assign(u),
  initialEntries,
}: {
  api?: Api;
  location?: Location;
  navigate?: (u: string) => void;
  initialEntries?: string[];
}) {
  // ONE client for the life of the page: a default made at each render would lose the token set
  // at login, and every call after it would go out without one (found and fixed in main.tsx by
  // Bony Kiss's environment work; kept here so that the component cannot fall into it again).
  const own = useRef<Api | null>(null);
  if (!given && !own.current) own.current = new Api();
  const api = given ?? own.current!;
  const [token, setToken] = useState<string | null>(null);
  const onToken = useCallback(
    (t: string) => {
      api.setToken(t);
      setToken(t);
    },
    [api],
  );
  const signOut = useCallback(() => {
    api.setToken(null);
    setToken(null);
  }, [api]);
  const who = useMemo(() => (token ? claims(token) : null), [token]);
  // ADR-0131: the caller's capabilities, read once per token. Until they answer, and if they
  // cannot be read, gated actions are greyed (capabilitiesFrom fails closed for actions).
  const [capabilities, setCapabilities] = useState<Capabilities>(() => capabilitiesFrom("loading"));
  useEffect(() => {
    if (!token) return;
    let current = true;
    setCapabilities(capabilitiesFrom("loading"));
    api.request<unknown>("GET", "/auth/me/capabilities")
      .then((body) => { if (current) setCapabilities(capabilitiesFrom("ready", parseCapabilities(body))); })
      .catch(() => { if (current) setCapabilities(capabilitiesFrom("unavailable")); });
    return () => { current = false; };
  }, [api, token]);

  if (!token) {
    const protocol = location.pathname.startsWith("/ui/oidc/callback") ? "oidc" : location.pathname.startsWith("/ui/saml/callback") ? "saml" : null;
    if (protocol)
      return (
        <>
          <FederatedCallback api={api} onToken={onToken} location={location} protocol={protocol} />
          <LegalNotice />
        </>
      );
    return <Login api={api} onToken={onToken} navigate={navigate} />;
  }
  return (
    <Router initialEntries={initialEntries}>
      <SignedInContext.Provider value={{ api, who, signOut }}>
        <CapabilitiesContext.Provider value={capabilities}>
          <SignedInRoutes api={api} who={who} capabilities={capabilities} onSignOut={signOut} />
        </CapabilitiesContext.Provider>
      </SignedInContext.Provider>
    </Router>
  );
}

// BrowserRouter in the page (basename = Vite's BASE_URL, ADR-0137 §2); tests may give a history.
function Router({ initialEntries, children }: { initialEntries?: string[]; children: ReactNode }) {
  if (initialEntries) return <MemoryRouter initialEntries={initialEntries}>{children}</MemoryRouter>;
  return <BrowserRouter basename={routerBasename}>{children}</BrowserRouter>;
}

// The destination lives in the URL, not in React state: it can be shared, survives a reload (after
// the sign-in, which returns to the SAME address because the sign-in screen is not a route) and
// the Back/Forward buttons walk it.
function SignedInRoutes({ api, who, capabilities, onSignOut }: { api: Api; who: TokenClaims | null; capabilities: Capabilities; onSignOut: () => void }) {
  const { t } = useAppTranslation();
  const approvalText = {
    title: t("loginApproval.title"),
    description: (application: string, sourceAddress: string) => t("loginApproval.description", { application, sourceAddress }),
    numberLabel: t("loginApproval.numberLabel"),
    numberHint: t("loginApproval.numberHint"),
    approve: t("loginApproval.approve"),
    deny: t("loginApproval.deny"),
    unavailable: t("loginApproval.unavailable"),
    approved: t("loginApproval.approved"),
    denied: t("loginApproval.denied"),
  };
  const navigate = useNavigate();
  const { pathname, search } = useLocation();
  const inspectionSessionId = new URLSearchParams(search).get("inspect");
  const [sessionLookup, setSessionLookup] = useState<string | null>(null);
  const goTo = useCallback((next: Tab | "policies") => {
    if (next === "policies") {
      navigate(viewPath("accounts", "policies"));
      return;
    }
    navigate(tabPath(next));
  }, [navigate]);
  const findSession = useCallback((id: string) => {
    navigate(viewPath("sessions", "live"));
    setSessionLookup(id);
  }, [navigate]);
  const clearSessionLookup = useCallback(() => setSessionLookup(null), []);
  const openSessionInspection = useCallback((sessionId: string) => {
    const params = new URLSearchParams(search);
    params.set("inspect", sessionId);
    navigate({ pathname, search: `?${params.toString()}` });
  }, [navigate, pathname, search]);
  const closeSessionInspection = useCallback(() => {
    const params = new URLSearchParams(search);
    params.delete("inspect");
    const query = params.toString();
    navigate({ pathname, search: query ? `?${query}` : "" }, { replace: true });
  }, [navigate, pathname, search]);

  // ADR-0137 §4: the tabs of Accès privilégiés, Sessions and Audit & conformité are sub-routes;
  // the tab shown is the address, and choosing one navigates.
  // A tab fires its change on press AND on focus, before the router has re-rendered: only an address
  // other than the last one asked for is a history entry.
  const requested = useRef(pathname);
  requested.current = pathname;
  const toView = (tab: Tab) => (view: string) => {
    const to = viewPath(tab, view);
    if (to === requested.current) return;
    requested.current = to;
    navigate(to);
  };
  const screens: Record<Tab, (view?: string) => ReactNode> = {
    overview: () => <Overview onNavigate={goTo} />,
    accounts: (view) => <Accounts onNavigate={goTo} view={view as AccountsView} onViewChange={toView("accounts")} />,
    sessions: (view) => <Sessions
      requestedSessionId={sessionLookup}
      onSessionLookupComplete={clearSessionLookup}
      inspectionSessionId={view === "live" ? inspectionSessionId : null}
      onInspectSession={openSessionInspection}
      onCloseInspection={closeSessionInspection}
      view={view as SessionsView}
      onViewChange={toView("sessions")}
    />,
    infrastructure: (view) => <Infrastructure onNavigate={goTo} view={view as InfrastructureView} onViewChange={toView("infrastructure")} />,
    security: (view) => <AuditCompliance onNavigate={goTo} view={view as AuditView} onViewChange={toView("security")} />,
    posture: () => <SecurityCenter />,
    settings: (view) => <Settings view={view as SettingsTab} onViewChange={toView("settings")} />,
  };
  // The stored default screen opens at "/"; one the caller may not see falls back to the overview.
  const defaultTab = readOperatorPreferences().defaultTab;
  const landing = tabAllowed(capabilities, defaultTab) ? defaultTab : "overview";

  return (
    <AppShell
      who={who}
      tab={tabFromPath(pathname) ?? null}
      onTab={goTo}
      onDefaultTabChange={goTo}
      onSignOut={onSignOut}
      onFindSession={findSession}
    >
      <LoginApprovalInbox api={api} text={approvalText} />
      <Routes>
        <Route path="/" element={<Navigate to={tabPath(landing)} replace />} />
        {destinations.map((destination) =>
          destination.views ? (
            [
              <Route key={destination.id} path={destination.path} element={<OpeningView tab={destination.id} />} />,
              <Route
                key={`${destination.id}/view`}
                path={`${destination.path}/:view`}
                element={<RouteBoundary routeKey={pathname}><ViewRoute tab={destination.id} render={screens[destination.id]} /></RouteBoundary>}
              />,
            ]
          ) : (
            <Route
              key={destination.id}
              path={destination.path}
              element={<RouteBoundary routeKey={pathname}><CapabilityGate tab={destination.id}>{screens[destination.id]()}</CapabilityGate></RouteBoundary>}
            />
          ),
        )}
        <Route path="*" element={<RouteBoundary routeKey={pathname}><NotFound /></RouteBoundary>} />
      </Routes>
    </AppShell>
  );
}

// `/access` alone: the first of its views that serves the caller, once their capabilities are known.
function OpeningView({ tab }: { tab: Tab }) {
  const { t } = useAppTranslation();
  const capabilities = useCapabilities();
  if (capabilities.status === "loading") return <p role="status">{t("common.loading")}</p>;
  return <CapabilityGate tab={tab}><Navigate to={viewPath(tab, openingView(tab, capabilities))} replace /></CapabilityGate>;
}

// `/access/:view`, `/sessions/:view`, `/audit/:view`: the destination's gate, then the tab's.
function ViewRoute({ tab, render }: { tab: Tab; render: (view?: string) => ReactNode }) {
  const { view } = useParams();
  return (
    <CapabilityGate tab={tab}>
      <ViewGate tab={tab} view={view}>{render(view)}</ViewGate>
    </CapabilityGate>
  );
}

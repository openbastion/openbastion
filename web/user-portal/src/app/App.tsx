import { lazy, Suspense, useMemo, useState } from "react";
import { BrowserRouter, MemoryRouter, Navigate, Route, Routes, useLocation, useNavigate, useParams } from "react-router";
import { useAppTheme, type AppThemePreference } from "@openbastion/ui";
import { Api, who as whoOf } from "../shared/api";
import { text } from "../shared/text";
import { LoginApprovalInbox } from "@openbastion/auth-ui";
import { useLanguage } from "../shared/i18n/language";
import { Login } from "../pages/login/Login";
import { FederatedCallback } from "../pages/login/FederatedCallback";
import { Home } from "../pages/home/Home";
import { Resources } from "../pages/resources/Resources";
import { ResourceDetail } from "../pages/resources/ResourceDetail";
import { useCatalogue } from "../pages/resources/useCatalogue";
import { Sessions } from "../pages/sessions/Sessions";
import { terminalPath, workbenchPath } from "../pages/sessions/sessions";
import { SessionDetail } from "../pages/sessions/SessionDetail";
import { Requests } from "../pages/requests/Requests";
import { RequestDetail } from "../pages/requests/RequestDetail";
import { Approvals } from "../pages/approvals/Approvals";
import { Activity } from "../pages/activity/Activity";
import { Notifications } from "../pages/notifications/Notifications";
import { Security } from "../pages/security/Security";
import { SecurityMfa } from "../pages/security/SecurityMfa";
import { SecurityDevices } from "../pages/security/SecurityDevices";
import { Profile } from "../pages/profile/Profile";
import { Destination, PortalShell } from "./PortalShell";
import { readTheme, storeTheme } from "./theme";
import { ScreenWorkspaceProvider } from "./ScreenWorkspace";
import { OpenTerminals, TerminalWorkspaceProvider } from "./TerminalWorkspace";

const TerminalView = lazy(() => import("../pages/sessions/TerminalView").then((module) => ({ default: module.TerminalView })));
const SFTPExplorer = lazy(() => import("../pages/sessions/SFTPExplorer").then((module) => ({ default: module.SFTPExplorer })));

const WorkbenchView = lazy(() => import("../pages/sessions/WorkbenchView").then((module) => ({ default: module.WorkbenchView })));

const callbackPaths: Readonly<Record<string, "oidc" | "saml">> = { "/oidc/callback": "oidc", "/saml/callback": "saml" };
const webTerminalEnabled = import.meta.env.VITE_OPENBASTION_WEB_TERMINAL === "true";
const webSFTPEnabled = import.meta.env.VITE_OPENBASTION_WEB_SFTP === "true";
const pageRoutes: ReadonlyArray<{ path: string; destination: Destination }> = [
  { path: "/", destination: "home" },
  { path: "/resources", destination: "resources" },
  { path: "/requests", destination: "requests" },
  { path: "/sessions", destination: "sessions" },
  { path: "/approvals", destination: "approvals" },
  { path: "/activity", destination: "activity" },
  { path: "/notifications", destination: "notifications" },
  { path: "/security", destination: "security" },
  { path: "/profile", destination: "profile" },
];


function PortalPage({ api, destination, who, theme, onTheme, onSignOut, onNavigate, onTerminal, children }: {
  api: Api;
  destination: Destination;
  who: ReturnType<typeof whoOf>;
  theme: AppThemePreference;
  onTheme: (theme: AppThemePreference) => void;
  onSignOut: () => void;
  onNavigate: (destination: Destination) => void;
  // Absent on the page of the terminals itself.
  onTerminal?: (sessionId: string) => void;
  children: React.ReactNode;
}) {
  return <PortalShell who={who} destination={destination} onNavigate={onNavigate} theme={theme} onTheme={onTheme} onSignOut={onSignOut}><LoginApprovalInbox api={api} text={text.auth.loginApproval} />{onTerminal ? <OpenTerminals onReturn={onTerminal} /> : null}{children}</PortalShell>;
}

function TerminalRoute({ api, requester, accountNames }: { api: Api; requester: string; accountNames: ReadonlyMap<string, string> }) {
  const { sessionId } = useParams();
  const navigate = useNavigate();
  return sessionId ? <Suspense fallback={<p role="status">{text.terminal.connecting}</p>}><TerminalView api={api} sessionId={sessionId} requester={requester} accountNames={accountNames} protocols={webTerminalEnabled ? ["ssh", "kubernetes"] : ["kubernetes"]} onShow={(id) => navigate(terminalPath(id))} onClose={() => navigate("/sessions")} /></Suspense> : <Navigate to="/sessions" replace />;
}

function SFTPRoute({ api }: { api: Api }) {
  const { sessionId } = useParams();
  const navigate = useNavigate();
  return sessionId ? <Suspense fallback={<p role="status">{text.sftp.connecting}</p>}><SFTPExplorer api={api} sessionId={sessionId} onClose={() => navigate("/sessions")} /></Suspense> : <Navigate to="/sessions" replace />;
}

function WorkbenchRoute({ api, requester, accountNames }: { api: Api; requester: string; accountNames: ReadonlyMap<string, string> }) {
  const { sessionId } = useParams();
  const navigate = useNavigate();
  return sessionId ? <Suspense fallback={<p role="status">{text.workbench.loading}</p>}><WorkbenchView api={api} sessionId={sessionId} requester={requester} accountNames={accountNames} onClose={() => navigate("/sessions")} /></Suspense> : <Navigate to="/sessions" replace />;
}

export function AppRouter({ api, navigate: externalNavigate }: { api: Api; navigate?: (url: string) => void }) {
  const [token, setToken] = useState<string | null>(null);
  const [theme, setTheme] = useState<AppThemePreference>(readTheme);
  const location = useLocation();
  const routerNavigate = useNavigate();
  // Subscribing at the application boundary makes every screen re-render when its locale changes.
  useLanguage();
  useAppTheme({ theme, density: "comfortable" });
  const who = useMemo(() => (token ? whoOf(token) : null), [token]);
  const { catalogue, reload } = useCatalogue(api, token);
  const accountNames = useMemo(() => new Map(catalogue.status === "ready" ? catalogue.accounts.map((a) => [a.id, a.name] as const).filter(([, n]) => n !== "") : []), [catalogue]);

  // The token lives in memory only, so a page opened by its own URL always passes through the
  // sign-in form. The address the visitor asked for is kept and restored: a shared link to a
  // resource, a request or a session opens that page, not the home screen (ADR-0137).
  const signIn = (value: string) => {
    api.setToken(value);
    setToken(value);
    const asked = location.pathname in callbackPaths || location.pathname === "" ? "/" : location.pathname;
    routerNavigate(asked, { replace: true });
  };
  const signOut = () => {
    api.setToken(null);
    setToken(null);
    routerNavigate("/", { replace: true });
  };
  const chooseTheme = (value: AppThemePreference) => { storeTheme(value); setTheme(value); };
  const onNavigate = (destination: Destination) => {
    const route = pageRoutes.find((candidate) => candidate.destination === destination);
    if (route) routerNavigate(route.path);
  };

  if (!token) {
    const protocol = callbackPaths[location.pathname];
    if (protocol) {
      return <FederatedCallback api={api} onToken={signIn} location={location} protocol={protocol} />;
    }
    return <Login api={api} onToken={signIn} navigate={externalNavigate} />;
  }

  const openTerminal = (sessionId: string) => routerNavigate(terminalPath(sessionId));
  const frame = (destination: Destination, children: React.ReactNode, terminals = false) => (
    <PortalPage api={api} destination={destination} who={who} theme={theme} onTheme={chooseTheme} onSignOut={signOut} onNavigate={onNavigate} onTerminal={terminals ? undefined : openTerminal}>{children}</PortalPage>
  );

  const pageElements: Record<Destination, React.ReactNode> = {
    home: <Home api={api} who={who} catalogue={catalogue} accountNames={accountNames} onResources={() => onNavigate("resources")} onSignOut={signOut} />,
    resources: who ? <Resources api={api} requester={who.sub} catalogue={catalogue} onReload={reload} onSignOut={signOut} /> : <Navigate to="/" replace />,
    requests: who ? <Requests api={api} requester={who.sub} catalogue={catalogue} onSignOut={signOut} onSessions={() => onNavigate("sessions")} /> : <Navigate to="/" replace />,
    approvals: who ? <Approvals api={api} me={who.sub} onSignOut={signOut} /> : <Navigate to="/" replace />,
    activity: <Activity api={api} onSignOut={signOut} />,
    notifications: who ? <Notifications api={api} requester={who.sub} accountNames={accountNames} onSignOut={signOut} /> : <Navigate to="/" replace />,
    security: who ? <Security api={api} me={who.sub} onSignOut={signOut} /> : <Navigate to="/" replace />,
    profile: who ? <Profile api={api} me={who.sub} onSignOut={signOut} /> : <Navigate to="/" replace />,
    sessions: who ? <Sessions api={api} requester={who.sub} accountNames={accountNames} onSignOut={signOut} onOpenTerminal={openTerminal} terminalEnabled={webTerminalEnabled} onOpenSFTP={(id) => routerNavigate(`/sessions/${encodeURIComponent(id)}/sftp`)} sftpEnabled={webSFTPEnabled} onOpenWorkbench={(id) => routerNavigate(workbenchPath(id))} onOpenDetail={(id) => routerNavigate(`/sessions/${encodeURIComponent(id)}`)} /> : <Navigate to="/" replace />,
  };

  return (
    <ScreenWorkspaceProvider api={api}>
    <TerminalWorkspaceProvider api={api} requester={who?.sub ?? ""}>
      <Routes>
        {pageRoutes.map(({ path, destination }) => (
          <Route key={path} path={path} element={frame(destination, pageElements[destination])} />
        ))}
        {/* The objects of the portal have their own addresses (ADR-0137, ADR-0183): a resource, a
            request, a session, and the two security screens. Each keeps its section in the trail. */}
        <Route path="/resources/:resourceId" element={who ? frame("resources", <ResourceDetail api={api} requester={who.sub} catalogue={catalogue} onSignOut={signOut} onBack={() => routerNavigate("/resources")} />) : <Navigate to="/" replace />} />
        <Route path="/requests/:requestId" element={who ? frame("requests", <RequestDetail api={api} requester={who.sub} accountNames={accountNames} onSignOut={signOut} onBack={() => routerNavigate("/requests")} onSessions={() => routerNavigate("/sessions")} />) : <Navigate to="/" replace />} />
        <Route path="/security/mfa" element={who ? frame("security", <SecurityMfa api={api} me={who.sub} onSignOut={signOut} />) : <Navigate to="/" replace />} />
        <Route path="/security/devices" element={who ? frame("security", <SecurityDevices api={api} onSignOut={signOut} />) : <Navigate to="/" replace />} />
        {/* Always there: a shell in a pod has no other way in (ADR-0238). The option hides the SSH one, and the Gateway decides on both. */}
        <Route path="/sessions/:sessionId/terminal" element={who ? frame("sessions", <TerminalRoute api={api} requester={who.sub} accountNames={accountNames} />, true) : <Navigate to="/" replace />} />
        {webSFTPEnabled ? <Route path="/sessions/:sessionId/sftp" element={frame("sessions", <SFTPRoute api={api} />)} /> : null}
        <Route path="/sessions/:sessionId/workbench" element={who ? frame("sessions", <WorkbenchRoute api={api} requester={who.sub} accountNames={accountNames} />) : <Navigate to="/" replace />} />
        <Route path="/sessions/:sessionId" element={who ? frame("sessions", <SessionDetail api={api} requester={who.sub} accountNames={accountNames} onSignOut={signOut} onBack={() => routerNavigate("/sessions")} onSessions={() => routerNavigate("/sessions")} />) : <Navigate to="/" replace />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </TerminalWorkspaceProvider>
    </ScreenWorkspaceProvider>
  );
}

// Tests use a memory router; the deployed portal uses BrowserRouter and real, shareable URLs.
export function App({ api, location = window.location, navigate }: { api: Api; location?: Location; navigate?: (url: string) => void }) {
  const pathname = location.pathname.replace(/^\/portal(?=\/|$)/, "") || "/";
  return <MemoryRouter initialEntries={[`${pathname}${location.search ?? ""}${location.hash ?? ""}`]}><AppRouter api={api} navigate={navigate} /></MemoryRouter>;
}

export function BrowserApp({ api }: { api: Api }) {
  return <BrowserRouter basename="/portal"><AppRouter api={api} /></BrowserRouter>;
}

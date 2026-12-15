import { lazy, Suspense, useMemo, useState } from "react";
import { BrowserRouter, MemoryRouter, Navigate, Route, Routes, useLocation, useNavigate, useParams } from "react-router";
import { useAppTheme, type AppThemePreference } from "@openbastion/ui";
import { Api, who as whoOf } from "../shared/api";
import { text } from "../shared/text";
import { LoginApprovalInbox } from "@openbastion/auth-ui";
import { useLanguage } from "../shared/i18n/language";
import { Login } from "../pages/login/Login";
import { OidcCallback } from "../pages/login/OidcCallback";
import { Home } from "../pages/home/Home";
import { Resources } from "../pages/resources/Resources";
import { useCatalogue } from "../pages/resources/useCatalogue";
import { Sessions } from "../pages/sessions/Sessions";
import { Requests } from "../pages/requests/Requests";
import { Approvals } from "../pages/approvals/Approvals";
import { Activity } from "../pages/activity/Activity";
import { Profile } from "../pages/profile/Profile";
import { Destination, PortalShell } from "./PortalShell";
import { readTheme, storeTheme } from "./theme";
import { ScreenWorkspaceProvider } from "./ScreenWorkspace";

const TerminalView = lazy(() => import("../pages/sessions/TerminalView").then((module) => ({ default: module.TerminalView })));
const SFTPExplorer = lazy(() => import("../pages/sessions/SFTPExplorer").then((module) => ({ default: module.SFTPExplorer })));

const oidcCallbackPath = "/oidc/callback";
const webTerminalEnabled = import.meta.env.VITE_OPENBASTION_WEB_TERMINAL === "true";
const webSFTPEnabled = import.meta.env.VITE_OPENBASTION_WEB_SFTP === "true";
const pageRoutes: ReadonlyArray<{ path: string; destination: Destination }> = [
  { path: "/", destination: "home" },
  { path: "/resources", destination: "resources" },
  { path: "/requests", destination: "requests" },
  { path: "/sessions", destination: "sessions" },
  { path: "/approvals", destination: "approvals" },
  { path: "/activity", destination: "activity" },
  { path: "/profile", destination: "profile" },
];

function PortalPage({ api, destination, who, theme, onTheme, onSignOut, onNavigate, children }: {
  api: Api;
  destination: Destination;
  who: ReturnType<typeof whoOf>;
  theme: AppThemePreference;
  onTheme: (theme: AppThemePreference) => void;
  onSignOut: () => void;
  onNavigate: (destination: Destination) => void;
  children: React.ReactNode;
}) {
  return <PortalShell who={who} destination={destination} onNavigate={onNavigate} theme={theme} onTheme={onTheme} onSignOut={onSignOut}><LoginApprovalInbox api={api} text={text.auth.loginApproval} />{children}</PortalShell>;
}

function TerminalRoute({ api }: { api: Api }) {
  const { sessionId } = useParams();
  const navigate = useNavigate();
  return sessionId ? <Suspense fallback={<p role="status">{text.terminal.connecting}</p>}><TerminalView api={api} sessionId={sessionId} onClose={() => navigate("/sessions")} /></Suspense> : <Navigate to="/sessions" replace />;
}

function SFTPRoute({ api }: { api: Api }) {
  const { sessionId } = useParams();
  const navigate = useNavigate();
  return sessionId ? <Suspense fallback={<p role="status">{text.sftp.connecting}</p>}><SFTPExplorer api={api} sessionId={sessionId} onClose={() => navigate("/sessions")} /></Suspense> : <Navigate to="/sessions" replace />;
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

  const signIn = (value: string) => {
    api.setToken(value);
    setToken(value);
    routerNavigate("/", { replace: true });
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
    if (location.pathname === oidcCallbackPath) {
      return <OidcCallback api={api} onToken={signIn} location={location} />;
    }
    return <Login api={api} onToken={signIn} navigate={externalNavigate} />;
  }

  const frame = (destination: Destination, children: React.ReactNode) => (
    <PortalPage api={api} destination={destination} who={who} theme={theme} onTheme={chooseTheme} onSignOut={signOut} onNavigate={onNavigate}>{children}</PortalPage>
  );

  const pageElements: Record<Destination, React.ReactNode> = {
    home: <Home api={api} who={who} catalogue={catalogue} accountNames={accountNames} onResources={() => onNavigate("resources")} onSignOut={signOut} />,
    resources: who ? <Resources api={api} requester={who.sub} catalogue={catalogue} onReload={reload} onSignOut={signOut} /> : <Navigate to="/" replace />,
    requests: who ? <Requests api={api} requester={who.sub} catalogue={catalogue} onSignOut={signOut} onSessions={() => onNavigate("sessions")} /> : <Navigate to="/" replace />,
    approvals: who ? <Approvals api={api} me={who.sub} onSignOut={signOut} /> : <Navigate to="/" replace />,
    activity: <Activity api={api} onSignOut={signOut} />,
    profile: who ? <Profile api={api} me={who.sub} onSignOut={signOut} /> : <Navigate to="/" replace />,
    sessions: who ? <Sessions api={api} requester={who.sub} accountNames={accountNames} onSignOut={signOut} onOpenTerminal={(id) => routerNavigate(`/sessions/${encodeURIComponent(id)}/terminal`)} terminalEnabled={webTerminalEnabled} onOpenSFTP={(id) => routerNavigate(`/sessions/${encodeURIComponent(id)}/sftp`)} sftpEnabled={webSFTPEnabled} /> : <Navigate to="/" replace />,
  };

  return (
    <ScreenWorkspaceProvider api={api}>
      <Routes>
        {pageRoutes.map(({ path, destination }) => (
          <Route key={path} path={path} element={frame(destination, pageElements[destination])} />
        ))}
        {webTerminalEnabled ? <Route path="/sessions/:sessionId/terminal" element={frame("sessions", <TerminalRoute api={api} />)} /> : null}
        {webSFTPEnabled ? <Route path="/sessions/:sessionId/sftp" element={frame("sessions", <SFTPRoute api={api} />)} /> : null}
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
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

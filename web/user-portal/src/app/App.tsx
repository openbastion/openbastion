import { useMemo, useState } from "react";
import { useAppTheme, type AppThemePreference } from "@openbastion/ui";
import { Api, who as whoOf } from "../shared/api";
import { Login } from "../features/login/Login";
import { Home } from "../features/home/Home";
import { Resources } from "../features/resources/Resources";
import { useCatalogue } from "../features/resources/useCatalogue";
import { Sessions } from "../features/sessions/Sessions";
import { Requests } from "../features/requests/Requests";
import { Approvals } from "../features/approvals/Approvals";
import { Activity } from "../features/activity/Activity";
import { Profile } from "../features/profile/Profile";
import { Destination, PortalShell } from "./PortalShell";
import { readTheme, storeTheme } from "./theme";

// The User Portal (ADR-0075): the token lives in this component's memory and in the one client of
// the page, nowhere else — a reload signs out. No router yet (ADR-0075 § 1: a router is decided on
// its own); the destination is held in state. The catalogue (GET /me/accounts) is read once per
// sign-in and shared by the home's summary and the resources page.
export function App({ api }: { api: Api }) {
  const [token, setToken] = useState<string | null>(null);
  const [destination, setDestination] = useState<Destination>("home");
  const [theme, setTheme] = useState<AppThemePreference>(readTheme);
  useAppTheme({ theme, density: "comfortable" });
  const who = useMemo(() => (token ? whoOf(token) : null), [token]);
  const { catalogue, reload } = useCatalogue(api, token);
  // Account names for the sessions page, from the catalogue when it was read: a label, not a right.
  const accountNames = useMemo(() => new Map(catalogue.status === "ready" ? catalogue.accounts.map((a) => [a.id, a.name] as const).filter(([, n]) => n !== "") : []), [catalogue]);

  const signIn = (t: string) => { api.setToken(t); setToken(t); };
  const signOut = () => { api.setToken(null); setToken(null); setDestination("home"); };
  const chooseTheme = (t: AppThemePreference) => { storeTheme(t); setTheme(t); };

  if (!token) return <Login api={api} onToken={signIn} />;
  return (
    <PortalShell who={who} destination={destination} onNavigate={setDestination} theme={theme} onTheme={chooseTheme} onSignOut={signOut}>
      {destination === "home" ? <Home who={who} catalogue={catalogue} onResources={() => setDestination("resources")} onSignOut={signOut} /> : null}
      {destination === "resources" ? <Resources catalogue={catalogue} onReload={reload} onSignOut={signOut} /> : null}
      {destination === "requests" && who ? <Requests api={api} requester={who.sub} catalogue={catalogue} onSignOut={signOut} onSessions={() => setDestination("sessions")} /> : null}
      {destination === "approvals" && who ? <Approvals api={api} me={who.sub} onSignOut={signOut} /> : null}
      {destination === "activity" ? <Activity api={api} onSignOut={signOut} /> : null}
      {destination === "profile" && who ? <Profile api={api} me={who.sub} onSignOut={signOut} /> : null}
      {destination === "sessions" && who ? <Sessions api={api} requester={who.sub} accountNames={accountNames} onSignOut={signOut} /> : null}
    </PortalShell>
  );
}

import { useMemo, useState } from "react";
import { useAppTheme, type AppThemePreference } from "@openbastion/ui";
import { Api, who as whoOf } from "../shared/api";
import { Login } from "../features/login/Login";
import { Home } from "../features/home/Home";
import { Destination, PortalShell } from "./PortalShell";
import { readTheme, storeTheme } from "./theme";

// The User Portal (ADR-0075): the token lives in this component's memory and in the one client of
// the page, nowhere else — a reload signs out. No router yet (ADR-0075 § 1: a router is decided on
// its own); one destination, held in state.
export function App({ api }: { api: Api }) {
  const [token, setToken] = useState<string | null>(null);
  const [destination, setDestination] = useState<Destination>("home");
  const [theme, setTheme] = useState<AppThemePreference>(readTheme);
  useAppTheme({ theme, density: "comfortable" });
  const who = useMemo(() => (token ? whoOf(token) : null), [token]);

  const signIn = (t: string) => { api.setToken(t); setToken(t); };
  const signOut = () => { api.setToken(null); setToken(null); setDestination("home"); };
  const chooseTheme = (t: AppThemePreference) => { storeTheme(t); setTheme(t); };

  if (!token) return <Login api={api} onToken={signIn} />;
  return (
    <PortalShell who={who} destination={destination} onNavigate={setDestination} theme={theme} onTheme={chooseTheme} onSignOut={signOut}>
      {destination === "home" ? <Home who={who} /> : null}
    </PortalShell>
  );
}

import { useCallback, useEffect, useRef, useState } from "react";
import {
  AppBreadcrumbs,
  AppHeader,
  AppMobileNavigation,
  AppNavigation,
  AppShell,
  AppSidebar,
  AppSidebarBrand,
  AppSidebarFooter,
  Button,
  skipLinkClass,
  type AppNavigationSection,
} from "@openbastion/ui";
import { ChevronLeft, ChevronRight, Menu, Moon, Sun } from "@openbastion/icons";
import { GROUP_LABELS, ROUTES, hashFor, routeFromHash, routeOf, type RouteId } from "./routes";
import { SimulatedBanner } from "./components/SimulatedBanner";
import { SessionsScreen } from "./screens/SessionsScreen";
import { ScreenToolbarScreen } from "./screens/ScreenToolbarScreen";
import { ShadowingScreen } from "./screens/ShadowingScreen";
import { ClipboardScreen } from "./screens/ClipboardScreen";
import { TransfersScreen } from "./screens/TransfersScreen";
import { ReplayScreen } from "./screens/ReplayScreen";
import { StepUpMfaScreen } from "./screens/StepUpMfaScreen";
import { ApprovalScreen } from "./screens/ApprovalScreen";

type Theme = "light" | "dark";
type Density = "comfortable" | "compact";

function initialTheme(): Theme {
  return document.documentElement.dataset.theme === "dark" ? "dark" : "light";
}

function initialDensity(): Density {
  return document.documentElement.dataset.density === "compact" ? "compact" : "comfortable";
}

export function App() {
  const [route, setRoute] = useState<RouteId>(() => routeFromHash(window.location.hash));
  const [theme, setTheme] = useState<Theme>(initialTheme);
  const [density, setDensity] = useState<Density>(initialDensity);
  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);
  const [mobileOpen, setMobileOpen] = useState(false);
  const sidebarRef = useRef<HTMLElement>(null);
  const menuButton = useRef<HTMLButtonElement>(null);
  const mainRef = useRef<HTMLElement>(null);

  useEffect(() => {
    const onHash = () => setRoute(routeFromHash(window.location.hash));
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    window.localStorage.setItem("ob-prototype-theme", theme);
  }, [theme]);

  useEffect(() => {
    document.documentElement.dataset.density = density;
    window.localStorage.setItem("ob-prototype-density", density);
  }, [density]);

  const navigate = useCallback((id: RouteId) => {
    setMobileOpen(false);
    if (routeFromHash(window.location.hash) === id) {
      setRoute(id);
      return;
    }
    window.location.hash = hashFor(id);
  }, []);

  // The main landmark takes the focus after a navigation, as in the Admin UI shell.
  useEffect(() => {
    mainRef.current?.focus();
  }, [route]);

  const current = routeOf(route);

  const sections: AppNavigationSection[] = (["sessions", "securite"] as const).map((group) => ({
    id: group,
    label: GROUP_LABELS[group],
    items: ROUTES.filter((item) => item.group === group).map((item) => ({
      id: item.id,
      label: item.label,
      description: item.description,
      icon: item.icon,
      active: route === item.id,
    })),
  }));

  function renderScreen() {
    switch (route) {
      case "sessions":
        return <SessionsScreen key="sessions" onNavigate={navigate} />;
      case "inspection":
        return <SessionsScreen key="inspection" onNavigate={navigate} initialDrawerOpen />;
      case "toolbar":
        return <ScreenToolbarScreen onNavigate={navigate} />;
      case "shadowing":
        return <ShadowingScreen onNavigate={navigate} />;
      case "clipboard":
        return <ClipboardScreen />;
      case "transfers":
        return <TransfersScreen />;
      case "replay":
        return <ReplayScreen onNavigate={navigate} />;
      case "step-up":
        return <StepUpMfaScreen />;
      case "approval":
        return <ApprovalScreen />;
    }
  }

  return (
    <AppShell
      collapsed={sidebarCollapsed}
      mobileOpen={mobileOpen}
      mainRef={mainRef}
      skipLink={
        <a data-slot="skip-link" className={skipLinkClass} href="#main-content" inert={mobileOpen}>
          Aller au contenu
        </a>
      }
      mobileBehavior={
        <AppMobileNavigation
          open={mobileOpen}
          onClose={() => setMobileOpen(false)}
          containerRef={sidebarRef}
          returnFocusRef={menuButton}
          excludeSelector='[data-slot="sidebar-collapse-toggle"]'
        />
      }
      banner={<SimulatedBanner />}
      sidebar={
        <AppSidebar
          ref={sidebarRef}
          label="Navigation de la maquette"
          collapsed={sidebarCollapsed}
          mobileOpen={mobileOpen}
          brand={
            <AppSidebarBrand
              name="OpenBastion"
              tagline="MAQUETTE INTERACTIVE"
              collapsed={sidebarCollapsed}
              expandLabel="Déplier la navigation"
              collapseLabel="Replier la navigation"
              controlsId="prototype-navigation"
              expandIcon={<ChevronRight size={16} />}
              collapseIcon={<ChevronLeft size={16} />}
              onToggleCollapse={() => setSidebarCollapsed((collapsed) => !collapsed)}
            />
          }
          footer={<AppSidebarFooter title="Mode maquette" detail="Données simulées · aucun appel réseau" />}
        >
          <AppNavigation
            label="Écrans de la maquette"
            sections={sections}
            collapsed={sidebarCollapsed}
            onSelect={(id) => navigate(id as RouteId)}
          />
        </AppSidebar>
      }
      header={
        <AppHeader
          inert={mobileOpen}
          breadcrumbs={
            <AppBreadcrumbs items={[{ label: "Maquette interactive" }, { label: current.label }]} />
          }
          actions={
            <>
              <Button
                variant="secondary"
                onClick={() => setTheme((value) => (value === "light" ? "dark" : "light"))}
                aria-label={theme === "light" ? "Passer au thème sombre" : "Passer au thème clair"}
                title={theme === "light" ? "Thème sombre" : "Thème clair"}
              >
                {theme === "light" ? <Moon size={16} /> : <Sun size={16} />}
                <span className="hidden sm:inline">{theme === "light" ? "Sombre" : "Clair"}</span>
              </Button>
              <Button
                variant="secondary"
                onClick={() => setDensity((value) => (value === "comfortable" ? "compact" : "comfortable"))}
                aria-label={density === "comfortable" ? "Passer en densité compacte" : "Passer en densité confortable"}
                title="Densité"
              >
                {density === "comfortable" ? "Compacte" : "Confortable"}
              </Button>
              <Button
                ref={menuButton}
                variant="icon"
                className="hidden [@media(max-width:760px)]:inline-flex"
                aria-label={mobileOpen ? "Fermer la navigation" : "Ouvrir la navigation"}
                aria-expanded={mobileOpen}
                aria-controls="prototype-navigation"
                onClick={() => setMobileOpen((open) => !open)}
              >
                <Menu size={18} />
              </Button>
            </>
          }
        />
      }
    >
      {renderScreen()}
    </AppShell>
  );
}

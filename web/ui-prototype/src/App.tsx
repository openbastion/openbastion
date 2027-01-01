import { useCallback, useEffect, useRef, useState } from "react";
import { Button, cx } from "./design/ui";
import { ChevronLeft, ChevronRight, Close, Logo, Menu, Moon, Sun } from "./design/icons";
import {
  GROUP_LABELS,
  ROUTES,
  chapterOf,
  hashFor,
  routeFromHash,
  routeOf,
  type RouteGroup,
  type RouteId,
} from "./routes";
import { SimulatedBanner } from "./components/SimulatedBanner";
import { SessionsScreen } from "./screens/SessionsScreen";
import { ScreenToolbarScreen } from "./screens/ScreenToolbarScreen";
import { ShadowingScreen } from "./screens/ShadowingScreen";
import { ClipboardScreen } from "./screens/ClipboardScreen";
import { TransfersScreen } from "./screens/TransfersScreen";
import { ReplayScreen } from "./screens/ReplayScreen";
import { StepUpMfaScreen } from "./screens/StepUpMfaScreen";
import { ApprovalScreen } from "./screens/ApprovalScreen";
import { OverviewScreen } from "./screens/OverviewScreen";
import { InventoryScreen } from "./screens/InventoryScreen";
import { IdentitiesScreen } from "./screens/IdentitiesScreen";
import { PoliciesScreen } from "./screens/PoliciesScreen";
import { AuditScreen } from "./screens/AuditScreen";
import { PortalScreen } from "./screens/PortalScreen";
import { AccessRequestsScreen } from "./screens/AccessRequestsScreen";
import { ProfileScreen } from "./screens/ProfileScreen";
import { NexusSshScreen } from "./screens/NexusSshScreen";
import { NexusRdpScreen } from "./screens/NexusRdpScreen";
import { TenantModelScreen } from "./screens/TenantModelScreen";
import { TenantIsolationScreen } from "./screens/TenantIsolationScreen";
import { OpsReadinessScreen } from "./screens/OpsReadinessScreen";

type Theme = "light" | "dark";
type Density = "comfortable" | "compact";

const GROUPS: RouteGroup[] = ["sessions", "securite", "pilotage", "portail"];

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
  const [mobileOpen, setMobileOpen] = useState(false);
  const menuButton = useRef<HTMLButtonElement>(null);
  const railClose = useRef<HTMLButtonElement>(null);
  const railRef = useRef<HTMLElement>(null);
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

  useEffect(() => {
    if (!mobileOpen) return;
    railClose.current?.focus();
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        setMobileOpen(false);
        menuButton.current?.focus();
        return;
      }
      if (event.key !== "Tab") return;
      const focusable = railRef.current?.querySelectorAll<HTMLElement>(
        'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
      );
      if (!focusable?.length) {
        event.preventDefault();
        railClose.current?.focus();
        return;
      }
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      if (event.shiftKey && (document.activeElement === first || !railRef.current?.contains(document.activeElement))) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && (document.activeElement === last || !railRef.current?.contains(document.activeElement))) {
        event.preventDefault();
        first.focus();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [mobileOpen]);

  const navigate = useCallback((id: RouteId) => {
    setMobileOpen(false);
    if (mobileOpen) menuButton.current?.focus();
    if (routeFromHash(window.location.hash) === id) {
      setRoute(id);
      return;
    }
    window.location.hash = hashFor(id);
  }, [mobileOpen]);

  // Le repère principal prend le focus après une navigation, comme dans l'Admin UI.
  useEffect(() => {
    mainRef.current?.focus({ preventScroll: true });
  }, [route]);

  const current = routeOf(route);
  useEffect(() => {
    document.title = `${current.label} · OpenBastion — Atelier`;
  }, [current.label]);

  const index = ROUTES.findIndex((item) => item.id === route);
  const previous = ROUTES[index - 1];
  const next = ROUTES[index + 1];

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
      case "overview":
        return <OverviewScreen onNavigate={navigate} />;
      case "inventory":
        return <InventoryScreen />;
      case "identities":
        return <IdentitiesScreen onNavigate={navigate} />;
      case "policies":
        return <PoliciesScreen />;
      case "audit":
        return <AuditScreen />;
      case "portal":
        return <PortalScreen />;
      case "requests":
        return <AccessRequestsScreen />;
      case "profile":
        return <ProfileScreen />;
      case "nexus-ssh":
        return <NexusSshScreen />;
      case "nexus-rdp":
        return <NexusRdpScreen />;
      case "tenant-model":
        return <TenantModelScreen />;
      case "tenant-isolation":
        return <TenantIsolationScreen />;
      case "ops-readiness":
        return <OpsReadinessScreen />;
    }
  }

  return (
    <>
      <a className="skip-link" href="#main-content">
        Aller au contenu
      </a>

      {mobileOpen ? (
        <button
          type="button"
          className="rail-backdrop"
          aria-label="Fermer la navigation"
          tabIndex={-1}
          onClick={() => {
            setMobileOpen(false);
            menuButton.current?.focus();
          }}
        />
      ) : null}

      <div className="app">
        <aside
          ref={railRef}
          id="prototype-navigation"
          className={cx("rail", mobileOpen && "is-open")}
          role={mobileOpen ? "dialog" : undefined}
          aria-modal={mobileOpen ? true : undefined}
          aria-label="Navigation de la maquette"
        >
          <div className="rail-brand">
            <span className="rail-brand__mark">
              <Logo size={20} />
            </span>
            <div className="min-w-0">
              <div className="rail-brand__name">OpenBastion</div>
              <span className="rail-brand__tag">Atelier · maquette</span>
            </div>
            <Button
              ref={railClose}
              className="rail-close"
              variant="ghost"
              size="icon"
              aria-label="Fermer la navigation"
              onClick={() => {
                setMobileOpen(false);
                menuButton.current?.focus();
              }}
            >
              <Close size={16} />
            </Button>
          </div>

          <nav className="rail-nav" aria-label="Écrans de la maquette">
            {GROUPS.map((group) => (
              <div key={group} className="rail-group">
                <div className="rail-group__label">{GROUP_LABELS[group]}</div>
                <ul className="rail-list">
                  {ROUTES.filter((item) => item.group === group).map((item) => {
                    const Icon = item.icon;
                    return (
                      <li key={item.id}>
                        <button
                          type="button"
                          className="rail-item"
                          aria-current={route === item.id ? "page" : undefined}
                          onClick={() => navigate(item.id)}
                        >
                          <span className="rail-item__num">{chapterOf(item.id)}</span>
                          <span className="min-w-0">
                            <span className="rail-item__label">
                              <Icon size={13} className="rail-item__icon" /> {item.label}
                            </span>
                            <span className="rail-item__desc">{item.description}</span>
                          </span>
                        </button>
                      </li>
                    );
                  })}
                </ul>
              </div>
            ))}
          </nav>

          <div className="rail-foot">
            <strong>Mode maquette</strong>
            <span>Données simulées · API réelle sur demande</span>
          </div>
        </aside>

        <div className="min-w-0">
          <header className="topbar">
            <Button
              ref={menuButton}
              className="topbar__menu"
              variant="ghost"
              size="icon"
              aria-label={mobileOpen ? "Fermer la navigation" : "Ouvrir la navigation"}
              aria-expanded={mobileOpen}
              aria-controls="prototype-navigation"
              onClick={() => setMobileOpen((open) => !open)}
            >
              <Menu size={18} />
            </Button>
            <div className="topbar__crumb">
              <span className="topbar__crumb-root">Atelier</span>
              <span className="topbar__sep topbar__crumb-root" aria-hidden="true">
                /
              </span>
              <strong>
                {chapterOf(route)} · {current.label}
              </strong>
            </div>
            <div className="topbar__actions">
              <Button
                variant="ghost"
                size="sm"
                onClick={() => setTheme((value) => (value === "light" ? "dark" : "light"))}
                aria-label={theme === "light" ? "Passer au thème sombre" : "Passer au thème clair"}
                title={theme === "light" ? "Thème sombre" : "Thème clair"}
              >
                {theme === "light" ? <Moon size={15} /> : <Sun size={15} />}
                <span className="hide-sm">{theme === "light" ? "Sombre" : "Clair"}</span>
              </Button>
              <Button
                variant="ghost"
                size="sm"
                onClick={() => setDensity((value) => (value === "comfortable" ? "compact" : "comfortable"))}
                aria-label={
                  density === "comfortable" ? "Passer en densité compacte" : "Passer en densité confortable"
                }
                title="Densité"
              >
                {density === "comfortable" ? "Compacte" : "Confortable"}
              </Button>
            </div>
          </header>

          <main id="main-content" ref={mainRef} tabIndex={-1} className="content" aria-label="Contenu principal">
            <SimulatedBanner />
            <div key={route}>{renderScreen()}</div>

            <nav className="chapter-nav" aria-label="Chapitre précédent et suivant">
              {previous ? (
                <button type="button" className="chapter-link" onClick={() => navigate(previous.id)}>
                  <span className="chapter-link__eyebrow">← Chapitre {chapterOf(previous.id)}</span>
                  <span className="chapter-link__label">
                    <ChevronLeft size={15} /> {previous.label}
                  </span>
                </button>
              ) : (
                <span />
              )}
              {next ? (
                <button
                  type="button"
                  className="chapter-link chapter-link--next"
                  onClick={() => navigate(next.id)}
                >
                  <span className="chapter-link__eyebrow">Chapitre {chapterOf(next.id)} →</span>
                  <span className="chapter-link__label">
                    {next.label} <ChevronRight size={15} />
                  </span>
                </button>
              ) : (
                <span />
              )}
            </nav>
          </main>
        </div>
      </div>
    </>
  );
}

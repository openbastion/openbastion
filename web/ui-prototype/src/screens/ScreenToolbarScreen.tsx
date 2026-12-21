import { useEffect, useRef, useState } from "react";
import {
  Alert,
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogTitle,
  AppPage,
  Badge,
  Button,
  Label,
  Switch,
  cn,
  hintClass,
  remoteScreenHudClass,
  remoteScreenHudIdentityClass,
  remoteScreenHudMainClass,
  remoteScreenHudMetricsClass,
  remoteScreenHudPanelClass,
  remoteScreenHudRecordedClass,
  remoteScreenHudRemainingClass,
  remoteScreenClass,
  surfaceClass,
} from "@openbastion/ui";
import { MockScreen } from "../components/MockScreen";
import { PROTOCOL_LABEL, SESSIONS } from "../fixtures/sessions";
import type { RouteId } from "../routes";

type HudPanel = "none" | "display" | "input" | "clipboard";

const SCREEN_LINES = [
  "$ psql -U postgres -d production",
  "production=# select pid, state from pg_stat_activity where state <> 'idle';",
  "  pid  | state  | wait_event_type",
  "-------+--------+-----------------",
  " 48213 | active | Lock",
  " 48240 | active | IO",
  "(2 lignes)",
];

export function ScreenToolbarScreen({ onNavigate }: { onNavigate: (id: RouteId) => void }) {
  const screens = [SESSIONS[0], SESSIONS[1]];
  const [activeId, setActiveId] = useState(screens[0].id);
  const active = screens.find((session) => session.id === activeId) ?? screens[0];
  const [pinned, setPinned] = useState(false);
  const [collapsed, setCollapsed] = useState(false);
  const [panel, setPanel] = useState<HudPanel>("none");
  const [hudFocused, setHudFocused] = useState(false);
  const [expiryNear, setExpiryNear] = useState(false);
  const [closed, setClosed] = useState(false);
  const [terminated, setTerminated] = useState(false);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [lastKey, setLastKey] = useState<string>();
  const [screenFocused, setScreenFocused] = useState(false);
  const hudRef = useRef<HTMLDivElement>(null);

  // ADR-0197: the bar folds after 3 s unless it is pinned, focused, accompanied by a panel, or the
  // expiry is near. Moving the pointer to the top edge or focusing the wake control brings it back.
  useEffect(() => {
    if (pinned || panel !== "none" || hudFocused || expiryNear || collapsed) return;
    const timer = window.setTimeout(() => setCollapsed(true), 3000);
    return () => window.clearTimeout(timer);
  }, [pinned, panel, hudFocused, expiryNear, collapsed, activeId]);

  function togglePanel(next: HudPanel) {
    setPanel((current) => (current === next ? "none" : next));
    setCollapsed(false);
  }

  function chooseScreen(id: string) {
    setActiveId(id);
    setPanel("none");
    setCollapsed(false);
    setClosed(false);
  }

  return (
    <AppPage
      title="Barre d'outils de l'écran RDP"
      subtitle="HUD flottant de l'écran distant (ADR-0197) : identité, mention « Enregistrée », repli automatique, panneaux et fin de session."
      hints={[
        "La barre se replie après 3 s si elle n'est ni épinglée, ni focalisée, ni accompagnée d'un panneau, et si l'expiration n'est pas proche.",
        "Replié, le HUD garde la mention « Enregistrée » ; le bord haut de l'écran ou le focus clavier le ramène.",
      ]}
    >
      <Alert tone="info">
        L'écran distant, les mesures et les noms sont des données d'illustration. Aucune image réelle n'est affichée et
        aucune entrée n'est transmise.
      </Alert>

      <section className={surfaceClass} aria-label="Écrans ouverts">
        <div className="flex flex-wrap items-center justify-between gap-3 p-3">
          <div className="flex flex-wrap gap-2" role="group" aria-label="Onglets des écrans ouverts">
            {screens.map((session, index) => (
              <Button
                key={session.id}
                variant={session.id === activeId ? "primary" : "secondary"}
                aria-pressed={session.id === activeId}
                onClick={() => chooseScreen(session.id)}
              >
                {index === 0 ? "Écran 1" : "Écran 2"} — {session.account}
              </Button>
            ))}
          </div>
          <p className={hintClass}>
            1 écran sur 4 · un seul reçoit le clavier ; un onglet masqué reste connecté et enregistré, sans redimensionnement.
          </p>
        </div>
      </section>

      {closed ? (
        <Alert tone="info">
          <div className="grid gap-2">
            <span>Écran fermé — la session reste active. Aucune image n'est plus reçue.</span>
            <div>
              <Button onClick={() => setClosed(false)}>Rouvrir l'écran</Button>
            </div>
          </div>
        </Alert>
      ) : (
        <div className={remoteScreenClass}>
          {collapsed ? (
            <button
              type="button"
              className="sticky top-0 z-[21] mx-auto mb-2 block w-fit rounded-pill border border-edge bg-surface px-3 py-1 text-[0.76rem] text-fg-secondary shadow-md [&:hover]:bg-surface-muted"
              onMouseEnter={() => setCollapsed(false)}
              onFocus={() => setCollapsed(false)}
              onClick={() => setCollapsed(false)}
            >
              Afficher la barre d'outils
            </button>
          ) : null}

          <div
            ref={hudRef}
            className={cn(remoteScreenHudClass, collapsed && "is-collapsed")}
            onFocusCapture={() => setHudFocused(true)}
            onBlurCapture={(event) => {
              if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setHudFocused(false);
            }}
          >
            <div className={remoteScreenHudMainClass}>
              <Button
                data-hud="pin"
                variant={pinned ? "primary" : "ghost"}
                aria-pressed={pinned}
                aria-label={pinned ? "Détacher la barre d'outils" : "Épingler la barre d'outils"}
                title={pinned ? "Détacher la barre" : "Épingler la barre"}
                onClick={() => {
                  setPinned((value) => !value);
                  setCollapsed(false);
                }}
              >
                {pinned ? "Épinglée" : "Épingler"}
              </Button>
              <div className={remoteScreenHudIdentityClass}>
                <strong>{active.requester}</strong>
                <span>
                  {PROTOCOL_LABEL[active.protocol]} · {active.account}
                </span>
                <span>{active.target}</span>
              </div>
              <span className={remoteScreenHudRecordedClass}>
                <span aria-hidden="true">●</span> Enregistrée
              </span>
              <span className={remoteScreenHudRemainingClass}>Échéance {active.expiresAt}</span>
              <Button
                variant="ghost"
                aria-pressed={panel === "display"}
                onClick={() => togglePanel("display")}
              >
                Affichage
              </Button>
              <Button
                variant="ghost"
                aria-pressed={panel === "input"}
                onClick={() => togglePanel("input")}
              >
                Saisie
              </Button>
              <Button
                variant="ghost"
                aria-pressed={panel === "clipboard"}
                onClick={() => togglePanel("clipboard")}
              >
                Presse-papiers
              </Button>
              <Button variant="ghost" onClick={() => { setClosed(true); setPanel("none"); }}>
                Fermer l'écran
              </Button>
              <Button variant="danger" onClick={() => setConfirmOpen(true)} disabled={terminated}>
                Terminer la session
              </Button>
            </div>

            {panel !== "none" ? (
              <div className={remoteScreenHudPanelClass} role="region" aria-label="Panneau du HUD">
                {panel === "display" ? (
                  <div className="grid gap-2 px-2 py-1 text-[0.8rem]">
                    <strong>Affichage</strong>
                    <p className="m-0 text-fg-secondary">
                      Ajuster à la fenêtre · Taille réelle · Plein écran. Un onglet masqué n'envoie aucun redimensionnement.
                    </p>
                    <span className="text-fg-secondary">Résolution demandée : 1920 × 1080 (simulée)</span>
                  </div>
                ) : null}
                {panel === "input" ? (
                  <div className="grid gap-2 px-2 py-1 text-[0.8rem]">
                    <strong>Saisie</strong>
                    <p className="m-0 text-fg-secondary">
                      Quand l'écran distant a le focus, aucun raccourci de la page ne s'exécute (Ctrl+K compris).
                    </p>
                    <span className="text-fg-secondary" role="status">
                      {lastKey ? `Dernière touche transmise à la cible : ${lastKey}` : "Donnez le focus à l'écran puis tapez une touche (simulé)."}
                    </span>
                  </div>
                ) : null}
                {panel === "clipboard" ? (
                  <div className="grid gap-2 px-2 py-1 text-[0.8rem]">
                    <strong>Presse-papiers</strong>
                    <span>Coller vers la cible : <Badge tone="success">Autorisé (simulé)</Badge></span>
                    <span>
                      Copier depuis la cible : <Badge tone="danger">Bloqué (simulé)</Badge> — droit <code>clipboard:from-target</code> absent.
                    </span>
                    <div>
                      <Button variant="ghost" onClick={() => onNavigate("clipboard")}>
                        Voir les politiques presse-papiers
                      </Button>
                    </div>
                  </div>
                ) : null}
              </div>
            ) : null}

            <p className={remoteScreenHudMetricsClass}>
              1920 × 1080 · 412 images · 3,8 Mo reçus — mesurés par le navigateur (simulé)
            </p>
          </div>

          <div
            tabIndex={0}
            aria-label="Écran distant simulé : le clavier va à la cible"
            className="rounded-md focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px]"
            onFocus={() => setScreenFocused(true)}
            onBlur={() => setScreenFocused(false)}
            onKeyDown={(event) => {
              if (event.key === "Tab") return;
              event.preventDefault();
              event.stopPropagation();
              const label = event.ctrlKey || event.metaKey ? `Ctrl+${event.key}` : event.altKey ? `Alt+${event.key}` : event.key;
              setLastKey(label);
            }}
          >
            <MockScreen
              title={`Écran distant — ${active.account}`}
              subtitle={screenFocused ? "Focus clavier sur l'écran : les raccourcis de page sont suspendus" : "Cliquez pour donner le focus clavier à l'écran"}
              lines={SCREEN_LINES}
            />
          </div>
        </div>
      )}

      <section className={surfaceClass} aria-label="Réglages de démonstration du HUD">
        <div className="flex flex-wrap items-center gap-4 p-3">
          <label className="inline-flex items-center gap-2 text-[0.86rem] text-fg">
            <Switch checked={expiryNear} onChange={(event) => setExpiryNear(event.target.checked)} />
            Expiration proche (simulée) — empêche le repli
          </label>
          <div className="inline-flex items-center gap-2 text-[0.86rem]">
            <Label htmlFor="hud-state">État du HUD</Label>
            <span id="hud-state" className="text-fg-secondary" role="status">
              {collapsed ? "Replié" : pinned ? "Épinglé" : "Déployé"}
              {panel !== "none" ? ` · panneau ${panel}` : ""}
            </span>
          </div>
        </div>
      </section>

      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent>
          <AlertDialogTitle>Terminer la session ?</AlertDialogTitle>
          <AlertDialogDescription>
            La session de {active.requester} sur {active.account} ({active.target}) sera coupée immédiatement. L'écran
            sera fermé et l'action inscrite à l'audit.
          </AlertDialogDescription>
          <div className="mt-2 flex flex-wrap justify-end gap-2">
            <AlertDialogCancel><Button>Annuler</Button></AlertDialogCancel>
            <AlertDialogAction>
              <Button
                variant="danger"
                onClick={() => {
                  setTerminated(true);
                  setClosed(true);
                  setConfirmOpen(false);
                }}
              >
                Terminer la session
              </Button>
            </AlertDialogAction>
          </div>
        </AlertDialogContent>
      </AlertDialog>

      {terminated ? (
        <Alert tone="warning">
          Session terminée (simulation) — l'écran est fermé. Aucun appel n'a été envoyé.
        </Alert>
      ) : null}
    </AppPage>
  );
}

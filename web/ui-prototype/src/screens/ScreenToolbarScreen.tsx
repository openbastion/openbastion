import { useEffect, useRef, useState } from "react";
import {
  Badge,
  Button,
  Callout,
  Label,
  Modal,
  Surface,
  Switch,
  cx,
} from "../design/ui";
import { Monitor, Pin } from "../design/icons";
import { PageHeader } from "../components/PageHeader";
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

  // ADR-0197 : la barre se replie après 3 s si elle n'est ni épinglée, ni focalisée, ni accompagnée
  // d'un panneau, et si l'expiration n'est pas proche. Le bord haut ou le focus clavier la ramène.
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
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 03 · Sessions"
        title="Barre d'outils de l'écran RDP"
        subtitle="HUD flottant de l'écran distant (ADR-0197) : identité, mention « Enregistrée », repli automatique, panneaux et fin de session."
        hints={[
          "La barre se replie après 3 s si elle n'est ni épinglée, ni focalisée, ni accompagnée d'un panneau, et si l'expiration n'est pas proche.",
          "Replié, le HUD garde la mention « Enregistrée » ; le bord haut de l'écran ou le focus clavier le ramène.",
        ]}
      />

      <Callout tone="info">
        L'écran distant, les mesures et les noms sont des données d'illustration. Aucune image réelle n'est affichée et
        aucune entrée n'est transmise.
      </Callout>

      <Surface aria-label="Écrans ouverts">
        <div className="row-between">
          <div className="screen-tabs" role="group" aria-label="Onglets des écrans ouverts">
            {screens.map((session, index) => (
              <button
                key={session.id}
                type="button"
                className="screen-tab"
                aria-pressed={session.id === activeId}
                onClick={() => chooseScreen(session.id)}
              >
                <span className="screen-tab__idx">0{index + 1}</span>
                <Monitor size={14} />
                Écran {index + 1} — {session.account}
              </button>
            ))}
          </div>
          <p className="hint" style={{ maxWidth: "38ch" }}>
            1 écran sur 4 · un seul reçoit le clavier ; un onglet masqué reste connecté et enregistré, sans
            redimensionnement.
          </p>
        </div>
      </Surface>

      {closed ? (
        <Callout tone="info">
          <div className="stack-sm">
            <span>Écran fermé — la session reste active. Aucune image n'est plus reçue.</span>
            <div>
              <Button onClick={() => setClosed(false)}>Rouvrir l'écran</Button>
            </div>
          </div>
        </Callout>
      ) : (
        <div className="remote-screen">
          {collapsed ? (
            <button
              type="button"
              className="remote-screen__wake"
              onMouseEnter={() => setCollapsed(false)}
              onFocus={() => setCollapsed(false)}
              onClick={() => setCollapsed(false)}
            >
              Afficher la barre d'outils
            </button>
          ) : null}

          <div
            ref={hudRef}
            className={cx("hud", collapsed && "is-collapsed")}
            onFocusCapture={() => setHudFocused(true)}
            onBlurCapture={(event) => {
              if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setHudFocused(false);
            }}
          >
            <div className="hud__main">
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
                <Pin size={14} /> {pinned ? "Épinglée" : "Épingler"}
              </Button>
              <div className="hud__identity">
                <strong>{active.requester}</strong>
                <span>
                  {PROTOCOL_LABEL[active.protocol]} · {active.account}
                </span>
                <span>{active.target}</span>
              </div>
              <span className="hud__recorded">
                <span className="pulse-dot" aria-hidden="true" /> Enregistrée
              </span>
              <span className="hud__remaining">Échéance {active.expiresAt}</span>
              <Button
                variant="ghost"
                aria-pressed={panel === "display"}
                onClick={() => togglePanel("display")}
              >
                Affichage
              </Button>
              <Button variant="ghost" aria-pressed={panel === "input"} onClick={() => togglePanel("input")}>
                Saisie
              </Button>
              <Button
                variant="ghost"
                aria-pressed={panel === "clipboard"}
                onClick={() => togglePanel("clipboard")}
              >
                Presse-papiers
              </Button>
              <Button
                variant="ghost"
                onClick={() => {
                  setClosed(true);
                  setPanel("none");
                }}
              >
                Fermer l'écran
              </Button>
              <Button variant="danger" onClick={() => setConfirmOpen(true)} disabled={terminated}>
                Terminer la session
              </Button>
            </div>

            {panel !== "none" ? (
              <div className="hud__panel" role="region" aria-label="Panneau du HUD">
                {panel === "display" ? (
                  <>
                    <strong>Affichage</strong>
                    <p className="secondary">
                      Ajuster à la fenêtre · Taille réelle · Plein écran. Un onglet masqué n'envoie aucun
                      redimensionnement.
                    </p>
                    <span className="muted">Résolution demandée : 1920 × 1080 (simulée)</span>
                  </>
                ) : null}
                {panel === "input" ? (
                  <>
                    <strong>Saisie</strong>
                    <p className="secondary">
                      Quand l'écran distant a le focus, aucun raccourci de la page ne s'exécute (Ctrl+K compris).
                    </p>
                    <span className="muted" role="status">
                      {lastKey
                        ? `Dernière touche transmise à la cible : ${lastKey}`
                        : "Donnez le focus à l'écran puis tapez une touche (simulé)."}
                    </span>
                  </>
                ) : null}
                {panel === "clipboard" ? (
                  <>
                    <strong>Presse-papiers</strong>
                    <span>
                      Coller vers la cible : <Badge tone="ok">Autorisé (simulé)</Badge>
                    </span>
                    <span>
                      Copier depuis la cible : <Badge tone="danger">Bloqué (simulé)</Badge> — droit{" "}
                      <code>clipboard:from-target</code> absent.
                    </span>
                    <div>
                      <Button variant="ghost" onClick={() => onNavigate("clipboard")}>
                        Voir les politiques presse-papiers
                      </Button>
                    </div>
                  </>
                ) : null}
              </div>
            ) : null}

            <p className="hud__metrics">
              1920 × 1080 · 412 images · 3,8 Mo reçus — mesurés par le navigateur (simulé)
            </p>
          </div>

          <div
            tabIndex={0}
            aria-label="Écran distant simulé : le clavier va à la cible"
            className="remote-screen__surface"
            onFocus={() => setScreenFocused(true)}
            onBlur={() => setScreenFocused(false)}
            onKeyDown={(event) => {
              if (event.key === "Tab") return;
              event.preventDefault();
              event.stopPropagation();
              const label =
                event.ctrlKey || event.metaKey
                  ? `Ctrl+${event.key}`
                  : event.altKey
                    ? `Alt+${event.key}`
                    : event.key;
              setLastKey(label);
            }}
          >
            <MockScreen
              title={`Écran distant — ${active.account}`}
              subtitle={
                screenFocused
                  ? "Focus clavier sur l'écran : les raccourcis de page sont suspendus"
                  : "Cliquez pour donner le focus clavier à l'écran"
              }
              lines={SCREEN_LINES}
            />
          </div>
        </div>
      )}

      <Surface aria-label="Réglages de démonstration du HUD">
        <div className="hud-settings">
          <label className="switch-row">
            <Switch checked={expiryNear} onChange={(event) => setExpiryNear(event.target.checked)} />
            Expiration proche (simulée) — empêche le repli
          </label>
          <div className="hud-state">
            <Label htmlFor="hud-state">État du HUD</Label>
            <span id="hud-state" className="secondary" role="status">
              {collapsed ? "Replié" : pinned ? "Épinglé" : "Déployé"}
              {panel !== "none" ? ` · panneau ${panel}` : ""}
            </span>
          </div>
        </div>
      </Surface>

      <Modal
        open={confirmOpen}
        onClose={() => setConfirmOpen(false)}
        variant="narrow"
        alert
        title="Terminer la session ?"
        description={`La session de ${active.requester} sur ${active.account} (${active.target}) sera coupée immédiatement.`}
        footer={
          <>
            <Button onClick={() => setConfirmOpen(false)}>Annuler</Button>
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
          </>
        }
      >
        <p className="secondary small">L'écran sera fermé et l'action inscrite à l'audit.</p>
      </Modal>

      {terminated ? (
        <Callout tone="warning" role="status">
          Session terminée (simulation) — l'écran est fermé. Aucun appel n'a été envoyé.
        </Callout>
      ) : null}
    </div>
  );
}

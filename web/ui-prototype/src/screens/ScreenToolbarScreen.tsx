import { useEffect, useRef, useState } from "react";
import {
  Badge,
  Button,
  Callout,
  Label,
  Modal,
  Select,
  Surface,
  Switch,
  cx,
} from "../design/ui";
import { Monitor, Pin } from "../design/icons";
import { PageHeader } from "../components/PageHeader";
import { MockScreen } from "../components/MockScreen";
import {
  PROTOCOL_LABEL,
  REDIRECTIONS_BY_PROTOCOL,
  REDIRECTION_LABEL,
  REDIRECTION_TONE,
  SESSIONS,
  formatDuration,
} from "../fixtures/sessions";
import type { RouteId } from "../routes";

type HudPanel = "none" | "display" | "input" | "redirections";
type ConnectionState =
  | "connecting"
  | "authenticating"
  | "active"
  | "reconnecting"
  | "degraded"
  | "terminating"
  | "terminated"
  | "failed";
type FitMode = "fit" | "actual" | "fullscreen";

const CONNECTION_LABEL: Record<ConnectionState, string> = {
  connecting: "Connecting",
  authenticating: "Authenticating",
  active: "Active",
  reconnecting: "Reconnecting",
  degraded: "Degraded",
  terminating: "Terminating",
  terminated: "Terminated",
  failed: "Failed",
};

const CONNECTION_MESSAGE: Record<ConnectionState, string> = {
  connecting: "Connexion au proxy en cours — l'écran n'est pas encore affiché.",
  authenticating: "Authentification auprès de la cible — aucun contenu affiché.",
  active: "Session active — le flux est relayé par le proxy.",
  reconnecting: "Reconnexion en cours — l'image peut être interrompue.",
  degraded: "Flux dégradé — latence ou perte de paquets signalée par le proxy.",
  terminating: "Terminaison demandée — en attente de confirmation du serveur.",
  terminated: "Session terminée — l'écran est fermé.",
  failed: "Échec de la connexion — reprise possible si la politique l'autorise.",
};

const CONNECTION_TONE: Record<ConnectionState, "info" | "success" | "warning" | "danger"> = {
  connecting: "info",
  authenticating: "info",
  active: "success",
  reconnecting: "warning",
  degraded: "warning",
  terminating: "info",
  terminated: "warning",
  failed: "danger",
};

const FIT_LABEL: Record<FitMode, string> = {
  fit: "Ajuster à la fenêtre",
  actual: "Taille réelle",
  fullscreen: "Plein écran",
};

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
  const [proxyMetrics, setProxyMetrics] = useState(true);
  const [connectionState, setConnectionState] = useState<ConnectionState>("active");
  const [fitMode, setFitMode] = useState<FitMode>("fit");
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
    setConnectionState("active");
  }

  function resumeConnection() {
    setConnectionState("active");
    setClosed(false);
  }

  const metricsAvailable = proxyMetrics && active.latencyMs !== undefined;
  const connectionBlocked = connectionState === "terminated";
  const canResume =
    connectionState === "reconnecting" || connectionState === "degraded" || connectionState === "failed";

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 03 · Sessions"
        title="Barre d'outils de l'écran RDP"
        subtitle="HUD flottant de l'écran distant (ADR-0197) : identité, état, repli automatique, panneaux, redirections et fin de session."
        hints={[
          "La barre se replie après 3 s si elle n'est ni épinglée, ni focalisée, ni accompagnée d'un panneau, et si l'expiration n'est pas proche.",
          "Replié, le HUD garde la mention « Enregistrée » ; le bord haut de l'écran ou le focus clavier le ramène.",
          "Les états de connexion sont explicites ; RTT, FPS, débit et qualité ne sont affichés que s'ils sont fournis par le proxy, sinon « Indisponible ».",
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

      <Callout tone={CONNECTION_TONE[connectionState]} role="status">
        <div className="row-between">
          <span>
            <strong>{CONNECTION_LABEL[connectionState]}</strong> — {CONNECTION_MESSAGE[connectionState]}
          </span>
          {canResume ? <Button onClick={resumeConnection}>Reprendre la connexion</Button> : null}
        </div>
      </Callout>

      {closed || connectionBlocked ? (
        <Callout tone="info">
          <div className="stack-sm">
            <span>
              {connectionBlocked
                ? "Session terminée — aucune image n'est plus reçue."
                : "Écran fermé — la session reste active. Aucune image n'est plus reçue."}
            </span>
            <div>
              <Button
                onClick={() => {
                  setClosed(false);
                  if (connectionBlocked) setConnectionState("active");
                }}
              >
                Rouvrir l'écran
              </Button>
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
                  {PROTOCOL_LABEL[active.protocol]} · {active.account} · {active.gateway}
                </span>
                <span>{active.target}</span>
              </div>
              <span className="hud__recorded">
                <span className="pulse-dot" aria-hidden="true" /> Enregistrée
              </span>
              <span className="hud__remaining">
                {CONNECTION_LABEL[connectionState]} · Durée {formatDuration(active.durationMinutes)}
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
                aria-pressed={panel === "redirections"}
                onClick={() => togglePanel("redirections")}
              >
                Redirections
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
                    <div className="row" role="group" aria-label="Mode d'ajustement du viewport">
                      {(Object.keys(FIT_LABEL) as FitMode[]).map((mode) => (
                        <Button
                          key={mode}
                          size="sm"
                          variant={fitMode === mode ? "primary" : "ghost"}
                          aria-pressed={fitMode === mode}
                          onClick={() => setFitMode(mode)}
                        >
                          {FIT_LABEL[mode]}
                        </Button>
                      ))}
                    </div>
                    <p className="secondary">
                      Un onglet masqué n'envoie aucun redimensionnement. Le plein écran reste soumis au proxy.
                    </p>
                    <span className="muted">Résolution demandée : 1920 × 1080 (simulée)</span>
                    <span className="muted">
                      Résolution dynamique et multi-écran : <Badge tone="neutral">Non prise en charge par le proxy</Badge>
                    </span>
                  </>
                ) : null}
                {panel === "input" ? (
                  <>
                    <strong>Saisie</strong>
                    <p className="secondary">
                      Quand l'écran distant a le focus, aucun raccourci de la page ne s'exécute (Ctrl+K compris).
                      Les raccourcis sensibles sont relayés par le proxy et journalisés ; le navigateur ne simule pas
                      leur exécution.
                    </p>
                    <span className="muted" role="status">
                      {lastKey
                        ? `Dernière touche transmise à la cible : ${lastKey}`
                        : "Donnez le focus à l'écran puis tapez une touche (simulé)."}
                    </span>
                  </>
                ) : null}
                {panel === "redirections" ? (
                  <>
                    <strong>Redirections</strong>
                    <ul className="bullet-list">
                      {REDIRECTIONS_BY_PROTOCOL[active.protocol].map((redirection) => (
                        <li key={redirection.id}>
                          {redirection.label} —{" "}
                          <Badge tone={REDIRECTION_TONE[redirection.state]}>
                            {REDIRECTION_LABEL[redirection.state]}
                          </Badge>
                          {redirection.detail ? (
                            <span className="muted"> ({redirection.detail})</span>
                          ) : null}
                        </li>
                      ))}
                    </ul>
                    <p className="secondary small">
                      Une option refusée par la politique ne peut pas être réactivée côté client ; l'état vient du
                      proxy.
                    </p>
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
              {metricsAvailable
                ? `RTT ${active.latencyMs} ms · ${active.fps} i/s · ${active.bitrateMbps} Mbit/s · Qualité ${active.quality} — fournis par le proxy (simulé)`
                : "RTT · FPS · débit · qualité : Indisponible — non fournis par le proxy (simulé)"}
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
          <label className="switch-row">
            <Switch checked={proxyMetrics} onChange={(event) => setProxyMetrics(event.target.checked)} />
            Le proxy fournit les métriques (sinon « Indisponible »)
          </label>
          <div className="hud-state">
            <Label htmlFor="hud-connection">État de connexion</Label>
            <Select
              id="hud-connection"
              value={connectionState}
              onChange={(event) => setConnectionState(event.target.value as ConnectionState)}
            >
              {(Object.keys(CONNECTION_LABEL) as ConnectionState[]).map((key) => (
                <option key={key} value={key}>
                  {CONNECTION_LABEL[key]}
                </option>
              ))}
            </Select>
          </div>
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
                setConnectionState("terminated");
                setConfirmOpen(false);
              }}
            >
              Terminer la session
            </Button>
          </>
        }
      >
        <p className="secondary small">
          L'écran sera fermé et l'action inscrite à l'audit. Le succès n'est affiché qu'après confirmation du serveur.
        </p>
      </Modal>

      {terminated ? (
        <Callout tone="warning" role="status">
          Session terminée (simulation) — l'écran est fermé. Aucun appel n'a été envoyé.
        </Callout>
      ) : null}
    </div>
  );
}

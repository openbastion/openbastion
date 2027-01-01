import { useEffect, useMemo, useRef, useState } from "react";
import {
  Badge,
  Button,
  Callout,
  EmptyState,
  Input,
  Label,
  Modal,
  Select,
  Surface,
  TabList,
} from "../design/ui";
import { ChevronLeft, ChevronRight, Copy, Refresh, Search } from "../design/icons";
import { PageHeader } from "../components/PageHeader";
import { LiveInspectionPanel } from "../components/LiveInspectionPanel";
import {
  INTERVENTION_LABEL,
  PROTOCOL_LABEL,
  REDIRECTIONS_BY_PROTOCOL,
  REDIRECTION_LABEL,
  REDIRECTION_TONE,
  SESSIONS,
  SIMULATED_READ_BASE_MINUTES,
  SIMULATED_READ_LABEL,
  STATE_LABEL,
  STATE_TONE,
  formatDuration,
  sessionById,
  type ProtoSession,
  type SessionProtocol,
  type SessionState,
} from "../fixtures/sessions";
import type { RouteId } from "../routes";

type DrawerTab = "summary" | "control" | "security" | "activity" | "real";
type ProtocolFilter = "all" | SessionProtocol;
type StateFilter = "all" | SessionState;
type LatencyFilter = "all" | "over100";
type DurationFilter = "all" | "lt15" | "15to60" | "gt60";
type WindowFilter = "24h" | "7d" | "31d";

const WINDOW_LABEL: Record<WindowFilter, string> = {
  "24h": "Dernières 24 heures",
  "7d": "7 derniers jours",
  "31d": "31 derniers jours (maximum)",
};

const DURATION_LABEL: Record<DurationFilter, string> = {
  all: "Toutes les durées",
  lt15: "Moins de 15 min",
  "15to60": "15 à 60 min",
  gt60: "Plus de 60 min",
};

// Ordre et libellés de la proposition : Résumé, Contrôle, Sécurité, Activité, puis API réelle.
const TABS: { id: DrawerTab; label: string }[] = [
  { id: "summary", label: "Résumé & télémétrie" },
  { id: "control", label: "Contrôle & flux" },
  { id: "security", label: "Sécurité & politiques" },
  { id: "activity", label: "Activité & audit" },
  { id: "real", label: "API réelle" },
];

function readClock(readCount: number): string {
  const total = SIMULATED_READ_BASE_MINUTES + readCount;
  const hours = Math.floor(total / 60) % 24;
  const minutes = total % 60;
  return `${String(hours).padStart(2, "0")}:${String(minutes).padStart(2, "0")}:12`;
}

function matchesDuration(session: ProtoSession, filter: DurationFilter): boolean {
  if (filter === "all") return true;
  if (filter === "lt15") return session.durationMinutes < 15;
  if (filter === "15to60") return session.durationMinutes >= 15 && session.durationMinutes <= 60;
  return session.durationMinutes > 60;
}

function telemetryLabel(session: ProtoSession): string {
  if (session.latencyMs === undefined) return "Indisponible";
  const fps = session.fps === undefined ? "—" : `${session.fps} i/s`;
  return `${session.latencyMs} ms · ${fps}`;
}

function StateBadge({ state }: { state: SessionState }) {
  return (
    <Badge tone={STATE_TONE[state]} dot>
      {STATE_LABEL[state]}
    </Badge>
  );
}

export function SessionsScreen({
  onNavigate,
  initialDrawerOpen = false,
}: {
  onNavigate: (id: RouteId) => void;
  initialDrawerOpen?: boolean;
}) {
  const [protocol, setProtocol] = useState<ProtocolFilter>("all");
  const [stateFilter, setStateFilter] = useState<StateFilter>("all");
  const [gateway, setGateway] = useState("all");
  const [latencyFilter, setLatencyFilter] = useState<LatencyFilter>("all");
  const [durationFilter, setDurationFilter] = useState<DurationFilter>("all");
  const [text, setText] = useState("");
  const [windowFilter, setWindowFilter] = useState<WindowFilter>("24h");
  const [readCount, setReadCount] = useState(0);
  const [refreshing, setRefreshing] = useState(false);
  const refreshTimer = useRef<number | null>(null);
  const [drawerOpen, setDrawerOpen] = useState(initialDrawerOpen);
  const [selectedId, setSelectedId] = useState<string>(SESSIONS[0].id);
  const [drawerTab, setDrawerTab] = useState<DrawerTab>("summary");
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [terminatedIds, setTerminatedIds] = useState<string[]>([]);
  const [lockedIds, setLockedIds] = useState<string[]>([]);
  const [actionNotice, setActionNotice] = useState<string>();
  const [copied, setCopied] = useState(false);

  useEffect(() => () => {
    if (refreshTimer.current !== null) window.clearTimeout(refreshTimer.current);
  }, []);

  function refreshSnapshot() {
    if (refreshing) return;
    setRefreshing(true);
    refreshTimer.current = window.setTimeout(() => {
      setReadCount((count) => count + 1);
      setRefreshing(false);
      refreshTimer.current = null;
    }, 350);
  }

  const gateways = useMemo(() => Array.from(new Set(SESSIONS.map((session) => session.gateway))), []);
  const trimmed = text.trim();
  const textActive = trimmed.length >= 3;
  const filtered = useMemo(() => {
    const needle = trimmed.toLowerCase();
    return SESSIONS.filter((session) => {
      if (protocol !== "all" && session.protocol !== protocol) return false;
      if (stateFilter !== "all" && session.state !== stateFilter) return false;
      if (gateway !== "all" && session.gateway !== gateway) return false;
      if (latencyFilter === "over100" && !(session.latencyMs !== undefined && session.latencyMs > 100)) return false;
      if (!matchesDuration(session, durationFilter)) return false;
      if (textActive) {
        const haystack = [
          session.requester,
          session.account,
          session.target,
          session.ticket,
          session.id,
          session.gateway,
          session.executionIdentity,
          session.initiator ?? "",
        ];
        if (!haystack.some((value) => value.toLowerCase().includes(needle))) return false;
      }
      return true;
    });
  }, [protocol, stateFilter, gateway, latencyFilter, durationFilter, trimmed, textActive]);

  const selected = sessionById(selectedId) ?? SESSIONS[0];
  const selectedIndex = SESSIONS.findIndex((session) => session.id === selected.id);
  const isTerminated = terminatedIds.includes(selected.id);
  const isLocked = lockedIds.includes(selected.id);
  const underIntervention = Boolean(selected.intervention);

  const auditEvents = useMemo(() => {
    const events: { at: string; label: string }[] = [
      { at: selected.createdAt, label: `Session créée — ${selected.requester} sur ${selected.account}` },
      { at: selected.createdAt, label: selected.decision },
    ];
    if (selected.initiator) {
      events.push({
        at: selected.createdAt,
        label: `Ouverte par ${selected.initiator} pour ${selected.requester} (identités duales)`,
      });
    }
    for (const entry of selected.activity) {
      events.push({ at: entry.at, label: `Commande : ${entry.command}` });
    }
    if (selected.intervention) {
      events.push({
        at: selected.expiresAt,
        label: `${INTERVENTION_LABEL[selected.intervention.mode]} par ${selected.intervention.by}`,
      });
    }
    return events;
  }, [selected]);

  function inspect(id: string) {
    setSelectedId(id);
    setDrawerTab("summary");
    setConfirmOpen(false);
    setActionNotice(undefined);
    setCopied(false);
    setDrawerOpen(true);
  }

  function moveSession(delta: number) {
    const next = SESSIONS[selectedIndex + delta];
    if (!next) return;
    setSelectedId(next.id);
    setDrawerTab("summary");
    setConfirmOpen(false);
    setActionNotice(undefined);
    setCopied(false);
  }

  function clearFilters() {
    setProtocol("all");
    setStateFilter("all");
    setGateway("all");
    setLatencyFilter("all");
    setDurationFilter("all");
    setText("");
    setWindowFilter("24h");
  }

  function terminateSelected() {
    setTerminatedIds((ids) => (ids.includes(selected.id) ? ids : [...ids, selected.id]));
    setConfirmOpen(false);
    setActionNotice("État local de la maquette : session marquée terminée. Aucun appel réseau n'a été émis et aucune session réelle n'a été interrompue.");
  }

  function toggleLock() {
    const canRestore = isLocked || underIntervention;
    if (canRestore) {
      setLockedIds((ids) => ids.filter((id) => id !== selected.id));
      setActionNotice("État local de la maquette : indicateur de contrôle réinitialisé. Aucune commande n'a été envoyée au proxy.");
      return;
    }
    setLockedIds((ids) => [...ids, selected.id]);
    setActionNotice("État local de la maquette : session marquée verrouillée. Aucun verrouillage réel, notification utilisateur ou événement d'audit n'a été déclenché.");
  }

  async function copySessionId() {
    try {
      await navigator.clipboard.writeText(selected.id);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopied(false);
    }
  }

  return (
    <div className="screen">
      <p id="adr-0206-takeover-disabled" className="sr-only">
        Prise de contrôle désactivée : canal d'entrée RDP/VNC, attribution des entrées et enregistrements aux identités réelles, bandeau et consentement persistants, restitution de session et preuves de tests de bout en bout ADR-0206 non validés.
      </p>
      <PageHeader
        eyebrow="Chapitre 01 · Sessions"
        title="Sessions actives que vous pouvez consulter"
        subtitle="Liste, filtres et tiroir d'inspection — maquette avec données simulées."
        hints={[
          "Chaque session lue au titre d'une politique est auditée ; la lecture est manuelle et datée.",
          "Latence, FPS et débit ne sont affichés que lorsqu'ils sont fournis par le proxy ; sinon « Indisponible ».",
          "Les actions d'intervention ne sont proposées que selon les permissions renvoyées par l'API ; le serveur réévalue chaque demande.",
        ]}
        actions={
          <Button variant="primary" disabled={refreshing} onClick={refreshSnapshot}>
            <Refresh size={15} /> {refreshing ? "Actualisation locale…" : "Actualiser (simulé)"}
          </Button>
        }
      />

      <p className="stat-line" role="status">
        <span className="pulse-dot" style={{ color: "var(--ok)" }} aria-hidden="true" />
        Dernière lecture : {SIMULATED_READ_LABEL} (simulée). Actualisée {readCount} fois dans cette maquette.
      </p>

      {actionNotice ? (
        <Callout tone="info" role="status">{actionNotice}</Callout>
      ) : null}

      <Surface aria-label="Filtres de la liste">
        <div className="filter-grid">
          <div className="field">
            <Label htmlFor="session-filter-text">Recherche</Label>
            <Input
              id="session-filter-text"
              value={text}
              onChange={(event) => setText(event.target.value)}
              placeholder="Utilisateur, cible, IP, session_id"
              aria-describedby="session-filter-help"
            />
          </div>
          <div className="field">
            <Label htmlFor="session-filter-state">État</Label>
            <Select
              id="session-filter-state"
              value={stateFilter}
              onChange={(event) => setStateFilter(event.target.value as StateFilter)}
            >
              <option value="all">Tous les états</option>
              {(Object.keys(STATE_LABEL) as SessionState[]).map((key) => (
                <option key={key} value={key}>
                  {STATE_LABEL[key]}
                </option>
              ))}
            </Select>
          </div>
          <div className="field">
            <Label htmlFor="session-filter-protocol">Protocole</Label>
            <Select
              id="session-filter-protocol"
              value={protocol}
              onChange={(event) => setProtocol(event.target.value as ProtocolFilter)}
            >
              <option value="all">Tous les protocoles</option>
              <option value="rdp">RDP</option>
              <option value="vnc">VNC</option>
              <option value="ssh">SSH</option>
            </Select>
          </div>
          <div className="field">
            <Label htmlFor="session-filter-gateway">Passerelle</Label>
            <Select
              id="session-filter-gateway"
              value={gateway}
              onChange={(event) => setGateway(event.target.value)}
            >
              <option value="all">Toutes les passerelles</option>
              {gateways.map((value) => (
                <option key={value} value={value}>
                  {value}
                </option>
              ))}
            </Select>
          </div>
          <div className="field">
            <Label htmlFor="session-filter-latency">Latence</Label>
            <Select
              id="session-filter-latency"
              value={latencyFilter}
              onChange={(event) => setLatencyFilter(event.target.value as LatencyFilter)}
            >
              <option value="all">Toutes</option>
              <option value="over100">Plus de 100 ms</option>
            </Select>
          </div>
          <div className="field">
            <Label htmlFor="session-filter-duration">Durée</Label>
            <Select
              id="session-filter-duration"
              value={durationFilter}
              onChange={(event) => setDurationFilter(event.target.value as DurationFilter)}
            >
              {(Object.keys(DURATION_LABEL) as DurationFilter[]).map((key) => (
                <option key={key} value={key}>
                  {DURATION_LABEL[key]}
                </option>
              ))}
            </Select>
          </div>
          <div className="field">
            <Label htmlFor="session-filter-window">Fenêtre de création</Label>
            <Select
              id="session-filter-window"
              value={windowFilter}
              onChange={(event) => setWindowFilter(event.target.value as WindowFilter)}
            >
              {(Object.keys(WINDOW_LABEL) as WindowFilter[]).map((key) => (
                <option key={key} value={key}>
                  {WINDOW_LABEL[key]}
                </option>
              ))}
            </Select>
          </div>
        </div>
        <div className="stack-sm" style={{ marginTop: "0.7rem" }}>
          <p id="session-filter-help" className="hint">
            Le texte filtre à partir de 3 caractères. Les 5 sessions simulées sont toutes dans la fenêtre choisie.
          </p>
          {trimmed.length > 0 && !textActive ? (
            <p className="hint" role="status" style={{ color: "var(--warn)" }}>
              Saisissez au moins 3 caractères pour filtrer.
            </p>
          ) : null}
        </div>
      </Surface>

      {filtered.length === 0 ? (
        <EmptyState>
          <Search size={22} />
          <p>Aucun résultat filtré.</p>
          <Button onClick={clearFilters}>Effacer les filtres</Button>
        </EmptyState>
      ) : (
        <>
          <Surface flush aria-label="Sessions actives" className="session-table-wrap">
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th scope="col">Utilisateur</th>
                    <th scope="col">Cible</th>
                    <th scope="col">Protocole / Passerelle</th>
                    <th scope="col">Durée</th>
                    <th scope="col">Latence / FPS</th>
                    <th scope="col">État</th>
                    <th scope="col">Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {filtered.map((session) => {
                    const terminated = terminatedIds.includes(session.id);
                    return (
                      <tr
                        key={session.id}
                        tabIndex={0}
                        aria-label={`Session de ${session.requester} sur ${session.account}`}
                        onClick={() => inspect(session.id)}
                        onKeyDown={(event) => {
                          if (event.key === "Enter") {
                            event.preventDefault();
                            inspect(session.id);
                          }
                        }}
                      >
                        <td>
                          <span className="table__primary">{session.requester}</span>
                          <span className="table__secondary">
                            <span className="mono">{session.ticket}</span>
                            {session.initiator ? ` · Admin-Initiated (${session.initiator})` : ""}
                          </span>
                          <span className="row" style={{ marginTop: "0.25rem", gap: "0.3rem" }}>
                            {session.breakGlass ? <Badge tone="danger">Break-Glass</Badge> : null}
                            {session.intervention ? (
                              <Badge tone="accent">{INTERVENTION_LABEL[session.intervention.mode]}</Badge>
                            ) : null}
                          </span>
                        </td>
                        <td>
                          <span className="table__primary">{session.account}</span>
                          <span className="table__secondary">{session.target}</span>
                        </td>
                        <td>
                          <Badge tone="info">{PROTOCOL_LABEL[session.protocol]}</Badge>
                          <span className="table__secondary mono">{session.gateway}</span>
                        </td>
                        <td className="tabular">{formatDuration(session.durationMinutes)}</td>
                        <td className="tabular">
                          {session.latencyMs === undefined ? (
                            <span className="muted">Indisponible</span>
                          ) : (
                            telemetryLabel(session)
                          )}
                        </td>
                        <td>
                          <Badge tone={terminated ? "neutral" : STATE_TONE[session.state]} dot>
                            {terminated ? "Terminated (simulé)" : STATE_LABEL[session.state]}
                          </Badge>
                        </td>
                        <td
                          onClick={(event) => event.stopPropagation()}
                          onKeyDown={(event) => event.stopPropagation()}
                        >
                          <div className="row" style={{ gap: "0.3rem" }}>
                            <Button
                              size="sm"
                              variant="ghost"
                              onClick={() => onNavigate("shadowing")}
                              disabled={terminated}
                            >
                              Observer
                            </Button>
                            <Button
                              size="sm"
                              variant="ghost"
                              onClick={() => onNavigate("shadowing")}
                              disabled
                              title="Désactivée : prérequis ADR-0206 non validés." aria-describedby="adr-0206-takeover-disabled"
                            >
                              Prise en main indisponible
                            </Button>
                            <Button size="sm" onClick={() => inspect(session.id)}>
                              Inspecter
                            </Button>
                            <Button
                              size="sm"
                              variant="danger"
                              disabled={terminated}
                              onClick={() => {
                                setSelectedId(session.id);
                                setConfirmOpen(true);
                              }}
                            >
                              Terminer
                            </Button>
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </Surface>

          <div className="session-cards" aria-label="Sessions actives (vue compacte)">
            {filtered.map((session) => {
              const terminated = terminatedIds.includes(session.id);
              return (
                <article key={session.id} className="session-card" aria-label={`Session de ${session.requester} sur ${session.account}`}>
                  <span className="session-card__top">
                    <span className="session-card__who">{session.requester}</span>
                    <span className="row">
                      <Badge tone="info">{PROTOCOL_LABEL[session.protocol]}</Badge>
                      <Badge tone={terminated ? "neutral" : STATE_TONE[session.state]} dot>
                        {terminated ? "Terminated (simulé)" : STATE_LABEL[session.state]}
                      </Badge>
                    </span>
                  </span>
                  <span>
                    <span className="table__primary">{session.account}</span>
                    <span className="table__secondary">{session.target}</span>
                  </span>
                  <span className="session-card__meta">
                    <span>{session.gateway}</span>
                    <span>Durée {formatDuration(session.durationMinutes)}</span>
                    <span>
                      {session.latencyMs === undefined ? "Latence indisponible" : telemetryLabel(session)}
                    </span>
                    <span>Ticket {session.ticket}</span>
                    {session.breakGlass ? <Badge tone="danger">Break-Glass</Badge> : null}
                    {session.intervention ? (
                      <Badge tone="accent">{INTERVENTION_LABEL[session.intervention.mode]}</Badge>
                    ) : null}
                  </span>
                  <span className="session-card__actions">
                    <Button size="sm" variant="ghost" onClick={() => onNavigate("shadowing")} disabled={terminated}>
                      Observer
                    </Button>
                    <Button size="sm" variant="ghost" disabled title="Désactivée : prérequis ADR-0206 non validés." aria-describedby="adr-0206-takeover-disabled" onClick={() => onNavigate("shadowing")}>
                      Prise en main indisponible
                    </Button>
                    <Button size="sm" onClick={() => inspect(session.id)}>
                      Inspecter
                    </Button>
                  </span>
                </article>
              );
            })}
          </div>
        </>
      )}

      <Modal
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        variant="sheet"
        title={selected.id}
        titleClassName="mono"
        description={
          <>
            Inspection de la session — session simulée ; l'onglet « API réelle » interroge l'API publique
          </>
        }
        footer={
          <>
            <span className="inspect-foot-note">Maquette locale — aucune commande proxy ni action d'audit réelle.</span>
            <Button onClick={() => onNavigate("shadowing")} disabled={isTerminated}>
              Observer
            </Button>
            <Button onClick={() => onNavigate("shadowing")} disabled title="Désactivée : prérequis ADR-0206 non validés." aria-describedby="adr-0206-takeover-disabled">
              Prise en main indisponible
            </Button>
            <Button variant="danger" onClick={() => setConfirmOpen(true)} disabled={isTerminated}>
              Simuler la fin de session
            </Button>
          </>
        }
      >
        <div className="inspect-head">
          <div className="row">
            <Badge tone={isTerminated ? "neutral" : STATE_TONE[selected.state]} dot>
              {isTerminated ? "Terminated (simulé)" : STATE_LABEL[selected.state]}
            </Badge>
            {isLocked ? <Badge tone="warn">Verrouillée (simulé)</Badge> : null}
            <Badge tone={selected.breakGlass ? "danger" : "neutral"}>
              {selected.breakGlass ? "Break-Glass" : "Ordinaire"}
            </Badge>
            <Badge tone="info">{PROTOCOL_LABEL[selected.protocol]}</Badge>
          </div>
          <div className="inspect-copy">
            <Button
              variant="subtle"
              size="sm"
              onClick={copySessionId}
              aria-label="Copier l'identifiant de session"
            >
              <Copy size={14} /> {copied ? "Copié" : "Copier l'identifiant"}
            </Button>
            <div className="inspect-pager">
              <Button
                variant="subtle"
                size="icon"
                onClick={() => moveSession(-1)}
                disabled={selectedIndex <= 0}
                aria-label="Session précédente"
                title="Session précédente"
              >
                <ChevronLeft size={16} />
              </Button>
              <span className="tabular" aria-live="polite">
                {selectedIndex + 1} / {SESSIONS.length}
              </span>
              <Button
                variant="subtle"
                size="icon"
                onClick={() => moveSession(1)}
                disabled={selectedIndex >= SESSIONS.length - 1}
                aria-label="Session suivante"
                title="Session suivante"
              >
                <ChevronRight size={16} />
              </Button>
            </div>
          </div>
        </div>

        <div className="tabs">
          <TabList
            label="Sections de l'inspection"
            items={TABS}
            value={drawerTab}
            onChange={(value) => setDrawerTab(value as DrawerTab)}
          />
          <div
            className="tabs__panel"
            role="tabpanel"
            id={`panel-${drawerTab}`}
            aria-labelledby={`tab-${drawerTab}`}
          >
            {drawerTab === "summary" ? (
              <>
                <dl className="detail-list">
                  <dt>État</dt>
                  <dd>
                    <StateBadge state={selected.state} />
                    {selected.intervention ? (
                      <>
                        {" "}
                        <Badge tone="accent">
                          {INTERVENTION_LABEL[selected.intervention.mode]} par {selected.intervention.by}
                        </Badge>
                      </>
                    ) : null}
                  </dd>
                  <dt>Demandeur</dt>
                  <dd>
                    {selected.requester} <span className="muted">({selected.requesterId})</span>
                  </dd>
                  {selected.initiator ? (
                    <>
                      <dt>Initiateur (opérateur)</dt>
                      <dd>{selected.initiator} — session ouverte pour un tiers (ADR-0207)</dd>
                    </>
                  ) : null}
                  <dt>Identité d'exécution</dt>
                  <dd>
                    {selected.executionIdentity} <span className="muted">({selected.accountId})</span>
                  </dd>
                  <dt>Compte cible</dt>
                  <dd>
                    {selected.account} <span className="muted">({selected.accountId})</span>
                  </dd>
                  <dt>Hôte cible</dt>
                  <dd className="break">{selected.target}</dd>
                  <dt>Protocole</dt>
                  <dd>{PROTOCOL_LABEL[selected.protocol]}</dd>
                  <dt>Passerelle</dt>
                  <dd className="mono">{selected.gateway}</dd>
                  <dt>Durée</dt>
                  <dd className="tabular">{formatDuration(selected.durationMinutes)}</dd>
                  <dt>Justification</dt>
                  <dd>{selected.justification}</dd>
                  <dt>Ticket</dt>
                  <dd className="mono">{selected.ticket}</dd>
                  <dt>Créée à</dt>
                  <dd className="tabular">{selected.createdAt}</dd>
                  <dt>Échéance</dt>
                  <dd className="tabular">{selected.expiresAt}</dd>
                  <dt>Décision</dt>
                  <dd>{selected.decision}</dd>
                  <dt>Corrélation</dt>
                  <dd className="mono">{selected.correlationId}</dd>
                </dl>

                <div className="live-block">
                  <h3 className="surface__title">Télémétrie (proxy, simulée)</h3>
                  <dl className="detail-list">
                    <dt>RTT</dt>
                    <dd>
                      {selected.latencyMs === undefined
                        ? "Indisponible — non fourni par le proxy"
                        : `${selected.latencyMs} ms`}
                    </dd>
                    <dt>FPS</dt>
                    <dd>
                      {selected.fps === undefined
                        ? "Indisponible — non fourni par le proxy"
                        : `${selected.fps} i/s`}
                    </dd>
                    <dt>Débit</dt>
                    <dd>
                      {selected.bitrateMbps === undefined
                        ? "Indisponible — non fourni par le proxy"
                        : `${selected.bitrateMbps} Mbit/s`}
                    </dd>
                    <dt>Qualité de flux</dt>
                    <dd>{selected.quality ?? "Indisponible"}</dd>
                  </dl>
                  <p className="hint">
                    Les métriques ne sont affichées que lorsqu'elles sont fournies par le proxy ; sinon
                    « Indisponible », jamais une valeur d'exemple.
                  </p>
                </div>

                <div className="live-block">
                  <h3 className="surface__title">Redirections actives</h3>
                  <ul className="bullet-list">
                    {REDIRECTIONS_BY_PROTOCOL[selected.protocol].map((redirection) => (
                      <li key={redirection.id}>
                        {redirection.label} —{" "}
                        <Badge tone={REDIRECTION_TONE[redirection.state]}>
                          {REDIRECTION_LABEL[redirection.state]}
                        </Badge>
                        {redirection.detail ? <span className="muted"> ({redirection.detail})</span> : null}
                      </li>
                    ))}
                  </ul>
                </div>

                <div>
                  <Button onClick={refreshSnapshot} disabled={refreshing}>
                    <Refresh size={15} /> {refreshing ? "Actualisation locale…" : "Rafraîchir le détail (simulé)"}
                  </Button>
                </div>
              </>
            ) : null}

            {drawerTab === "control" ? (
              <>
                <Callout tone="info">
                  Les actions d'observation et de contrôle réel exigent une autorisation serveur réévaluée au moment
                  de l'action. La prise en main reste désactivée tant que le canal d'entrée RDP/VNC, l'attribution des
                  entrées/enregistrements aux identités réelles, le bandeau persistant avec consentement explicite et
                  la restitution E2E ne sont pas livrés et validés (ADR-0206).
                </Callout>
                {isTerminated ? (
                  <Callout tone="warning">
                    État terminé simulé dans l'interface. Aucun appel n'a été envoyé, aucune connexion réelle n'a été coupée et aucun événement d'audit n'a été écrit.
                  </Callout>
                ) : null}
                <div className="row">
                  <Button onClick={() => onNavigate("shadowing")} disabled={isTerminated}>
                    Observer (Shadow)
                  </Button>
                  <Button onClick={() => onNavigate("shadowing")} disabled title="Désactivée : prérequis ADR-0206 non validés." aria-describedby="adr-0206-takeover-disabled">
                    Prise en main indisponible
                  </Button>
                  <Button onClick={toggleLock} disabled={isTerminated}>
                    {isLocked || underIntervention ? "Effacer l'état local" : "Marquer verrouillée (maquette)"}
                  </Button>
                  <Button onClick={() => onNavigate("toolbar")} disabled={isTerminated}>
                    Ouvrir son écran
                  </Button>
                  <Button onClick={() => onNavigate("step-up")} disabled={isTerminated}>
                    Saisir un secret
                  </Button>
                  <Button variant="danger" onClick={() => setConfirmOpen(true)} disabled={isTerminated}>
                    Simuler la fin de session
                  </Button>
                </div>
                <p className="hint">
                  « Saisir un secret » demande un second facteur à chaque envoi ; le texte n'est jamais relu.
                </p>
                <h3 className="surface__title">Chronologie des commandes</h3>
                {selected.activity.length === 0 ? (
                  <div className="empty">Aucune commande enregistrée pour cette session.</div>
                ) : (
                  <ol className="activity-list">
                    {selected.activity.map((entry) => (
                      <li key={`${entry.at}-${entry.command}`} className="activity-item">
                        <time className="tabular">{entry.at}</time>
                        <code className="break">{entry.command}</code>
                      </li>
                    ))}
                  </ol>
                )}
                <p className="hint">20 entrées par page, 100 au plus — page 1 (simulée).</p>
              </>
            ) : null}

            {drawerTab === "security" ? (
              <dl className="detail-list">
                <dt>MFA appliquée</dt>
                <dd>Step-up MFA exigé pour l'observation et la prise en main (simulé).</dd>
                <dt>Presse-papiers / DLP</dt>
                <dd>
                  Coller vers la cible autorisé ; copier depuis la cible refusé (droit{" "}
                  <code>clipboard:from-target</code> absent).
                </dd>
                <dt>Mode d'accès</dt>
                <dd>Session interactive (lecture et écriture) — simulé.</dd>
                <dt>Enregistrement</dt>
                <dd>Actif — capture vidéo et événements, conservation WORM (simulé).</dd>
                <dt>Shadowing</dt>
                <dd>Autorisé avec consentement explicite de l'utilisateur (simulé).</dd>
                <dt>Prise en main</dt>
                <dd>Désactivée jusqu'à validation des prérequis canal d'entrée, attribution des entrées/enregistrements aux identités réelles, bandeau persistant et consentement explicite, restitution E2E (ADR-0206).</dd>
                <dt>Isolation</dt>
                <dd>Isolée — aucun accès direct à la cible depuis le navigateur (simulé).</dd>
                <dt>Approbation</dt>
                <dd>{selected.decision}</dd>
                <dt>Break-Glass</dt>
                <dd>
                  {selected.breakGlass
                    ? `Oui — référence ${selected.ticket} ; revue obligatoire sous 24 h.`
                    : "Non — session ordinaire."}
                </dd>
                <dt>Alertes</dt>
                <dd>Aucune alerte de session (simulé).</dd>
                <dt>Journal d'audit</dt>
                <dd>
                  Le lien vers le journal d'audit attend l'ADR-0212 et la route <code>GET /audit/events</code>.
                </dd>
              </dl>
            ) : null}

            {drawerTab === "activity" ? (
              <>
                <Callout tone="info">
                  Instantané daté du 21/12/2026 à {readClock(readCount)} — ce n'est pas un direct. Une lecture est
                  enregistrée à l'audit ; aucune donnée précédemment chargée n'est conservée après un refus.
                </Callout>
                <ol className="activity-list">
                  {auditEvents.map((event, index) => (
                    <li key={`${event.at}-${index}`} className="activity-item">
                      <time className="tabular">{event.at}</time>
                      <span className="break">{event.label}</span>
                    </li>
                  ))}
                </ol>
                <div className="row">
                  <Button
                    onClick={() =>
                      setActionNotice(
                        `Lien simulé vers le journal d'audit filtré sur correlation_id=${selected.correlationId} — GET /audit/events attend l'ADR-0212.`,
                      )
                    }
                  >
                    Voir dans le journal d'audit
                  </Button>
                  <Button onClick={() => onNavigate("replay")}>Ouvrir le replay</Button>
                </div>
              </>
            ) : null}

            {drawerTab === "real" ? <LiveInspectionPanel sessionId={selected.id} /> : null}
          </div>
        </div>
      </Modal>

      <Modal
        open={confirmOpen}
        onClose={() => setConfirmOpen(false)}
        variant="narrow"
        alert
        title="Simuler la fin de session ?"
        description={`La maquette va marquer la session de ${selected.requester} sur ${selected.account} (${selected.target}) comme terminée. Aucune connexion réelle ne sera interrompue.`}
        footer={
          <>
            <Button onClick={() => setConfirmOpen(false)}>Annuler</Button>
            <Button variant="danger" onClick={terminateSelected}>
              Confirmer l'état simulé
            </Button>
          </>
        }
      >
        <p className="secondary small">
          Cette confirmation modifie uniquement l'état visuel local de la maquette. Elle ne coupe aucun flux,
          n'écrit aucun événement d'audit et ne préjuge pas du résultat d'une future commande serveur.
        </p>
      </Modal>
    </div>
  );
}

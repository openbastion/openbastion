import { useMemo, useState } from "react";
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
import { ChevronLeft, ChevronRight, Refresh, Search } from "../design/icons";
import { PageHeader } from "../components/PageHeader";
import { LiveInspectionPanel } from "../components/LiveInspectionPanel";
import {
  PROTOCOL_LABEL,
  SESSIONS,
  SIMULATED_READ_BASE_MINUTES,
  SIMULATED_READ_LABEL,
  sessionById,
  type SessionProtocol,
} from "../fixtures/sessions";
import type { RouteId } from "../routes";

type DrawerTab = "summary" | "activity" | "control" | "security" | "real";
type ProtocolFilter = "all" | SessionProtocol;
type WindowFilter = "24h" | "7d" | "31d";

const WINDOW_LABEL: Record<WindowFilter, string> = {
  "24h": "Dernières 24 heures",
  "7d": "7 derniers jours",
  "31d": "31 derniers jours (maximum)",
};

const TABS: { id: DrawerTab; label: string }[] = [
  { id: "summary", label: "Résumé" },
  { id: "activity", label: "Activité" },
  { id: "control", label: "Contrôle" },
  { id: "security", label: "Sécurité" },
  { id: "real", label: "API réelle" },
];

function readClock(readCount: number): string {
  const total = SIMULATED_READ_BASE_MINUTES + readCount;
  const hours = Math.floor(total / 60) % 24;
  const minutes = total % 60;
  return `${String(hours).padStart(2, "0")}:${String(minutes).padStart(2, "0")}:12`;
}

export function SessionsScreen({
  onNavigate,
  initialDrawerOpen = false,
}: {
  onNavigate: (id: RouteId) => void;
  initialDrawerOpen?: boolean;
}) {
  const [protocol, setProtocol] = useState<ProtocolFilter>("all");
  const [text, setText] = useState("");
  const [windowFilter, setWindowFilter] = useState<WindowFilter>("24h");
  const [readCount, setReadCount] = useState(0);
  const [drawerOpen, setDrawerOpen] = useState(initialDrawerOpen);
  const [selectedId, setSelectedId] = useState<string>(SESSIONS[0].id);
  const [drawerTab, setDrawerTab] = useState<DrawerTab>("summary");
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [terminatedIds, setTerminatedIds] = useState<string[]>([]);

  const trimmed = text.trim();
  const textActive = trimmed.length >= 3;
  const filtered = useMemo(() => {
    const needle = trimmed.toLowerCase();
    return SESSIONS.filter((session) => {
      if (protocol !== "all" && session.protocol !== protocol) return false;
      if (textActive) {
        const haystack = [session.requester, session.account, session.target, session.ticket, session.id];
        if (!haystack.some((value) => value.toLowerCase().includes(needle))) return false;
      }
      return true;
    });
  }, [protocol, trimmed, textActive]);

  const selected = sessionById(selectedId) ?? SESSIONS[0];
  const selectedIndex = SESSIONS.findIndex((session) => session.id === selected.id);
  const isTerminated = terminatedIds.includes(selected.id);

  function inspect(id: string) {
    setSelectedId(id);
    setDrawerTab("summary");
    setConfirmOpen(false);
    setDrawerOpen(true);
  }

  function moveSession(delta: number) {
    const next = SESSIONS[selectedIndex + delta];
    if (!next) return;
    setSelectedId(next.id);
    setDrawerTab("summary");
    setConfirmOpen(false);
  }

  function clearFilters() {
    setProtocol("all");
    setText("");
    setWindowFilter("24h");
  }

  function terminateSelected() {
    setTerminatedIds((ids) => (ids.includes(selected.id) ? ids : [...ids, selected.id]));
    setConfirmOpen(false);
  }

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 01 · Sessions"
        title="Sessions actives que vous pouvez consulter"
        subtitle="Liste, filtres et tiroir d'inspection — maquette avec données simulées."
        hints={[
          "Chaque session lue au titre d'une politique est auditée ; la lecture est manuelle et datée.",
          "Pagination par curseur, 50 résultats au plus : « Suite » reste proposé tant que next n'est pas vide.",
        ]}
        actions={
          <Button variant="primary" onClick={() => setReadCount((count) => count + 1)}>
            <Refresh size={15} /> Actualiser (simulé)
          </Button>
        }
      />

      <p className="stat-line" role="status">
        <span className="pulse-dot" style={{ color: "var(--ok)" }} aria-hidden="true" />
        Dernière lecture : {SIMULATED_READ_LABEL} (simulée). Actualisée {readCount} fois dans cette maquette.
      </p>

      <Surface aria-label="Filtres de la liste">
        <div className="filter-grid">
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
            <Label htmlFor="session-filter-text">Texte</Label>
            <Input
              id="session-filter-text"
              value={text}
              onChange={(event) => setText(event.target.value)}
              placeholder="Demandeur, compte, ticket, identifiant"
              aria-describedby="session-filter-help"
            />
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
            Le texte filtre à partir de 3 caractères. Les 4 sessions simulées sont toutes dans la fenêtre choisie.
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
                    <th scope="col">Demandeur</th>
                    <th scope="col">Compte cible</th>
                    <th scope="col">Protocole</th>
                    <th scope="col">Statut</th>
                    <th scope="col">Échéance</th>
                    <th scope="col">Break-Glass</th>
                    <th scope="col">Ticket</th>
                    <th scope="col">Action</th>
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
                        <td>{session.requester}</td>
                        <td>
                          <span className="table__primary">{session.account}</span>
                          <span className="table__secondary">{session.target}</span>
                        </td>
                        <td>
                          <Badge tone="info">{PROTOCOL_LABEL[session.protocol]}</Badge>
                        </td>
                        <td>
                          <Badge tone={terminated ? "neutral" : "ok"} dot>
                            {terminated ? "Terminée (simulé)" : "Active"}
                          </Badge>
                        </td>
                        <td className="tabular">{session.expiresAt}</td>
                        <td>{session.breakGlass ? <Badge tone="danger">Urgence</Badge> : <span className="muted">Non</span>}</td>
                        <td className="mono">{session.ticket}</td>
                        <td>
                          <Button
                            size="sm"
                            onClick={(event) => {
                              event.stopPropagation();
                              inspect(session.id);
                            }}
                          >
                            Inspecter
                          </Button>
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
                <button
                  key={session.id}
                  type="button"
                  className="session-card"
                  aria-label={`Inspecter la session de ${session.requester} sur ${session.account}`}
                  onClick={() => inspect(session.id)}
                >
                  <span className="session-card__top">
                    <span className="session-card__who">{session.requester}</span>
                    <span className="row">
                      <Badge tone="info">{PROTOCOL_LABEL[session.protocol]}</Badge>
                      <Badge tone={terminated ? "neutral" : "ok"} dot>
                        {terminated ? "Terminée (simulé)" : "Active"}
                      </Badge>
                    </span>
                  </span>
                  <span>
                    <span className="table__primary">{session.account}</span>
                    <span className="table__secondary">{session.target}</span>
                  </span>
                  <span className="session-card__meta">
                    <span>Échéance {session.expiresAt}</span>
                    <span>Ticket {session.ticket}</span>
                    {session.breakGlass ? <Badge tone="danger">Urgence</Badge> : null}
                  </span>
                  <span className="row" style={{ justifyContent: "flex-end", color: "var(--accent)", fontSize: "0.8rem", fontWeight: 600 }}>
                    Inspecter <ChevronRight size={14} />
                  </span>
                </button>
              );
            })}
          </div>
        </>
      )}

      <Modal
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        variant="sheet"
        title="Inspection de la session"
        description={
          <>
            <span className="mono break">{selected.id}</span> — session simulée ; l'onglet « API réelle » interroge
            l'API publique
          </>
        }
      >
        <div className="inspect-head">
          <div className="row">
            <Badge tone={isTerminated ? "neutral" : "ok"} dot>
              {isTerminated ? "Terminée (simulé)" : "Active"}
            </Badge>
            <Badge tone={selected.breakGlass ? "danger" : "neutral"}>
              {selected.breakGlass ? "Break-Glass" : "Ordinaire"}
            </Badge>
            <Badge tone="info">{PROTOCOL_LABEL[selected.protocol]}</Badge>
          </div>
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
                  <dt>Compte cible</dt>
                  <dd>
                    {selected.account} <span className="muted">({selected.accountId})</span>
                  </dd>
                  <dt>Hôte cible</dt>
                  <dd className="break">{selected.target}</dd>
                  <dt>Protocole</dt>
                  <dd>{PROTOCOL_LABEL[selected.protocol]}</dd>
                  <dt>Demandeur</dt>
                  <dd>
                    {selected.requester} <span className="muted">({selected.requesterId})</span>
                  </dd>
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
                </dl>
                <div>
                  <Button onClick={() => setReadCount((count) => count + 1)}>
                    <Refresh size={15} /> Rafraîchir le détail (simulé)
                  </Button>
                </div>
              </>
            ) : null}

            {drawerTab === "activity" ? (
              <>
                <Callout tone="info">
                  Instantané daté du 21/12/2026 à {readClock(readCount)} — ce n'est pas un direct. Une lecture est
                  enregistrée à l'audit ; aucune donnée précédemment chargée n'est conservée après un refus.
                </Callout>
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
                <div>
                  <Button onClick={() => onNavigate("replay")}>Ouvrir le replay</Button>
                </div>
              </>
            ) : null}

            {drawerTab === "control" ? (
              <>
                {isTerminated ? (
                  <Callout tone="warning">
                    Session terminée (simulation). Aucun appel n'a été envoyé : dans le produit, la session serait coupée
                    immédiatement et l'action inscrite à l'audit.
                  </Callout>
                ) : (
                  <Callout tone="info">
                    Les actions d'écran et de secret restent soumises aux règles du serveur. Le tiroir ne révèle aucune
                    valeur secrète.
                  </Callout>
                )}
                <div className="row">
                  <Button onClick={() => onNavigate("toolbar")} disabled={isTerminated}>
                    Ouvrir son écran
                  </Button>
                  <Button onClick={() => onNavigate("step-up")} disabled={isTerminated}>
                    Saisir un secret
                  </Button>
                  <Button variant="danger" onClick={() => setConfirmOpen(true)} disabled={isTerminated}>
                    Terminer la session
                  </Button>
                </div>
                <p className="hint">
                  « Saisir un secret » demande un second facteur à chaque envoi ; le texte n'est jamais relu.
                </p>
              </>
            ) : null}

            {drawerTab === "security" ? (
              <dl className="detail-list">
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

            {drawerTab === "real" ? <LiveInspectionPanel sessionId={selected.id} /> : null}
          </div>
        </div>

        <Modal
          open={confirmOpen}
          onClose={() => setConfirmOpen(false)}
          variant="narrow"
          alert
          title="Terminer la session ?"
          description={`La session de ${selected.requester} sur ${selected.account} (${selected.target}) sera coupée immédiatement.`}
          footer={
            <>
              <Button onClick={() => setConfirmOpen(false)}>Annuler</Button>
              <Button variant="danger" onClick={terminateSelected}>
                Terminer la session
              </Button>
            </>
          }
        >
          <p className="secondary small">
            Les commandes en cours ne seront pas reprises et l'action sera inscrite à l'audit.
          </p>
        </Modal>
      </Modal>
    </div>
  );
}

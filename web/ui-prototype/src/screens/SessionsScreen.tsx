import { useMemo, useState } from "react";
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
  Input,
  Label,
  Select,
  Sheet,
  SheetContent,
  SheetDescription,
  SheetTitle,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  cn,
  detailListClass,
  emptyStateClass,
  filterBarClass,
  filterHelpClass,
  hintClass,
  surfaceClass,
  tableWrapClass,
} from "@openbastion/ui";
import { ChevronLeft, ChevronRight, Close } from "@openbastion/icons";
import {
  PROTOCOL_LABEL,
  SESSIONS,
  SIMULATED_READ_BASE_MINUTES,
  SIMULATED_READ_LABEL,
  sessionById,
  type SessionProtocol,
} from "../fixtures/sessions";
import type { RouteId } from "../routes";

type DrawerTab = "summary" | "activity" | "control" | "security";
type ProtocolFilter = "all" | SessionProtocol;
type WindowFilter = "24h" | "7d" | "31d";

const WINDOW_LABEL: Record<WindowFilter, string> = {
  "24h": "Dernières 24 heures",
  "7d": "7 derniers jours",
  "31d": "31 derniers jours (maximum)",
};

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
    <AppPage
      title="Sessions actives que vous pouvez consulter"
      subtitle="Liste, filtres et tiroir d'inspection — maquette avec données simulées."
      hints={[
        "Chaque session lue au titre d'une politique est auditée ; la lecture est manuelle et datée.",
        "Pagination par curseur, 50 résultats au plus : « Suite » reste proposé tant que next n'est pas vide.",
      ]}
      actions={
        <Button onClick={() => setReadCount((count) => count + 1)}>Actualiser (simulé)</Button>
      }
    >
      <p className={hintClass} role="status">
        Dernière lecture : {SIMULATED_READ_LABEL} (simulée). Actualisée {readCount} fois dans cette maquette.
      </p>

      <section className={surfaceClass} aria-label="Filtres de la liste">
        <div className={cn(filterBarClass, "grid gap-3 sm:grid-cols-3 sm:items-end")}>
          <div className="grid gap-1">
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
          <div className="grid gap-1">
            <Label htmlFor="session-filter-text">Texte</Label>
            <Input
              id="session-filter-text"
              value={text}
              onChange={(event) => setText(event.target.value)}
              placeholder="Demandeur, compte, ticket, identifiant"
              aria-describedby="session-filter-help"
            />
          </div>
          <div className="grid gap-1">
            <Label htmlFor="session-filter-window">Fenêtre de création</Label>
            <Select
              id="session-filter-window"
              value={windowFilter}
              onChange={(event) => setWindowFilter(event.target.value as WindowFilter)}
            >
              {(Object.keys(WINDOW_LABEL) as WindowFilter[]).map((key) => (
                <option key={key} value={key}>{WINDOW_LABEL[key]}</option>
              ))}
            </Select>
          </div>
        </div>
        <div className="px-[1.1rem] pb-[0.9rem]">
          <p id="session-filter-help" className={filterHelpClass}>
            Le texte filtre à partir de 3 caractères. Les 4 sessions simulées sont toutes dans la fenêtre choisie.
          </p>
          {trimmed.length > 0 && !textActive ? (
            <p className={filterHelpClass} role="status">Saisissez au moins 3 caractères pour filtrer.</p>
          ) : null}
        </div>
      </section>

      {filtered.length === 0 ? (
        <div className={emptyStateClass}>
          <div className="grid justify-items-center gap-2">
            <p className="m-0">Aucun résultat filtré.</p>
            <Button onClick={clearFilters}>Effacer les filtres</Button>
          </div>
        </div>
      ) : (
        <section className={surfaceClass} aria-label="Sessions actives">
          <Table containerClassName={tableWrapClass}>
            <TableHeader>
              <TableRow>
                <TableHead>Demandeur</TableHead>
                <TableHead>Compte cible</TableHead>
                <TableHead>Protocole</TableHead>
                <TableHead>Statut</TableHead>
                <TableHead>Échéance</TableHead>
                <TableHead>Break-Glass</TableHead>
                <TableHead>Ticket</TableHead>
                <TableHead>Action</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {filtered.map((session) => {
                const terminated = terminatedIds.includes(session.id);
                return (
                  <TableRow
                    key={session.id}
                    tabIndex={0}
                    className="cursor-pointer"
                    aria-label={`Session de ${session.requester} sur ${session.account}`}
                    onClick={() => inspect(session.id)}
                    onKeyDown={(event) => {
                      if (event.key === "Enter") {
                        event.preventDefault();
                        inspect(session.id);
                      }
                    }}
                  >
                    <TableCell>{session.requester}</TableCell>
                    <TableCell>
                      <span className="block font-medium">{session.account}</span>
                      <span className="block text-[0.78rem] text-fg-secondary">{session.target}</span>
                    </TableCell>
                    <TableCell>{PROTOCOL_LABEL[session.protocol]}</TableCell>
                    <TableCell>
                      <Badge tone={terminated ? "neutral" : "success"}>{terminated ? "Terminée (simulé)" : "Active"}</Badge>
                    </TableCell>
                    <TableCell className="tabular-nums">{session.expiresAt}</TableCell>
                    <TableCell>{session.breakGlass ? <Badge tone="danger">Urgence</Badge> : "Non"}</TableCell>
                    <TableCell>{session.ticket}</TableCell>
                    <TableCell>
                      <Button
                        variant="secondary"
                        onClick={(event) => {
                          event.stopPropagation();
                          inspect(session.id);
                        }}
                      >
                        Inspecter
                      </Button>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </section>
      )}

      <Sheet open={drawerOpen} onOpenChange={setDrawerOpen}>
        <SheetContent
          side="right"
          className="h-full max-h-none w-[min(52rem,calc(100vw-1.5rem))] rounded-none max-sm:w-full"
          aria-label="Inspection de la session"
        >
          <header className="flex items-start justify-between gap-3">
            <div className="min-w-0">
              <SheetTitle>Inspection de la session</SheetTitle>
              <SheetDescription>
                <span className="break-all font-mono">{selected.id}</span> — données simulées
              </SheetDescription>
            </div>
            <Button variant="ghost" onClick={() => setDrawerOpen(false)} aria-label="Fermer le tiroir">
              <Close size={16} />
            </Button>
          </header>

          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone={isTerminated ? "neutral" : "success"}>{isTerminated ? "Terminée (simulé)" : "Active"}</Badge>
              <Badge tone={selected.breakGlass ? "danger" : "neutral"}>{selected.breakGlass ? "Break-Glass" : "Ordinaire"}</Badge>
              <Badge tone="info">{PROTOCOL_LABEL[selected.protocol]}</Badge>
            </div>
            <div className="flex items-center gap-2">
              <Button
                variant="icon"
                onClick={() => moveSession(-1)}
                disabled={selectedIndex <= 0}
                aria-label="Session précédente"
                title="Session précédente"
              >
                <ChevronLeft size={16} />
              </Button>
              <span className="text-[0.8rem] tabular-nums text-fg-secondary" aria-live="polite">
                {selectedIndex + 1} / {SESSIONS.length}
              </span>
              <Button
                variant="icon"
                onClick={() => moveSession(1)}
                disabled={selectedIndex >= SESSIONS.length - 1}
                aria-label="Session suivante"
                title="Session suivante"
              >
                <ChevronRight size={16} />
              </Button>
            </div>
          </div>

          <Tabs value={drawerTab} onValueChange={(value) => setDrawerTab(value as DrawerTab)}>
            <TabsList aria-label="Sections de l'inspection">
              <TabsTrigger value="summary">Résumé</TabsTrigger>
              <TabsTrigger value="activity">Activité</TabsTrigger>
              <TabsTrigger value="control">Contrôle</TabsTrigger>
              <TabsTrigger value="security">Sécurité</TabsTrigger>
            </TabsList>

            <TabsContent value="summary">
              <dl className={detailListClass}>
                <dt>Compte cible</dt>
                <dd className="m-0">{selected.account} <span className="text-fg-secondary">({selected.accountId})</span></dd>
                <dt>Hôte cible</dt>
                <dd className="m-0 break-all">{selected.target}</dd>
                <dt>Protocole</dt>
                <dd className="m-0">{PROTOCOL_LABEL[selected.protocol]}</dd>
                <dt>Demandeur</dt>
                <dd className="m-0">{selected.requester} <span className="text-fg-secondary">({selected.requesterId})</span></dd>
                <dt>Justification</dt>
                <dd className="m-0">{selected.justification}</dd>
                <dt>Ticket</dt>
                <dd className="m-0">{selected.ticket}</dd>
                <dt>Créée à</dt>
                <dd className="m-0 tabular-nums">{selected.createdAt}</dd>
                <dt>Échéance</dt>
                <dd className="m-0 tabular-nums">{selected.expiresAt}</dd>
                <dt>Décision</dt>
                <dd className="m-0">{selected.decision}</dd>
              </dl>
              <div className="mt-3">
                <Button onClick={() => setReadCount((count) => count + 1)}>Rafraîchir le détail (simulé)</Button>
              </div>
            </TabsContent>

            <TabsContent value="activity">
              <Alert tone="info">
                Instantané daté du 21/12/2026 à {readClock(readCount)} — ce n'est pas un direct. Une lecture est
                enregistrée à l'audit ; aucune donnée précédemment chargée n'est conservée après un refus.
              </Alert>
              {selected.activity.length === 0 ? (
                <p className={emptyStateClass}>Aucune commande enregistrée pour cette session.</p>
              ) : (
                <ol className="m-0 grid list-none gap-1 p-0">
                  {selected.activity.map((entry) => (
                    <li
                      key={`${entry.at}-${entry.command}`}
                      className="flex flex-wrap gap-2 rounded-sm border border-edge bg-surface-muted px-3 py-2 text-[0.84rem]"
                    >
                      <span className="tabular-nums text-fg-secondary">{entry.at}</span>
                      <code className="break-all font-mono">{entry.command}</code>
                    </li>
                  ))}
                </ol>
              )}
              <p className={hintClass}>20 entrées par page, 100 au plus — page 1 (simulée).</p>
              <div className="mt-3">
                <Button onClick={() => onNavigate("replay")}>Ouvrir le replay</Button>
              </div>
            </TabsContent>

            <TabsContent value="control">
              {isTerminated ? (
                <Alert tone="warning">
                  Session terminée (simulation). Aucun appel n'a été envoyé : dans le produit, la session serait coupée
                  immédiatement et l'action inscrite à l'audit.
                </Alert>
              ) : (
                <Alert tone="info">
                  Les actions d'écran et de secret restent soumises aux règles du serveur. Le tiroir ne révèle aucune
                  valeur secrète.
                </Alert>
              )}
              <div className="mt-3 flex flex-wrap gap-2">
                <Button onClick={() => onNavigate("toolbar")} disabled={isTerminated}>Ouvrir son écran</Button>
                <Button onClick={() => onNavigate("step-up")} disabled={isTerminated}>Saisir un secret</Button>
                <Button variant="danger" onClick={() => setConfirmOpen(true)} disabled={isTerminated}>
                  Terminer la session
                </Button>
              </div>
              <p className={hintClass}>
                « Saisir un secret » demande un second facteur à chaque envoi ; le texte n'est jamais relu.
              </p>
            </TabsContent>

            <TabsContent value="security">
              <dl className={detailListClass}>
                <dt>Approbation</dt>
                <dd className="m-0">{selected.decision}</dd>
                <dt>Break-Glass</dt>
                <dd className="m-0">
                  {selected.breakGlass
                    ? `Oui — référence ${selected.ticket} ; revue obligatoire sous 24 h.`
                    : "Non — session ordinaire."}
                </dd>
                <dt>Alertes</dt>
                <dd className="m-0">Aucune alerte de session (simulé).</dd>
                <dt>Journal d'audit</dt>
                <dd className="m-0">
                  Le lien vers le journal d'audit attend l'ADR-0212 et la route <code>GET /audit/events</code>.
                </dd>
              </dl>
            </TabsContent>
          </Tabs>

          <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
            <AlertDialogContent>
              <AlertDialogTitle>Terminer la session ?</AlertDialogTitle>
              <AlertDialogDescription>
                La session de {selected.requester} sur {selected.account} ({selected.target}) sera coupée immédiatement.
                Les commandes en cours ne seront pas reprises et l'action sera inscrite à l'audit.
              </AlertDialogDescription>
              <div className="mt-2 flex flex-wrap justify-end gap-2">
                <AlertDialogCancel><Button>Annuler</Button></AlertDialogCancel>
                <AlertDialogAction><Button variant="danger" onClick={terminateSelected}>Terminer la session</Button></AlertDialogAction>
              </div>
            </AlertDialogContent>
          </AlertDialog>
        </SheetContent>
      </Sheet>
    </AppPage>
  );
}

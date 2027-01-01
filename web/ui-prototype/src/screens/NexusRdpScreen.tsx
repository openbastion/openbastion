import { useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode, type SVGProps } from "react";
import {
  Badge,
  Button,
  EmptyState,
  Input,
  Label,
  Modal,
  Select,
  Switch,
  TabList,
  cx,
} from "../design/ui";
import {
  AlertTriangle,
  Check,
  Close,
  Copy,
  FileTransfer,
  Key,
  List,
  Lock,
  Monitor,
  Pin,
  Play,
  Refresh,
  Search,
  Shield,
} from "../design/icons";
import { PageHeader } from "../components/PageHeader";
import {
  RDP_CREDENTIALS,
  RDP_FOLDERS,
  RDP_FOLDER_LABEL,
  RDP_INITIAL_CONNECTIONS,
  RDP_INITIAL_LATENCY_HISTORY,
  RDP_INITIAL_REMOTE_FILES,
  RDP_INITIAL_TERMINAL_LINES,
  RDP_INITIAL_TUNNELS,
  RDP_NEW_CONNECTION_TEMPLATE,
  RDP_PHYSICAL_MONITORS,
  RDP_PROFILES,
  RDP_REDIRECTIONS,
  RDP_SCALING_MODES,
  RDP_TUNNELS,
  makeAdHocConnection,
  type RdpConnection,
  type RdpFolderId,
  type RdpRedirectionKey,
  type RdpRemoteFile,
  type RdpTunnelKey,
  type RdpTunnelState,
} from "../fixtures/nexusRdp";

type NavKey = "all" | "pinned" | "vault" | RdpFolderId;
type ViewMode = "grid" | "list";
type DrawerTab = "general" | "display" | "resources" | "performance";
type ToastTone = "info" | "success";

interface ToastMessage {
  message: string;
  type: ToastTone;
}

const DRAWER_TABS = [
  { id: "general", label: "Général" },
  { id: "display", label: "Affichage et écrans" },
  { id: "resources", label: "Ressources locales" },
  { id: "performance", label: "Performance" },
];

function latencyTone(ms: number | null): "ok" | "warn" | "danger" | "muted" {
  if (ms === null) return "muted";
  if (ms < 30) return "ok";
  if (ms <= 90) return "warn";
  return "danger";
}

function sectionTitle(nav: NavKey): string {
  if (nav === "all") return "Tous les espaces de travail";
  if (nav === "pinned") return "Espaces épinglés";
  if (nav === "vault") return "Coffre d'identifiants";
  return RDP_FOLDER_LABEL[nav];
}

function redirectionIcon(key: RdpRedirectionKey): ReactNode {
  switch (key) {
    case "clipboard":
      return <Copy size={15} />;
    case "drives":
      return <HardDrive size={15} />;
    case "audio":
      return <Mic size={15} />;
    case "smartcard":
      return <Key size={15} />;
    case "usb":
      return <Usb size={15} />;
  }
}

export function NexusRdpScreen() {
  const [connections, setConnections] = useState<RdpConnection[]>(RDP_INITIAL_CONNECTIONS);
  const [activeNav, setActiveNav] = useState<NavKey>("all");
  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);
  const [viewMode, setViewMode] = useState<ViewMode>("grid");
  const [searchQuery, setSearchQuery] = useState("");
  const [adHocAddress, setAdHocAddress] = useState("");
  const [tunnels, setTunnels] = useState<RdpTunnelState>(RDP_INITIAL_TUNNELS);
  const [wakingIds, setWakingIds] = useState<Record<string, boolean>>({});

  // Tiroir de configuration
  const [editingConn, setEditingConn] = useState<RdpConnection | null>(null);
  const [drawerTab, setDrawerTab] = useState<DrawerTab>("general");

  // Session active
  const [openSessions, setOpenSessions] = useState<RdpConnection[]>([]);
  const [activeSessionId, setActiveSessionId] = useState<string | null>(null);
  const [hudPinned, setHudPinned] = useState(true);
  const [hudVisible, setHudVisible] = useState(true);
  const [sessionSwitcherOpen, setSessionSwitcherOpen] = useState(false);
  const [telemetryOpen, setTelemetryOpen] = useState(false);
  const [fileDrawerOpen, setFileDrawerOpen] = useState(false);
  const [keyboardCaptured, setKeyboardCaptured] = useState(true);
  const [isFullscreen, setIsFullscreen] = useState(false);
  const [reconnecting, setReconnecting] = useState(false);
  const [reconnectAttempt, setReconnectAttempt] = useState(1);
  const [toast, setToast] = useState<ToastMessage | null>(null);

  // Bureau distant simulé
  const [remoteFiles, setRemoteFiles] = useState<RdpRemoteFile[]>(RDP_INITIAL_REMOTE_FILES);
  const [terminalLines, setTerminalLines] = useState<string[]>(RDP_INITIAL_TERMINAL_LINES);
  const [liveLatency, setLiveLatency] = useState(14);
  const [latencyHistory, setLatencyHistory] = useState<number[]>(RDP_INITIAL_LATENCY_HISTORY);

  const searchInputRef = useRef<HTMLInputElement>(null);
  const timersRef = useRef<number[]>([]);
  const toastTimerRef = useRef<number | null>(null);

  useEffect(
    () => () => {
      timersRef.current.forEach((id) => window.clearTimeout(id));
      if (toastTimerRef.current !== null) window.clearTimeout(toastTimerRef.current);
    },
    [],
  );

  function schedule(callback: () => void, delay: number) {
    timersRef.current.push(window.setTimeout(callback, delay));
  }

  function showToast(message: string, type: ToastTone = "info") {
    setToast({ message, type });
    if (toastTimerRef.current !== null) window.clearTimeout(toastTimerRef.current);
    toastTimerRef.current = window.setTimeout(() => setToast(null), 3200);
  }

  // Ctrl/Cmd + K : retour au hub et focus sur la recherche.
  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        if (activeSessionId) setActiveSessionId(null);
        window.setTimeout(() => searchInputRef.current?.focus(), 60);
      }
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [activeSessionId]);

  // Gigue de latence simulée dans la session active.
  useEffect(() => {
    if (!activeSessionId || reconnecting) return;
    const base = openSessions.find((session) => session.id === activeSessionId)?.latency ?? 16;
    const id = window.setInterval(() => {
      const jitter = Math.floor(Math.random() * 7) - 3;
      const next = Math.max(4, base + jitter);
      setLiveLatency(next);
      setLatencyHistory((prev) => [...prev.slice(1), next]);
    }, 1500);
    return () => window.clearInterval(id);
  }, [activeSessionId, openSessions, reconnecting]);

  // HUD : masquage automatique après 3 s s'il n'est ni épinglé ni accompagné d'un panneau.
  useEffect(() => {
    if (!activeSessionId) return;
    if (hudPinned || sessionSwitcherOpen || telemetryOpen || fileDrawerOpen) {
      setHudVisible(true);
      return;
    }
    if (!hudVisible) return;
    const id = window.setTimeout(() => setHudVisible(false), 3000);
    return () => window.clearTimeout(id);
  }, [activeSessionId, hudPinned, sessionSwitcherOpen, telemetryOpen, fileDrawerOpen, hudVisible]);

  // Échap ferme les panneaux du HUD.
  useEffect(() => {
    if (!sessionSwitcherOpen && !telemetryOpen && !fileDrawerOpen) return;
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") {
        setSessionSwitcherOpen(false);
        setTelemetryOpen(false);
        setFileDrawerOpen(false);
      }
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [sessionSwitcherOpen, telemetryOpen, fileDrawerOpen]);

  function togglePin(id: string) {
    setConnections((prev) => prev.map((conn) => (conn.id === id ? { ...conn, pinned: !conn.pinned } : conn)));
  }

  function toggleTunnel(key: RdpTunnelKey) {
    const next = !tunnels[key];
    setTunnels((prev) => ({ ...prev, [key]: next }));
    const label = RDP_TUNNELS.find((tunnel) => tunnel.key === key)?.label ?? key;
    showToast(`${label} ${next ? "connecté" : "déconnecté"}`);
  }

  function handleWakeOnLan(conn: RdpConnection) {
    setWakingIds((prev) => ({ ...prev, [conn.id]: true }));
    showToast(`Paquet magique WoL envoyé à ${conn.name} (${conn.host})…`);
    schedule(() => {
      setConnections((prev) =>
        prev.map((item) => (item.id === conn.id ? { ...item, status: "online", latency: 9 } : item)),
      );
      setWakingIds((prev) => ({ ...prev, [conn.id]: false }));
      showToast(`${conn.name} est en ligne (9 ms)`, "success");
    }, 1800);
  }

  function handleConnect(conn: RdpConnection) {
    if (conn.status === "sleeping") {
      handleWakeOnLan(conn);
      return;
    }
    setOpenSessions((prev) => (prev.some((session) => session.id === conn.id) ? prev : [...prev, conn]));
    setActiveSessionId(conn.id);
    setLiveLatency(conn.latency ?? 15);
    setReconnecting(false);
    setSessionSwitcherOpen(false);
    setTelemetryOpen(false);
    setFileDrawerOpen(false);
    setHudVisible(true);
  }

  function handleAdHocConnect(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!adHocAddress.trim()) return;
    const conn = makeAdHocConnection(adHocAddress, `adhoc-${Date.now()}`);
    setAdHocAddress("");
    handleConnect(conn);
  }

  function handleDisconnect(id: string) {
    const remaining = openSessions.filter((session) => session.id !== id);
    setOpenSessions(remaining);
    if (activeSessionId === id) {
      setActiveSessionId(remaining.length > 0 ? remaining[remaining.length - 1].id : null);
    }
    showToast("Session déconnectée proprement (état distant préservé)");
  }

  function handleSimulateDrop() {
    setTelemetryOpen(false);
    setReconnecting(true);
    setReconnectAttempt(1);
    schedule(() => setReconnectAttempt(2), 1300);
    schedule(() => setReconnectAttempt(3), 2600);
    schedule(() => {
      setReconnecting(false);
      showToast("Flux UDP rétabli — 0 image perdue", "success");
    }, 3900);
  }

  function handleSendCtrlAltDel() {
    setTerminalLines((prev) => [
      ...prev.slice(0, -1),
      "PS C:\\Users\\Admin> [SAS] Secure Attention Sequence (Ctrl+Alt+Del) injected into Winlogon",
      "PS C:\\Users\\Admin> _",
    ]);
    showToast("Séquence d'attention sécurisée Ctrl+Alt+Del envoyée");
  }

  function handleSimulateFileUpload() {
    const newFile: RdpRemoteFile = {
      name: `release-patch-${Math.floor(100 + Math.random() * 900)}.zip`,
      size: "24,6 Mo",
      time: "À l'instant",
    };
    setRemoteFiles((prev) => [newFile, ...prev]);
    setTerminalLines((prev) => [
      ...prev.slice(0, -1),
      `PS C:\\Users\\Admin> [RDPDR] Synced "${newFile.name}" -> C:\\Users\\Admin\\Downloads\\`,
      "PS C:\\Users\\Admin> _",
    ]);
    showToast(`Artefact ${newFile.name} poussé vers Téléchargements distant`, "success");
  }

  function openNewConnectionDrawer() {
    setDrawerTab("general");
    setEditingConn({
      ...RDP_NEW_CONNECTION_TEMPLATE,
      id: `conn-${Date.now()}`,
      isNew: true,
      monitors: [...RDP_NEW_CONNECTION_TEMPLATE.monitors],
      redirection: { ...RDP_NEW_CONNECTION_TEMPLATE.redirection },
    });
  }

  function openConfig(conn: RdpConnection) {
    setDrawerTab("general");
    setEditingConn({ ...conn, monitors: [...conn.monitors], redirection: { ...conn.redirection } });
  }

  function updateEditing(patch: Partial<RdpConnection>) {
    setEditingConn((prev) => (prev ? { ...prev, ...patch } : prev));
  }

  function toggleMonitorSelection(monitorId: number) {
    setEditingConn((prev) => {
      if (!prev) return prev;
      const exists = prev.monitors.includes(monitorId);
      if (exists && prev.monitors.length === 1) return prev;
      const monitors = exists
        ? prev.monitors.filter((id) => id !== monitorId)
        : [...prev.monitors, monitorId].sort((a, b) => a - b);
      return { ...prev, monitors };
    });
  }

  function toggleRedirection(key: RdpRedirectionKey) {
    setEditingConn((prev) =>
      prev ? { ...prev, redirection: { ...prev.redirection, [key]: !prev.redirection[key] } } : prev,
    );
  }

  function saveConnectionConfig() {
    if (!editingConn) return;
    if (editingConn.isNew) {
      const clean: RdpConnection = { ...editingConn };
      delete clean.isNew;
      setConnections((prev) => [clean, ...prev]);
      showToast(`Espace de travail « ${clean.name} » créé`, "success");
    } else {
      setConnections((prev) => prev.map((conn) => (conn.id === editingConn.id ? editingConn : conn)));
      setOpenSessions((prev) => prev.map((session) => (session.id === editingConn.id ? editingConn : session)));
      showToast(`Configuration enregistrée pour ${editingConn.name}`, "success");
    }
    setEditingConn(null);
  }

  const filteredConnections = useMemo(() => {
    const query = searchQuery.trim().toLowerCase();
    return connections.filter((conn) => {
      const matchesSearch =
        query.length === 0 ||
        conn.name.toLowerCase().includes(query) ||
        conn.host.toLowerCase().includes(query) ||
        conn.os.toLowerCase().includes(query) ||
        RDP_FOLDER_LABEL[conn.folder].toLowerCase().includes(query);
      if (!matchesSearch) return false;
      if (activeNav === "all" || activeNav === "vault") return true;
      if (activeNav === "pinned") return conn.pinned;
      return conn.folder === activeNav;
    });
  }, [connections, searchQuery, activeNav]);

  const activeSession = openSessions.find((session) => session.id === activeSessionId);

  function renderHub() {
    const pinnedCount = connections.filter((conn) => conn.pinned).length;
    return (
      <div className="nx-rdp__workspace">
        <aside className="nx-rdp__sidebar" aria-label="Navigation des espaces de travail">
          <div className="nx-rdp__brand">
            {!sidebarCollapsed ? (
              <span className="nx-rdp__brand-id">
                <span className="nx-rdp__brand-mark">
                  <Monitor size={16} />
                </span>
                <span className="min-w-0">
                  <span className="nx-rdp__brand-name">NexusRDP</span>
                  <span className="nx-rdp__brand-tag">v4.2 OBSIDIAN</span>
                </span>
              </span>
            ) : null}
            <Button
              variant="ghost"
              size="icon"
              aria-label={sidebarCollapsed ? "Déplier la barre latérale" : "Replier la barre latérale"}
              aria-pressed={sidebarCollapsed}
              title={sidebarCollapsed ? "Déplier la barre latérale" : "Replier la barre latérale"}
              onClick={() => setSidebarCollapsed((value) => !value)}
            >
              {sidebarCollapsed ? <PanelLeftOpen size={16} /> : <PanelLeftClose size={16} />}
            </Button>
          </div>

          <nav className="nx-rdp__nav" aria-label="Filtres des espaces de travail">
            <button
              type="button"
              className="nx-rdp__nav-item"
              aria-pressed={activeNav === "all"}
              aria-label={sidebarCollapsed ? "Tous les espaces de travail" : undefined}
              onClick={() => setActiveNav("all")}
            >
              <span className="nx-rdp__nav-item-main">
                <Grid size={14} />
                {!sidebarCollapsed ? <span className="nx-rdp__nav-item-label">Tous les espaces de travail</span> : null}
              </span>
              {!sidebarCollapsed ? <span className="nx-rdp__nav-count">{connections.length}</span> : null}
            </button>
            <button
              type="button"
              className="nx-rdp__nav-item"
              aria-pressed={activeNav === "pinned"}
              aria-label={sidebarCollapsed ? "Épinglés" : undefined}
              onClick={() => setActiveNav("pinned")}
            >
              <span className="nx-rdp__nav-item-main">
                <Pin size={14} />
                {!sidebarCollapsed ? <span className="nx-rdp__nav-item-label">Épinglés</span> : null}
              </span>
              {!sidebarCollapsed ? <span className="nx-rdp__nav-count">{pinnedCount}</span> : null}
            </button>
          </nav>

          <div className="nx-rdp__group">
            {!sidebarCollapsed ? <span className="nx-rdp__group-label">Environnements</span> : null}
            <div className="nx-rdp__nav">
              {RDP_FOLDERS.map((folder) => (
                <button
                  key={folder}
                  type="button"
                  className="nx-rdp__nav-item"
                  aria-pressed={activeNav === folder}
                  aria-label={sidebarCollapsed ? RDP_FOLDER_LABEL[folder] : undefined}
                  onClick={() => setActiveNav(folder)}
                >
                  <span className="nx-rdp__nav-item-main">
                    <Folder size={14} />
                    {!sidebarCollapsed ? (
                      <span className="nx-rdp__nav-item-label">{RDP_FOLDER_LABEL[folder]}</span>
                    ) : null}
                  </span>
                </button>
              ))}
            </div>
          </div>

          <div className="nx-rdp__group">
            {!sidebarCollapsed ? <span className="nx-rdp__group-label">Sécurité</span> : null}
            <div className="nx-rdp__nav">
              <button
                type="button"
                className="nx-rdp__nav-item"
                aria-pressed={activeNav === "vault"}
                aria-label={sidebarCollapsed ? "Coffre d'identifiants" : undefined}
                onClick={() => setActiveNav("vault")}
              >
                <span className="nx-rdp__nav-item-main">
                  <Key size={14} />
                  {!sidebarCollapsed ? <span className="nx-rdp__nav-item-label">Coffre d'identifiants</span> : null}
                </span>
              </button>
            </div>
          </div>

          {!sidebarCollapsed ? (
            <div className="nx-rdp__tunnels">
              <span className="nx-rdp__tunnels-title">
                <Shield size={14} /> Maillage et passerelles
              </span>
              {RDP_TUNNELS.map((tunnel) => (
                <div key={tunnel.key} className="nx-rdp__tunnel-row">
                  <span>{tunnel.label}</span>
                  <Switch
                    checked={tunnels[tunnel.key]}
                    aria-label={`${tunnel.label} — ${tunnels[tunnel.key] ? "connecté" : "déconnecté"}`}
                    onChange={() => toggleTunnel(tunnel.key)}
                  />
                </div>
              ))}
            </div>
          ) : null}
        </aside>

        <div className="nx-rdp__main">
          <div className="nx-rdp__topbar">
            <div className="nx-rdp__search">
              <Search size={15} />
              <Label className="sr-only" htmlFor="nx-rdp-search">
                Filtrer les espaces de travail
              </Label>
              <Input
                id="nx-rdp-search"
                ref={searchInputRef}
                type="search"
                value={searchQuery}
                onChange={(event) => setSearchQuery(event.target.value)}
                placeholder="Filtrer par hôte, IP, OS ou dossier…"
              />
              <span className="nx-rdp__search-kbd" aria-hidden="true">
                ⌘K
              </span>
            </div>

            <form className="nx-rdp__adhoc" aria-label="Connexion rapide" onSubmit={handleAdHocConnect}>
              <div className="nx-rdp__adhoc-field">
                <Globe size={14} />
                <Label className="sr-only" htmlFor="nx-rdp-adhoc">
                  Adresse RDP
                </Label>
                <Input
                  id="nx-rdp-adhoc"
                  value={adHocAddress}
                  onChange={(event) => setAdHocAddress(event.target.value)}
                  placeholder="rdp://10.0.14.22:3389"
                />
              </div>
              <Button type="submit" size="sm">
                <ArrowUpRight size={14} /> Connexion rapide
              </Button>
            </form>

            <Button variant="primary" onClick={openNewConnectionDrawer}>
              <Plus size={15} /> Nouvel accès
            </Button>
          </div>

          {openSessions.length > 0 ? (
            <div className="nx-rdp__bgbanner">
              <span className="nx-rdp__bgbanner-state">
                <span className="nx-rdp__hud-live-dot" aria-hidden="true" />
                {openSessions.length} session{openSessions.length > 1 ? "s" : ""} active
                {openSessions.length > 1 ? "s" : ""} en arrière-plan
              </span>
              <span className="nx-rdp__bgbanner-list">
                {openSessions.map((session) => (
                  <Button key={session.id} size="sm" variant="primary" onClick={() => setActiveSessionId(session.id)}>
                    Reprendre {session.name}
                  </Button>
                ))}
              </span>
            </div>
          ) : null}

          <div className="nx-rdp__body">
            <div className="nx-rdp__section-head">
              <div className="min-w-0">
                <h2 className="nx-rdp__section-title">{sectionTitle(activeNav)}</h2>
                <p className="hint">
                  {activeNav === "vault"
                    ? "Tickets Kerberos, jetons Windows Hello et identités SSH adossés au matériel (simulé)."
                    : "Sélectionnez un hôte distant pour lancer une session de bureau accélérée UDP/H.264 (simulée)."}
                </p>
              </div>
              {activeNav !== "vault" ? (
                <div className="nx-rdp__view-toggle" role="group" aria-label="Mode d'affichage">
                  <Button
                    variant={viewMode === "grid" ? "primary" : "ghost"}
                    size="icon"
                    aria-pressed={viewMode === "grid"}
                    aria-label="Vue grille"
                    title="Vue grille"
                    onClick={() => setViewMode("grid")}
                  >
                    <Grid size={15} />
                  </Button>
                  <Button
                    variant={viewMode === "list" ? "primary" : "ghost"}
                    size="icon"
                    aria-pressed={viewMode === "list"}
                    aria-label="Vue liste"
                    title="Vue liste"
                    onClick={() => setViewMode("list")}
                  >
                    <List size={15} />
                  </Button>
                </div>
              ) : null}
            </div>

            {activeNav === "vault" ? (
              <div className="nx-rdp__cred-grid">
                {RDP_CREDENTIALS.map((cred) => (
                  <article key={cred.id} className="nx-rdp__cred-card">
                    <div className="nx-rdp__cred-id">
                      <span className="nx-rdp__cred-icon">
                        <Key size={18} />
                      </span>
                      <div className="min-w-0">
                        <div className="nx-rdp__cred-label">{cred.label}</div>
                        <div className="nx-rdp__cred-user">{cred.username}</div>
                        <div className="nx-rdp__cred-method">{cred.method}</div>
                      </div>
                    </div>
                    <div className="nx-rdp__cred-side">
                      <span className="nx-rdp__cred-used">Utilisé {cred.lastUsed}</span>
                      <Button
                        size="sm"
                        variant="subtle"
                        onClick={() => showToast(`Nom d'utilisateur ${cred.username} copié dans le presse-papiers`)}
                      >
                        Copier l'identifiant
                      </Button>
                    </div>
                  </article>
                ))}
              </div>
            ) : filteredConnections.length === 0 ? (
              <EmptyState>
                <p>Aucun espace de travail ne correspond à cette vue.</p>
                <Button
                  onClick={() => {
                    setSearchQuery("");
                    setActiveNav("all");
                  }}
                >
                  Tout afficher
                </Button>
              </EmptyState>
            ) : viewMode === "grid" ? (
              <div className="nx-rdp__cards">
                {filteredConnections.map((conn) => {
                  const waking = wakingIds[conn.id] === true;
                  return (
                    <article key={conn.id} className="nx-rdp__card">
                      <div className={cx("nx-rdp__card-preview", `nx-rdp__wp--${conn.wallpaper}`)}>
                        <div className="nx-rdp__card-preview-top">
                          <span className="nx-rdp__os-badge">{conn.os}</span>
                          <Button
                            variant="ghost"
                            size="icon"
                            aria-pressed={conn.pinned}
                            aria-label={conn.pinned ? `Désépingler ${conn.name}` : `Épingler ${conn.name}`}
                            title={conn.pinned ? "Désépingler" : "Épingler"}
                            onClick={() => togglePin(conn.id)}
                          >
                            <Pin size={14} />
                          </Button>
                        </div>
                        <div className="nx-rdp__card-preview-bottom">
                          <span className={cx("nx-rdp__latency", `nx-rdp__lat--${latencyTone(conn.latency)}`)}>
                            <span className="nx-rdp__dot" aria-hidden="true" />
                            {waking
                              ? "Réveil…"
                              : conn.status === "sleeping"
                                ? "En veille (WoL)"
                                : `${conn.latency} ms`}
                          </span>
                          <Button
                            variant="primary"
                            size="sm"
                            disabled={waking}
                            onClick={() => handleConnect(conn)}
                          >
                            {conn.status === "sleeping" ? (
                              <>
                                <Power size={13} /> Réveiller
                              </>
                            ) : (
                              <>
                                <Play size={13} /> Connecter
                              </>
                            )}
                          </Button>
                        </div>
                      </div>

                      <div className="nx-rdp__card-body">
                        <div className="nx-rdp__card-head">
                          <div className="min-w-0">
                            <h3 className="nx-rdp__card-name">{conn.name}</h3>
                            <p className="nx-rdp__card-meta">
                              {conn.host}:{conn.port} · {conn.user}
                            </p>
                          </div>
                          <Button
                            variant="ghost"
                            size="icon"
                            aria-label={`Configurer ${conn.name}`}
                            title="Configurer la connexion"
                            onClick={() => openConfig(conn)}
                          >
                            <Settings size={15} />
                          </Button>
                        </div>
                        <div className="nx-rdp__card-foot">
                          <span>
                            <Folder size={13} /> {RDP_FOLDER_LABEL[conn.folder]}
                          </span>
                          <span className="mono">
                            {conn.monitors.length} {conn.monitors.length > 1 ? "écrans" : "écran"} ·{" "}
                            {conn.profile.toUpperCase()}
                          </span>
                        </div>
                      </div>
                    </article>
                  );
                })}
              </div>
            ) : (
              <div className="nx-rdp__table-wrap">
                <table className="nx-rdp__table">
                  <caption className="sr-only">Espaces de travail RDP simulés</caption>
                  <thead>
                    <tr>
                      <th scope="col">Espace de travail</th>
                      <th scope="col">Hôte / point de terminaison</th>
                      <th scope="col">OS</th>
                      <th scope="col">Télémétrie</th>
                      <th scope="col" style={{ textAlign: "right" }}>
                        Actions
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {filteredConnections.map((conn) => {
                      const waking = wakingIds[conn.id] === true;
                      return (
                        <tr key={conn.id}>
                          <td>{conn.name}</td>
                          <td className="mono">
                            {conn.host}:{conn.port}
                          </td>
                          <td>{conn.os}</td>
                          <td className="mono">
                            <span className={`nx-rdp__lat-text--${latencyTone(conn.latency)}`}>
                              {waking
                                ? "Réveil…"
                                : conn.status === "sleeping"
                                  ? "En veille"
                                  : `${conn.latency} ms`}
                            </span>
                          </td>
                          <td>
                            <div className="nx-rdp__table-actions">
                              <Button
                                variant="ghost"
                                size="icon"
                                aria-label={`Configurer ${conn.name}`}
                                title="Configurer la connexion"
                                onClick={() => openConfig(conn)}
                              >
                                <Settings size={15} />
                              </Button>
                              <Button
                                variant="primary"
                                size="sm"
                                disabled={waking}
                                onClick={() => handleConnect(conn)}
                              >
                                {conn.status === "sleeping" ? (
                                  <>
                                    <Power size={13} /> Réveiller
                                  </>
                                ) : (
                                  <>
                                    <Play size={13} /> Connecter
                                  </>
                                )}
                              </Button>
                            </div>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </div>
      </div>
    );
  }

  function renderSession(session: RdpConnection) {
    const tone = latencyTone(liveLatency);
    return (
      <div className="nx-rdp__session">
        {!hudVisible ? (
          <button
            type="button"
            className="nx-rdp__hud-wake"
            onMouseEnter={() => setHudVisible(true)}
            onFocus={() => setHudVisible(true)}
            onClick={() => setHudVisible(true)}
          >
            Afficher le HUD
          </button>
        ) : null}

        <div
          className={cx("nx-rdp__hud", !hudVisible && "is-hidden")}
          role="toolbar"
          aria-label="HUD de la session distante"
          onFocusCapture={() => setHudVisible(true)}
        >
          <Button
            variant={hudPinned ? "primary" : "ghost"}
            size="sm"
            aria-pressed={hudPinned}
            aria-label={hudPinned ? "Détacher le HUD (masquage automatique)" : "Épingler le HUD"}
            title={hudPinned ? "Détacher le HUD (masquage auto)" : "Épingler le HUD"}
            onClick={() => {
              setHudPinned((value) => !value);
              setHudVisible(true);
            }}
          >
            {hudPinned ? <Pin size={13} /> : <PinOff size={13} />}
            <span className="nx-rdp__hide-sm">{hudPinned ? "Épinglé" : "Épingler"}</span>
          </Button>

          <span className="nx-rdp__hud-sep" aria-hidden="true" />

          <div className="nx-rdp__hud-dropdown">
            <button
              type="button"
              className="nx-rdp__hud-session"
              aria-expanded={sessionSwitcherOpen}
              aria-haspopup="true"
              onClick={() => {
                setSessionSwitcherOpen((value) => !value);
                setTelemetryOpen(false);
                setFileDrawerOpen(false);
              }}
            >
              <span className="nx-rdp__hud-live-dot" aria-hidden="true" />
              <span>{session.name}</span>
              <span className="nx-rdp__hud-session-monitors">
                ({session.monitors.length} {session.monitors.length > 1 ? "écrans" : "écran"})
              </span>
              <ChevronDown size={13} />
            </button>

            {sessionSwitcherOpen ? (
              <div className="nx-rdp__panel" role="group" aria-label="Sessions actives">
                <span className="nx-rdp__panel-label">Sessions actives ({openSessions.length})</span>
                {openSessions.map((item) => (
                  <div
                    key={item.id}
                    className={cx("nx-rdp__session-row", item.id === session.id && "is-current")}
                  >
                    <button
                      type="button"
                      className="nx-rdp__session-pick"
                      onClick={() => {
                        setActiveSessionId(item.id);
                        setSessionSwitcherOpen(false);
                        setHudVisible(true);
                      }}
                    >
                      <span
                        className={cx("nx-rdp__dot", `nx-rdp__lat-text--${latencyTone(item.latency)}`)}
                        aria-hidden="true"
                      />
                      <span className="min-w-0">
                        <span className="nx-rdp__session-name">{item.name}</span>
                        <span className="nx-rdp__session-host">{item.host}</span>
                      </span>
                    </button>
                    <Button
                      variant="ghost"
                      size="icon"
                      aria-label={`Déconnecter ${item.name}`}
                      title="Déconnecter la session"
                      onClick={() => handleDisconnect(item.id)}
                    >
                      <Close size={13} />
                    </Button>
                  </div>
                ))}
                <Button
                  variant="subtle"
                  size="sm"
                  block
                  onClick={() => {
                    setSessionSwitcherOpen(false);
                    setActiveSessionId(null);
                  }}
                >
                  <Grid size={14} /> Retour au hub de connexions
                </Button>
              </div>
            ) : null}
          </div>

          <span className="nx-rdp__hud-sep" aria-hidden="true" />

          <div className="nx-rdp__hud-dropdown">
            <button
              type="button"
              className="nx-rdp__hud-telemetry"
              aria-expanded={telemetryOpen}
              aria-haspopup="true"
              onClick={() => {
                setTelemetryOpen((value) => !value);
                setSessionSwitcherOpen(false);
                setFileDrawerOpen(false);
              }}
            >
              <Activity size={14} />
              <span className={`nx-rdp__lat-text--${tone}`}>{liveLatency} ms</span>
              <span className="nx-rdp__hud-telemetry-sep">•</span>
              <span>60 i/s</span>
              <span className="nx-rdp__hud-telemetry-sep nx-rdp__hide-sm">•</span>
              <span className="nx-rdp__hide-sm">UDP</span>
            </button>

            {telemetryOpen ? (
              <div className="nx-rdp__panel" role="group" aria-label="Télémétrie du flux">
                <div className="nx-rdp__panel-head">
                  <span>Télémétrie du flux</span>
                  <Badge tone="ok">H.264 / AVC 444</Badge>
                </div>
                <div className="nx-rdp__panel-head">
                  <span className="nx-rdp__panel-label">Historique de latence RTT</span>
                  <span className="nx-rdp__panel-label">Gigue : 1,4 ms</span>
                </div>
                <div className="nx-rdp__bars" aria-hidden="true">
                  {latencyHistory.map((value, index) => (
                    <span
                      key={index}
                      className={cx("nx-rdp__bar", value >= 30 && "nx-rdp__bar--warn")}
                      style={{ height: `${Math.min(100, Math.max(20, value * 2))}%` }}
                    />
                  ))}
                </div>
                <span className="sr-only" role="status">
                  Latence courante {liveLatency} ms
                </span>
                <div className="nx-rdp__meter-grid">
                  <div className="nx-rdp__meter">
                    <span>Descendant</span>
                    14,2 Mbit/s
                  </div>
                  <div className="nx-rdp__meter">
                    <span>Perte de paquets</span>
                    0,00 %
                  </div>
                </div>
                <Button variant="subtle" size="sm" block onClick={handleSimulateDrop}>
                  <AlertTriangle size={14} /> Simuler une coupure réseau
                </Button>
              </div>
            ) : null}
          </div>

          <span className="nx-rdp__hud-sep" aria-hidden="true" />

          <Button variant="ghost" size="sm" title="Envoyer Ctrl+Alt+Del" onClick={handleSendCtrlAltDel}>
            <span className="mono">Ctrl+Alt+Del</span>
          </Button>

          <div className="nx-rdp__hud-dropdown">
            <Button
              variant="ghost"
              size="sm"
              aria-expanded={fileDrawerOpen}
              aria-haspopup="true"
              title="Presse-papiers et transfert de fichiers"
              onClick={() => {
                setFileDrawerOpen((value) => !value);
                setSessionSwitcherOpen(false);
                setTelemetryOpen(false);
              }}
            >
              <Upload size={14} /> <span className="nx-rdp__hide-sm">Fichiers</span>
            </Button>

            {fileDrawerOpen ? (
              <div className="nx-rdp__panel nx-rdp__panel--right" role="group" aria-label="Fichiers distants">
                <div className="nx-rdp__panel-head">
                  <span>Redirection de lecteur RDP</span>
                  <Badge tone="ok">Synchronisation bidirectionnelle</Badge>
                </div>
                <p className="hint">
                  Poussez des fichiers directement vers <code>C:\Users\Admin\Downloads</code>.
                </p>
                <button type="button" className="nx-rdp__dropzone" onClick={handleSimulateFileUpload}>
                  <Upload size={15} />
                  <span>Cliquez pour pousser un artefact de build d'exemple</span>
                </button>
                <div className="nx-rdp__remote-files">
                  {remoteFiles.map((file, index) => (
                    <div key={`${file.name}-${index}`} className="nx-rdp__remote-file">
                      <span className="nx-rdp__remote-file-name">
                        <FileTransfer size={13} />
                        <span>{file.name}</span>
                      </span>
                      <span className="nx-rdp__remote-file-size">{file.size}</span>
                    </div>
                  ))}
                </div>
              </div>
            ) : null}
          </div>

          <Button
            variant="ghost"
            size="icon"
            aria-label="Capturer le viewport distant"
            title="Capturer le viewport distant"
            onClick={() => showToast("Viewport distant capturé (3840×2160) dans le presse-papiers local", "success")}
          >
            <Camera size={15} />
          </Button>

          <Button
            variant="ghost"
            size="sm"
            aria-pressed={keyboardCaptured}
            aria-label={
              keyboardCaptured
                ? "Clavier capturé par l'OS distant — basculer vers l'OS local"
                : "Clavier routé vers l'OS local — basculer vers l'OS distant"
            }
            title="Basculer la capture des raccourcis système"
            onClick={() => {
              const next = !keyboardCaptured;
              setKeyboardCaptured(next);
              showToast(
                next
                  ? "Raccourcis système (Win/Alt+Tab) capturés par l'OS distant"
                  : "Raccourcis système routés vers l'OS local",
              );
            }}
          >
            {keyboardCaptured ? <Lock size={13} /> : <Unlock size={13} />}
            <span className="nx-rdp__hide-sm">{keyboardCaptured ? "Clavier : distant" : "Clavier : local"}</span>
          </Button>

          <span className="nx-rdp__hud-sep" aria-hidden="true" />

          <Button
            variant="ghost"
            size="icon"
            aria-pressed={isFullscreen}
            aria-label={isFullscreen ? "Quitter le plein écran simulé" : "Passer en plein écran simulé"}
            title={isFullscreen ? "Quitter le plein écran (simulé)" : "Plein écran (simulé)"}
            onClick={() => setIsFullscreen((value) => !value)}
          >
            {isFullscreen ? <Minimize size={15} /> : <Maximize size={15} />}
          </Button>

          <Button variant="danger" size="sm" onClick={() => handleDisconnect(session.id)}>
            <Close size={13} /> Déconnecter
          </Button>
        </div>

        <div
          className={cx(
            "nx-rdp__desktop",
            `nx-rdp__wp--${session.wallpaper}`,
            isFullscreen && "is-expanded",
            reconnecting && "is-reconnecting",
          )}
          onMouseMove={(event) => {
            if (hudVisible) return;
            const rect = event.currentTarget.getBoundingClientRect();
            if (event.clientY - rect.top < 40) setHudVisible(true);
          }}
        >
          <div className="nx-rdp__desktop-icons">
            <div className="nx-rdp__desktop-icon">
              <span className="nx-rdp__desktop-icon-box">
                <Monitor size={20} />
              </span>
              <span>Ce PC</span>
            </div>
            <button
              type="button"
              className="nx-rdp__desktop-icon"
              onClick={() => {
                setFileDrawerOpen(true);
                setSessionSwitcherOpen(false);
                setTelemetryOpen(false);
              }}
            >
              <span className="nx-rdp__desktop-icon-box">
                <Folder size={20} />
              </span>
              <span>Téléchargements</span>
            </button>
          </div>

          <div className="nx-rdp__windows">
            <section className="nx-rdp__window" aria-label="Terminal distant simulé">
              <div className="nx-rdp__window-bar">
                <span className="nx-rdp__window-title">
                  <Terminal size={14} /> Administrator: PowerShell 7 — {session.name}
                </span>
                <span className="nx-rdp__window-dots" aria-hidden="true">
                  <i />
                  <i />
                  <i />
                </span>
              </div>
              <div className="nx-rdp__terminal" role="log" aria-label="Sortie du terminal distant simulé">
                {terminalLines.map((line, index) => (
                  <span
                    key={index}
                    className={cx("nx-rdp__terminal-line", line.startsWith("PS ") && "is-prompt")}
                  >
                    {line || "\u00A0"}
                  </span>
                ))}
              </div>
            </section>

            <section className="nx-rdp__window" aria-label="Fichiers du dossier Téléchargements distant">
              <div className="nx-rdp__window-bar">
                <span className="nx-rdp__window-title">
                  <Folder size={14} /> C:\Users\Admin\Downloads
                </span>
              </div>
              <div className="nx-rdp__window-files">
                {remoteFiles.map((file, index) => (
                  <div key={`${file.name}-${index}`} className="nx-rdp__window-file">
                    <span className="min-w-0">
                      <span className="nx-rdp__window-file-name">{file.name}</span>
                      <span className="nx-rdp__window-file-time">{file.time}</span>
                    </span>
                    <span className="nx-rdp__window-file-size">{file.size}</span>
                  </div>
                ))}
              </div>
            </section>
          </div>

          <div className="nx-rdp__taskbar">
            <div className="nx-rdp__taskbar-left">
              <span className="nx-rdp__taskbar-start" aria-hidden="true">
                ⊞
              </span>
              <span>{session.os}</span>
              <span className="nx-rdp__taskbar-meta nx-rdp__hide-sm">Échelle dynamique EDID : active</span>
            </div>
            <div className="nx-rdp__taskbar-right">
              <span>{session.user}</span>
              <span className="nx-rdp__taskbar-time">21:14</span>
            </div>
          </div>

          {reconnecting ? (
            <div className="nx-rdp__reconnect" role="alertdialog" aria-label="Connexion interrompue">
              <div className="nx-rdp__reconnect-card">
                <span className="nx-rdp__reconnect-icon">
                  <Refresh size={20} />
                </span>
                <span className="nx-rdp__reconnect-title">Connexion interrompue</span>
                <p className="nx-rdp__reconnect-text">
                  Le flux de paquets s'est figé sur <span className="mono">{session.host}</span>. Préservation de
                  l'état du framebuffer distant…
                </p>
                <div className="nx-rdp__reconnect-attempt" role="status">
                  Tentative de reconnexion UDP automatique (tentative {reconnectAttempt}/5)…
                </div>
                <Button variant="ghost" size="sm" onClick={() => handleDisconnect(session.id)}>
                  Abandonner et retourner au hub
                </Button>
              </div>
            </div>
          ) : null}
        </div>
      </div>
    );
  }

  function renderDrawer(conn: RdpConnection) {
    return (
      <Modal
        open
        onClose={() => setEditingConn(null)}
        variant="sheet"
        title={conn.isNew ? "Nouvel espace de travail distant" : `Configurer ${conn.name}`}
        description={<span className="nx-rdp__drawer-title-sub">{conn.host}</span>}
        footer={
          <>
            <Button onClick={() => setEditingConn(null)}>Annuler</Button>
            <Button variant="primary" onClick={saveConnectionConfig}>
              <Check size={14} /> Enregistrer l'espace de travail
            </Button>
          </>
        }
      >
        <div className="tabs">
          <TabList
            label="Sections de configuration"
            items={DRAWER_TABS}
            value={drawerTab}
            onChange={(id) => setDrawerTab(id as DrawerTab)}
          />
          <div
            className="tabs__panel"
            role="tabpanel"
            id={`panel-${drawerTab}`}
            aria-labelledby={`tab-${drawerTab}`}
          >
            <div className="nx-rdp__drawer-body">
              {drawerTab === "general" ? (
                <>
                  <div className="field">
                    <Label htmlFor="nx-rdp-conn-name">Nom de l'espace de travail</Label>
                    <Input
                      id="nx-rdp-conn-name"
                      value={conn.name}
                      onChange={(event) => updateEditing({ name: event.target.value })}
                    />
                  </div>
                  <div className="form-grid form-grid--2">
                    <div className="field">
                      <Label htmlFor="nx-rdp-conn-host">Nom d'hôte / IPv4</Label>
                      <Input
                        id="nx-rdp-conn-host"
                        className="mono"
                        value={conn.host}
                        onChange={(event) => updateEditing({ host: event.target.value })}
                      />
                    </div>
                    <div className="field">
                      <Label htmlFor="nx-rdp-conn-port">Port</Label>
                      <Input
                        id="nx-rdp-conn-port"
                        className="mono"
                        type="number"
                        min={1}
                        max={65535}
                        value={conn.port}
                        onChange={(event) => updateEditing({ port: Number(event.target.value) || 3389 })}
                      />
                    </div>
                  </div>
                  <div className="field">
                    <Label htmlFor="nx-rdp-conn-user">Identifiant / utilisateur</Label>
                    <Input
                      id="nx-rdp-conn-user"
                      className="mono"
                      value={conn.user}
                      onChange={(event) => updateEditing({ user: event.target.value })}
                    />
                  </div>
                  <div className="field">
                    <Label htmlFor="nx-rdp-conn-folder">Dossier d'environnement</Label>
                    <Select
                      id="nx-rdp-conn-folder"
                      value={conn.folder}
                      onChange={(event) => updateEditing({ folder: event.target.value as RdpFolderId })}
                    >
                      {RDP_FOLDERS.map((folder) => (
                        <option key={folder} value={folder}>
                          {RDP_FOLDER_LABEL[folder]}
                        </option>
                      ))}
                    </Select>
                  </div>
                </>
              ) : null}

              {drawerTab === "display" ? (
                <>
                  <div className="field">
                    <span className="label">Topologie multi-écrans</span>
                    <p className="hint">
                      Cliquez sur les écrans physiques ci-dessous pour étendre le bureau distant sur les écrans
                      sélectionnés.
                    </p>
                    <div className="nx-rdp__monitors">
                      {RDP_PHYSICAL_MONITORS.map((monitor) => (
                        <button
                          key={monitor.id}
                          type="button"
                          className={cx("nx-rdp__monitor", `nx-rdp__monitor--${monitor.shape}`)}
                          aria-pressed={conn.monitors.includes(monitor.id)}
                          aria-label={`${monitor.name} — ${monitor.res}`}
                          title={`${monitor.name} — ${monitor.res}`}
                          onClick={() => toggleMonitorSelection(monitor.id)}
                        >
                          <span className="nx-rdp__monitor-id">{monitor.id}</span>
                          <span className="nx-rdp__monitor-res">{monitor.res.split("•")[0].trim()}</span>
                        </button>
                      ))}
                    </div>
                    <p className="hint mono">
                      Étendue active : {conn.monitors.length} écran(s) sélectionné(s)
                    </p>
                  </div>

                  <div className="field">
                    <span className="label">Résolution et échelle DPI</span>
                    <div className="nx-rdp__mode-list">
                      {RDP_SCALING_MODES.map((mode) => (
                        <button
                          key={mode.id}
                          type="button"
                          className="nx-rdp__mode-card"
                          aria-pressed={conn.scaling === mode.id}
                          onClick={() => updateEditing({ scaling: mode.id })}
                        >
                          <span className="nx-rdp__mode-title">{mode.title}</span>
                          <span className="nx-rdp__mode-desc">{mode.desc}</span>
                        </button>
                      ))}
                    </div>
                  </div>
                </>
              ) : null}

              {drawerTab === "resources" ? (
                <div className="nx-rdp__mode-list">
                  {RDP_REDIRECTIONS.map((item) => {
                    const enabled = conn.redirection[item.key];
                    return (
                      <label key={item.key} className="nx-rdp__redirection">
                        <span className="nx-rdp__redirection-main">
                          <span className={cx("nx-rdp__redirection-icon", enabled && "is-on")}>
                            {redirectionIcon(item.key)}
                          </span>
                          <span className="nx-rdp__redirection-text">
                            <span className="nx-rdp__redirection-title">{item.label}</span>
                            <span className="nx-rdp__redirection-desc">{item.desc}</span>
                          </span>
                        </span>
                        <Switch
                          checked={enabled}
                          aria-label={item.label}
                          onChange={() => toggleRedirection(item.key)}
                        />
                      </label>
                    );
                  })}
                </div>
              ) : null}

              {drawerTab === "performance" ? (
                <div className="nx-rdp__mode-list">
                  {RDP_PROFILES.map((profile) => (
                    <button
                      key={profile.id}
                      type="button"
                      className="nx-rdp__mode-card"
                      aria-pressed={conn.profile === profile.id}
                      onClick={() => updateEditing({ profile: profile.id })}
                    >
                      <span className="nx-rdp__mode-title">{profile.title}</span>
                      <span className="nx-rdp__mode-desc">{profile.desc}</span>
                    </button>
                  ))}
                </div>
              ) : null}
            </div>
          </div>
        </div>
      </Modal>
    );
  }

  return (
    <div className="screen nx-rdp">
      <PageHeader
        eyebrow="Chapitre 18 · Parcours — Sessions"
        title="Nexus RDP — bureau distant"
        subtitle="Hub de connexion et session de bureau distant simulée : dossiers, épinglés, tunnels, réveil WoL, tiroir de configuration, HUD flottant, télémétrie, fichiers et reconnexion."
        hints={[
          "Tout est simulé : aucune connexion RDP réelle n'est ouverte et aucun paquet n'est émis.",
          "Le HUD se replie après 3 s s'il n'est ni épinglé ni accompagné d'un panneau ; le bord haut de l'écran ou le focus clavier le ramène.",
          "Ctrl+K ramène au hub et donne le focus à la recherche ; une session en arrière-plan reste ouverte.",
        ]}
      />

      {toast ? (
        <div className={cx("nx-rdp__toast", toast.type === "success" && "nx-rdp__toast--success")} role="status">
          <span className="nx-rdp__toast-dot" aria-hidden="true" />
          <span>{toast.message}</span>
        </div>
      ) : null}

      {activeSession ? renderSession(activeSession) : renderHub()}

      {editingConn ? renderDrawer(editingConn) : null}
    </div>
  );
}

/* ---------- Icônes locales (même patron que design/icons.tsx, sans modifier icons.tsx) ---------- */

type IconProps = SVGProps<SVGSVGElement> & { size?: number };

function Svg({ size = 16, children, ...props }: IconProps & { children: ReactNode }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
      {...props}
    >
      {children}
    </svg>
  );
}

const Folder = (p: IconProps) => (
  <Svg {...p}>
    <path d="M3.5 7.5a2 2 0 0 1 2-2h4l2 2.2h7a2 2 0 0 1 2 2v7.8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z" />
  </Svg>
);

const Plus = (p: IconProps) => (
  <Svg {...p}>
    <path d="M12 5v14M5 12h14" />
  </Svg>
);

const Settings = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="12" cy="12" r="3" />
    <path d="M12 3.5v2.2M12 18.3v2.2M4.6 7.8l1.9 1.1M17.5 15.1l1.9 1.1M4.6 16.2l1.9-1.1M17.5 8.9l1.9-1.1" />
  </Svg>
);

const Power = (p: IconProps) => (
  <Svg {...p}>
    <path d="M12 4v8" />
    <path d="M7.2 7.4a7 7 0 1 0 9.6 0" />
  </Svg>
);

const ChevronDown = (p: IconProps) => (
  <Svg {...p}>
    <path d="m6 9.5 6 6 6-6" />
  </Svg>
);

const Activity = (p: IconProps) => (
  <Svg {...p}>
    <path d="M3.5 12.5h3.6l2.2-6 4 12 2.2-6h4.9" />
  </Svg>
);

const Upload = (p: IconProps) => (
  <Svg {...p}>
    <path d="M12 16.5V5.5M7.8 9.6 12 5.4l4.2 4.2M4.5 19.5h15" />
  </Svg>
);

const Camera = (p: IconProps) => (
  <Svg {...p}>
    <path d="M4 8.5h3l1.4-2h7.2l1.4 2h3a1 1 0 0 1 1 1v8a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1v-8a1 1 0 0 1 1-1z" />
    <circle cx="12" cy="13" r="3.2" />
  </Svg>
);

const Maximize = (p: IconProps) => (
  <Svg {...p}>
    <path d="M9 4.5H4.5V9M15 4.5h4.5V9M9 19.5H4.5V15M15 19.5h4.5V15" />
  </Svg>
);

const Minimize = (p: IconProps) => (
  <Svg {...p}>
    <path d="M4.5 9H9V4.5M19.5 9H15V4.5M4.5 15H9v4.5M19.5 15H15v4.5" />
  </Svg>
);

const Terminal = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3" y="4.5" width="18" height="15" rx="2" />
    <path d="m7 10 2.5 2.5L7 15M12.5 15H17" />
  </Svg>
);

const HardDrive = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3.5" y="6" width="17" height="12" rx="2" />
    <path d="M7 14.5h.01M10 14.5h.01M14 10h3" />
  </Svg>
);

const Mic = (p: IconProps) => (
  <Svg {...p}>
    <rect x="9.2" y="3.5" width="5.6" height="10" rx="2.8" />
    <path d="M5.5 11.5a6.5 6.5 0 0 0 13 0M12 18v2.5" />
  </Svg>
);

const Usb = (p: IconProps) => (
  <Svg {...p}>
    <path d="M12 3.5v15M12 8.5 9 6.2M12 11.5l3-2.3M9.5 19.5h5" />
    <circle cx="12" cy="20.3" r="1.2" />
  </Svg>
);

const Grid = (p: IconProps) => (
  <Svg {...p}>
    <rect x="4" y="4" width="6.5" height="6.5" rx="1.4" />
    <rect x="13.5" y="4" width="6.5" height="6.5" rx="1.4" />
    <rect x="4" y="13.5" width="6.5" height="6.5" rx="1.4" />
    <rect x="13.5" y="13.5" width="6.5" height="6.5" rx="1.4" />
  </Svg>
);

const PanelLeftClose = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3.5" y="4.5" width="17" height="15" rx="2" />
    <path d="M9 4.5v15M15.5 9.5 13 12l2.5 2.5" />
  </Svg>
);

const PanelLeftOpen = (p: IconProps) => (
  <Svg {...p}>
    <rect x="3.5" y="4.5" width="17" height="15" rx="2" />
    <path d="M9 4.5v15M13 9.5 15.5 12 13 14.5" />
  </Svg>
);

const Globe = (p: IconProps) => (
  <Svg {...p}>
    <circle cx="12" cy="12" r="8.5" />
    <path d="M3.5 12h17M12 3.5c2.4 2.4 3.6 5.3 3.6 8.5s-1.2 6.1-3.6 8.5c-2.4-2.4-3.6-5.3-3.6-8.5s1.2-6.1 3.6-8.5z" />
  </Svg>
);

const ArrowUpRight = (p: IconProps) => (
  <Svg {...p}>
    <path d="M7 17 17 7M9 7h8v8" />
  </Svg>
);

const Unlock = (p: IconProps) => (
  <Svg {...p}>
    <rect x="5" y="10.5" width="14" height="9.5" rx="2" />
    <path d="M8 10.5V8a4 4 0 0 1 7.5-1.8" />
  </Svg>
);

const PinOff = (p: IconProps) => (
  <Svg {...p}>
    <path d="M9 4h6l-1 5 3 3v2H7v-2l3-3z" />
    <path d="M12 14v6M4 4l16 16" />
  </Svg>
);

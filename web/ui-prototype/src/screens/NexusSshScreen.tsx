import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
  type SVGProps,
} from "react";
import { Button, EmptyState, Input, Label, Select, Switch, TabList, cx } from "../design/ui";
import { ArrowLeft, Check, Close, Copy, Key, List, Play, Search, Shield, Terminal } from "../design/icons";
import { PageHeader } from "../components/PageHeader";
import {
  INITIAL_SFTP_FILES,
  INITIAL_SSH_HOSTS,
  SSH_FOLDERS,
  SSH_KEYS,
  SSH_SNIPPETS,
  createDraftHost,
  createQuickHost,
  createTunnel,
  createUploadedFile,
  initialSessionLogs,
  simulateCommand,
  splitRam,
  withoutDraftFlag,
  type DraftSshHost,
  type SftpFile,
  type SshHost,
  type TerminalLine,
} from "../fixtures/nexusSsh";

/* ---------- Icônes locales (absentes de ../design/icons, même patron SVG) ---------- */
type IconProps = SVGProps<SVGSVGElement> & { size?: number };

function LocalIcon({ size = 16, children, ...props }: IconProps & { children: ReactNode }) {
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

const Server = (p: IconProps) => (
  <LocalIcon {...p}>
    <rect x="3.5" y="4" width="17" height="7" rx="2" />
    <rect x="3.5" y="13" width="17" height="7" rx="2" />
    <path d="M7 7.5h.01M7 16.5h.01" />
  </LocalIcon>
);

const Star = ({ filled, ...p }: IconProps & { filled?: boolean }) => (
  <LocalIcon {...p}>
    <path
      d="m12 3.5 2.6 5.4 5.9.8-4.3 4.1 1 5.9L12 16.9l-5.2 2.8 1-5.9-4.3-4.1 5.9-.8z"
      fill={filled ? "currentColor" : "none"}
    />
  </LocalIcon>
);

const Folder = (p: IconProps) => (
  <LocalIcon {...p}>
    <path d="M3.5 7.5a2 2 0 0 1 2-2h3.2l1.8 2.2h8a2 2 0 0 1 2 2v7.8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z" />
  </LocalIcon>
);

const Plus = (p: IconProps) => (
  <LocalIcon {...p}>
    <path d="M12 5v14M5 12h14" />
  </LocalIcon>
);

const Settings = (p: IconProps) => (
  <LocalIcon {...p}>
    <circle cx="12" cy="12" r="3" />
    <path d="M12 3v2.2M12 18.8V21M4.2 7.5l1.9 1.1M17.9 15.4l1.9 1.1M4.2 16.5l1.9-1.1M17.9 8.6l1.9-1.1" />
  </LocalIcon>
);

const LayoutGrid = (p: IconProps) => (
  <LocalIcon {...p}>
    <rect x="4" y="4" width="7" height="7" rx="1.5" />
    <rect x="13" y="4" width="7" height="7" rx="1.5" />
    <rect x="4" y="13" width="7" height="7" rx="1.5" />
    <rect x="13" y="13" width="7" height="7" rx="1.5" />
  </LocalIcon>
);

const PanelLeftClose = (p: IconProps) => (
  <LocalIcon {...p}>
    <rect x="3.5" y="4.5" width="17" height="15" rx="2" />
    <path d="M9 4.5v15M15.5 9.5 13 12l2.5 2.5" />
  </LocalIcon>
);

const PanelLeftOpen = (p: IconProps) => (
  <LocalIcon {...p}>
    <rect x="3.5" y="4.5" width="17" height="15" rx="2" />
    <path d="M9 4.5v15M13 9.5 15.5 12 13 14.5" />
  </LocalIcon>
);

const ArrowUpRight = (p: IconProps) => (
  <LocalIcon {...p}>
    <path d="M7 17 17 7M9 7h8v8" />
  </LocalIcon>
);

const HardDrive = (p: IconProps) => (
  <LocalIcon {...p}>
    <rect x="3.5" y="5" width="17" height="14" rx="2" />
    <path d="M3.5 12h17M7 15.5h.01M10 15.5h.01" />
  </LocalIcon>
);

const FileCode = (p: IconProps) => (
  <LocalIcon {...p}>
    <path d="M6.5 3.5h7l4 4v13h-11z" />
    <path d="M13.5 3.5v4h4M10 12l-1.5 2 1.5 2M14 12l1.5 2-1.5 2" />
  </LocalIcon>
);

const Download = (p: IconProps) => (
  <LocalIcon {...p}>
    <path d="M12 4v11M7.5 10.5 12 15l4.5-4.5M4.5 19.5h15" />
  </LocalIcon>
);

const Upload = (p: IconProps) => (
  <LocalIcon {...p}>
    <path d="M12 15V4M7.5 8.5 12 4l4.5 4.5M4.5 19.5h15" />
  </LocalIcon>
);

const Columns = (p: IconProps) => (
  <LocalIcon {...p}>
    <rect x="3.5" y="4.5" width="17" height="15" rx="2" />
    <path d="M12 4.5v15" />
  </LocalIcon>
);

const Radio = (p: IconProps) => (
  <LocalIcon {...p}>
    <circle cx="12" cy="12" r="2.2" />
    <path d="M7.8 7.8a6 6 0 0 0 0 8.4M16.2 7.8a6 6 0 0 1 0 8.4M5 5a10 10 0 0 0 0 14M19 5a10 10 0 0 1 0 14" />
  </LocalIcon>
);

const Code2 = (p: IconProps) => (
  <LocalIcon {...p}>
    <path d="m9 7-5 5 5 5M15 7l5 5-5 5" />
  </LocalIcon>
);

const Network = (p: IconProps) => (
  <LocalIcon {...p}>
    <rect x="9" y="3.5" width="6" height="5" rx="1.5" />
    <rect x="3" y="15.5" width="6" height="5" rx="1.5" />
    <rect x="15" y="15.5" width="6" height="5" rx="1.5" />
    <path d="M12 8.5V12M6 15.5V12h12v3.5" />
  </LocalIcon>
);

/* ---------- Constantes d'écran ---------- */
const NAV_ALL = "all";
const NAV_PINNED = "pinned";
const NAV_KEYCHAIN = "keychain";

type DrawerTab = "connection" | "tunnels" | "advanced";
type ViewMode = "grid" | "list";
type ToastTone = "info" | "success";

const DRAWER_TABS: { id: DrawerTab; label: string }[] = [
  { id: "connection", label: "Connexion & auth" },
  { id: "tunnels", label: "Redirection de ports" },
  { id: "advanced", label: "Bastion & Mosh" },
];

interface ToastMessage {
  message: string;
  tone: ToastTone;
}

function navTitle(nav: string): string {
  if (nav === NAV_ALL) return "Tous les hôtes";
  if (nav === NAV_PINNED) return "Épinglés";
  if (nav === NAV_KEYCHAIN) return "Trousseau SSH";
  return nav;
}

export function NexusSshScreen() {
  const [hosts, setHosts] = useState<SshHost[]>(INITIAL_SSH_HOSTS);
  const [activeNav, setActiveNav] = useState<string>(NAV_ALL);
  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);
  const [viewMode, setViewMode] = useState<ViewMode>("grid");
  const [searchQuery, setSearchQuery] = useState("");
  const [quickConnectInput, setQuickConnectInput] = useState("");
  const [agentActive, setAgentActive] = useState(true);

  const [editingHost, setEditingHost] = useState<DraftSshHost | null>(null);
  const [drawerTab, setDrawerTab] = useState<DrawerTab>("connection");

  const [openTabs, setOpenTabs] = useState<SshHost[]>([]);
  const [activeTabId, setActiveTabId] = useState<string | null>(null);
  const [splitPaneHostId, setSplitPaneHostId] = useState<string | null>(null);
  const [broadcastInput, setBroadcastInput] = useState(false);
  const [sftpOpen, setSftpOpen] = useState(false);
  const [snippetsOpen, setSnippetsOpen] = useState(false);
  const [tunnelsOpen, setTunnelsOpen] = useState(false);

  const [terminalLogs, setTerminalLogs] = useState<Record<string, TerminalLine[]>>({});
  const [commandInputs, setCommandInputs] = useState<Record<string, string>>({});
  const [sftpFiles, setSftpFiles] = useState<SftpFile[]>(INITIAL_SFTP_FILES);
  const [toast, setToast] = useState<ToastMessage | null>(null);

  const searchInputRef = useRef<HTMLInputElement>(null);
  const workspaceRef = useRef<HTMLDivElement>(null);
  const toastTimer = useRef<number | null>(null);

  const drawerOpen = editingHost !== null;

  /* ---------- Toasts ---------- */
  function showToast(message: string, tone: ToastTone = "info") {
    if (toastTimer.current !== null) window.clearTimeout(toastTimer.current);
    setToast({ message, tone });
    toastTimer.current = window.setTimeout(() => setToast(null), 3000);
  }

  useEffect(() => {
    return () => {
      if (toastTimer.current !== null) window.clearTimeout(toastTimer.current);
    };
  }, []);

  /* ---------- Raccourci ⌘K / Ctrl+K : retour au hub et focus sur la recherche ---------- */
  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setActiveTabId(null);
        window.setTimeout(() => searchInputRef.current?.focus(), 50);
      }
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  /* ---------- Échap ferme le tiroir de configuration ---------- */
  useEffect(() => {
    if (!drawerOpen) return;
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") setEditingHost(null);
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [drawerOpen]);

  /* ---------- Défilement interne des terminaux (jamais la page) ---------- */
  useEffect(() => {
    const panes = workspaceRef.current?.querySelectorAll<HTMLElement>(".nx-ssh-term");
    panes?.forEach((pane) => {
      pane.scrollTop = pane.scrollHeight;
    });
  }, [terminalLogs, activeTabId, splitPaneHostId]);

  /* ---------- Sessions ---------- */
  function ensureSessionLogs(host: SshHost) {
    setTerminalLogs((prev) => (prev[host.id] ? prev : { ...prev, [host.id]: initialSessionLogs(host) }));
  }

  function handleConnect(host: SshHost) {
    ensureSessionLogs(host);
    setOpenTabs((prev) => (prev.some((tab) => tab.id === host.id) ? prev : [...prev, host]));
    setActiveTabId(host.id);
    setSnippetsOpen(false);
    setTunnelsOpen(false);
  }

  function handleQuickConnect(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const raw = quickConnectInput.trim();
    if (!raw) return;
    const newHost = createQuickHost(raw, `quick-${Date.now()}`);
    setQuickConnectInput("");
    handleConnect(newHost);
  }

  function handleCloseTab(id: string) {
    const remaining = openTabs.filter((tab) => tab.id !== id);
    setOpenTabs(remaining);
    if (splitPaneHostId === id) {
      setSplitPaneHostId(null);
      setBroadcastInput(false);
    }
    if (activeTabId === id) {
      setActiveTabId(remaining.length > 0 ? remaining[remaining.length - 1].id : null);
    }
  }

  function executeCommandOnHost(host: SshHost, cmd: string) {
    const trimmed = cmd.trim();
    const promptStr = `${host.user}@${host.name}:~$ ${trimmed}`;
    const output = simulateCommand(host, trimmed);
    if (output === null) {
      setTerminalLogs((prev) => ({ ...prev, [host.id]: [] }));
      return;
    }
    setTerminalLogs((prev) => ({
      ...prev,
      [host.id]: [
        ...(prev[host.id] ?? []),
        { kind: "prompt", text: promptStr },
        ...output.map((text): TerminalLine => ({ kind: "output", text })),
      ],
    }));
  }

  function handleTerminalSubmit(event: FormEvent<HTMLFormElement>, targetHost: SshHost) {
    event.preventDefault();
    const cmd = commandInputs[targetHost.id] ?? "";
    if (broadcastInput && splitPaneHostId) {
      openTabs
        .filter((tab) => tab.id === activeTabId || tab.id === splitPaneHostId)
        .forEach((tab) => executeCommandOnHost(tab, cmd));
    } else {
      executeCommandOnHost(targetHost, cmd);
    }
    setCommandInputs((prev) => ({ ...prev, [targetHost.id]: "" }));
  }

  /* ---------- Hôtes ---------- */
  function togglePin(hostId: string) {
    const update = (list: SshHost[]) =>
      list.map((host) => (host.id === hostId ? { ...host, pinned: !host.pinned } : host));
    setHosts(update);
    setOpenTabs(update);
  }

  function toggleTunnel(hostId: string, tunnelId: string) {
    const update = (list: SshHost[]) =>
      list.map((host) =>
        host.id === hostId
          ? {
              ...host,
              tunnels: host.tunnels.map((tunnel) =>
                tunnel.id === tunnelId ? { ...tunnel, active: !tunnel.active } : tunnel,
              ),
            }
          : host,
      );
    setHosts(update);
    setOpenTabs(update);
    showToast("Règle de redirection de ports mise à jour", "success");
  }

  function openNewHostDrawer() {
    setDrawerTab("connection");
    setEditingHost(createDraftHost(`ssh-${Date.now()}`));
  }

  function openEditDrawer(host: SshHost) {
    setDrawerTab("connection");
    setEditingHost({
      ...host,
      tunnels: host.tunnels.map((tunnel) => ({ ...tunnel })),
    });
  }

  function updateDraft(patch: Partial<DraftSshHost>) {
    setEditingHost((prev) => (prev ? { ...prev, ...patch } : prev));
  }

  function saveHostConfig() {
    if (!editingHost) return;
    const clean = withoutDraftFlag(editingHost);
    if (editingHost.isNew) {
      setHosts((prev) => [clean, ...prev]);
      showToast(`Hôte « ${clean.name} » ajouté`, "success");
    } else {
      setHosts((prev) => prev.map((host) => (host.id === clean.id ? clean : host)));
      setOpenTabs((prev) => prev.map((tab) => (tab.id === clean.id ? clean : tab)));
      showToast(`Configuration enregistrée pour ${clean.name}`, "success");
    }
    setEditingHost(null);
  }

  /* ---------- Espace de travail : split, SFTP ---------- */
  function toggleSplit(activeHost: SshHost) {
    if (splitPaneHostId) {
      setSplitPaneHostId(null);
      setBroadcastInput(false);
      return;
    }
    const other = openTabs.find((tab) => tab.id !== activeHost.id) ?? hosts.find((host) => host.id !== activeHost.id);
    if (!other) return;
    ensureSessionLogs(other);
    setOpenTabs((prev) => (prev.some((tab) => tab.id === other.id) ? prev : [...prev, other]));
    setSplitPaneHostId(other.id);
  }

  function handleUpload() {
    const uploaded = createUploadedFile();
    setSftpFiles((prev) => [uploaded, ...prev]);
    showToast(`Transféré ${uploaded.name} via SFTP`, "success");
  }

  /* ---------- Filtrage ---------- */
  const filteredHosts = useMemo(() => {
    const query = searchQuery.trim().toLowerCase();
    return hosts.filter((host) => {
      const matchesSearch =
        query === "" ||
        [host.name, host.host, host.distro, host.user].some((value) => value.toLowerCase().includes(query));
      if (!matchesSearch) return false;
      if (activeNav === NAV_ALL) return true;
      if (activeNav === NAV_PINNED) return host.pinned;
      return host.folder === activeNav;
    });
  }, [hosts, searchQuery, activeNav]);

  const activeHost = openTabs.find((tab) => tab.id === activeTabId);
  const splitHost = openTabs.find((tab) => tab.id === splitPaneHostId);

  /* ---------- Rendu : terminal ---------- */
  function renderTerminalPane(host: SshHost, isSecondary: boolean) {
    const logs = terminalLogs[host.id] ?? [];
    return (
      <div key={host.id} className="nx-ssh-pane">
        <div className="nx-ssh-pane__bar">
          <div className="nx-ssh-pane__meta">
            <span className="nx-ssh-pane__id">
              <span className="nx-ssh-pane__dot" aria-hidden="true" />
              {host.user}@{host.host}
            </span>
            <span>Jump : {host.jumpHost}</span>
            {host.moshEnabled ? <span className="nx-ssh-pane__mosh">MOSH UDP</span> : null}
          </div>
          <div className="nx-ssh-pane__meta">
            <span>CPU {host.stats.cpu}</span>
            <span>RAM {splitRam(host.stats.ram)}</span>
            <span className="nx-ssh-pane__latency">{host.latency} ms</span>
            {isSecondary ? (
              <button
                type="button"
                className="nx-ssh-pane__close"
                aria-label="Fermer le panneau scindé"
                title="Fermer le panneau scindé"
                onClick={() => {
                  setSplitPaneHostId(null);
                  setBroadcastInput(false);
                }}
              >
                <Close size={12} />
              </button>
            ) : null}
          </div>
        </div>

        <div className="nx-ssh-term" role="log" aria-label={`Sortie du terminal ${host.name}`}>
          {logs.map((entry, index) => (
            <div key={index} className={cx("nx-ssh-term__line", `nx-ssh-term__line--${entry.kind}`)}>
              {entry.kind === "system" ? "→ " : ""}
              {entry.text}
            </div>
          ))}
        </div>

        <form className="nx-ssh-prompt" onSubmit={(event) => handleTerminalSubmit(event, host)}>
          <label className="sr-only" htmlFor={`nx-ssh-cmd-${host.id}`}>
            Commande à exécuter sur {host.name}
          </label>
          <span className="nx-ssh-prompt__sig" aria-hidden="true">
            {host.user}@{host.name}:~$
          </span>
          <input
            id={`nx-ssh-cmd-${host.id}`}
            className="nx-ssh-prompt__input"
            type="text"
            value={commandInputs[host.id] ?? ""}
            onChange={(event) => setCommandInputs((prev) => ({ ...prev, [host.id]: event.target.value }))}
            placeholder={
              broadcastInput && splitPaneHostId
                ? "Mode broadcast actif (envoi vers tous les terminaux ouverts)…"
                : "Tapez une commande (ls, docker ps, df, ss, uptime, clear)…"
            }
            autoComplete="off"
            spellCheck={false}
            autoFocus={!isSecondary}
          />
          {broadcastInput && splitPaneHostId ? <span className="nx-ssh-prompt__broadcast">BROADCAST</span> : null}
        </form>
      </div>
    );
  }

  /* ---------- Rendu : espace de travail ---------- */
  function renderWorkspace(active: SshHost) {
    const activeTunnels = active.tunnels.filter((tunnel) => tunnel.active).length;
    return (
      <div className="nx-ssh-workspace" ref={workspaceRef}>
        <div className="nx-ssh-wsbar">
          <div className="nx-ssh-wsbar__left">
            <button
              type="button"
              className="nx-ssh-hubbtn"
              title="Retour au hub SSH"
              onClick={() => setActiveTabId(null)}
            >
              <ArrowLeft size={13} /> <span>Hub</span>
            </button>

            {openTabs.map((tab) => {
              const isCurrent = tab.id === active.id;
              return (
                <div key={tab.id} className={cx("nx-ssh-tab", isCurrent && "is-current")}>
                  <button
                    type="button"
                    className="nx-ssh-tab__main"
                    aria-current={isCurrent ? "true" : undefined}
                    onClick={() => setActiveTabId(tab.id)}
                  >
                    <span className="nx-ssh-tab__dot" aria-hidden="true" />
                    <span className="nx-ssh-tab__name">{tab.name}</span>
                  </button>
                  <button
                    type="button"
                    className="nx-ssh-tab__close"
                    aria-label={`Fermer la session ${tab.name}`}
                    title="Fermer la session"
                    onClick={() => handleCloseTab(tab.id)}
                  >
                    <Close size={11} />
                  </button>
                </div>
              );
            })}
          </div>

          <div className="nx-ssh-wsbar__right">
            <button
              type="button"
              className={cx("nx-ssh-tool", splitPaneHostId && "is-active")}
              aria-pressed={Boolean(splitPaneHostId)}
              title="Scinder le terminal (split)"
              onClick={() => toggleSplit(active)}
            >
              <Columns size={13} /> <span>Split</span>
            </button>

            {splitPaneHostId ? (
              <button
                type="button"
                className={cx("nx-ssh-tool", "nx-ssh-tool--warn", broadcastInput && "is-active")}
                aria-pressed={broadcastInput}
                title="Envoyer les commandes aux deux terminaux simultanément"
                onClick={() => {
                  const next = !broadcastInput;
                  setBroadcastInput(next);
                  showToast(next ? "Saisie synchronisée activée" : "Saisie synchronisée désactivée");
                }}
              >
                <Radio size={13} /> <span>Broadcast</span>
              </button>
            ) : null}

            <div className="nx-ssh-popwrap">
              <button
                type="button"
                className="nx-ssh-tool"
                aria-expanded={tunnelsOpen}
                aria-haspopup="true"
                onClick={() => {
                  setTunnelsOpen((value) => !value);
                  setSnippetsOpen(false);
                }}
              >
                <Network size={13} /> <span>Tunnels</span>
                <span className="nx-ssh-tool__badge">{activeTunnels}</span>
              </button>

              {tunnelsOpen ? (
                <div className="nx-ssh-popover" role="dialog" aria-label="Redirections de ports SSH">
                  <div className="nx-ssh-popover__head">
                    <span>Redirections de ports SSH</span>
                    <span className="nx-ssh-popover__host">{active.name}</span>
                  </div>
                  {active.tunnels.length === 0 ? (
                    <p className="nx-ssh-popover__empty">Aucun tunnel configuré pour cet hôte.</p>
                  ) : (
                    <ul className="nx-ssh-tunnels">
                      {active.tunnels.map((tunnel) => (
                        <li key={tunnel.id} className="nx-ssh-tunnel">
                          <div className="nx-ssh-tunnel__map">
                            <span className="nx-ssh-tunnel__bind">{tunnel.bind}</span>
                            <span className="nx-ssh-tunnel__target">→ {tunnel.target}</span>
                          </div>
                          <button
                            type="button"
                            className={cx("nx-ssh-tunnel__toggle", tunnel.active && "is-on")}
                            aria-pressed={tunnel.active}
                            aria-label={`${tunnel.active ? "Désactiver" : "Activer"} le tunnel ${tunnel.bind}`}
                            onClick={() => toggleTunnel(active.id, tunnel.id)}
                          >
                            {tunnel.active ? "ACTIF" : "OFF"}
                          </button>
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              ) : null}
            </div>

            <div className="nx-ssh-popwrap">
              <button
                type="button"
                className="nx-ssh-tool"
                aria-expanded={snippetsOpen}
                aria-haspopup="true"
                onClick={() => {
                  setSnippetsOpen((value) => !value);
                  setTunnelsOpen(false);
                }}
              >
                <Code2 size={13} /> <span>Snippets</span>
              </button>

              {snippetsOpen ? (
                <div className="nx-ssh-popover" role="dialog" aria-label="Exécution rapide de commandes">
                  <div className="nx-ssh-popover__head">
                    <span>Exécution rapide</span>
                  </div>
                  <ul className="nx-ssh-snippets">
                    {SSH_SNIPPETS.map((snippet) => (
                      <li key={snippet.id}>
                        <button
                          type="button"
                          className="nx-ssh-snippet"
                          onClick={() => {
                            executeCommandOnHost(active, snippet.cmd);
                            setSnippetsOpen(false);
                          }}
                        >
                          <span className="nx-ssh-snippet__title">{snippet.title}</span>
                          <span className="nx-ssh-snippet__cmd">{snippet.cmd}</span>
                        </button>
                      </li>
                    ))}
                  </ul>
                </div>
              ) : null}
            </div>

            <button
              type="button"
              className={cx("nx-ssh-tool", sftpOpen && "is-active")}
              aria-pressed={sftpOpen}
              title="Afficher ou masquer l'explorateur SFTP"
              onClick={() => setSftpOpen((value) => !value)}
            >
              <HardDrive size={13} /> <span>SFTP</span>
            </button>
          </div>
        </div>

        <div className="nx-ssh-panes">
          <div className="nx-ssh-panes__terminals">
            {renderTerminalPane(active, false)}
            {splitHost ? renderTerminalPane(splitHost, true) : null}
          </div>

          {sftpOpen ? (
            <aside className="nx-ssh-sftp" aria-label="Explorateur SFTP">
              <div className="nx-ssh-sftp__head">
                <span className="nx-ssh-sftp__title">
                  <HardDrive size={13} /> Explorateur SFTP
                </span>
                <button
                  type="button"
                  className="nx-ssh-iconbtn"
                  aria-label="Fermer l'explorateur SFTP"
                  onClick={() => setSftpOpen(false)}
                >
                  <Close size={14} />
                </button>
              </div>

              <div className="nx-ssh-sftp__path">
                <span>/home/{active.user}</span>
                <Button size="sm" variant="primary" onClick={handleUpload}>
                  <Upload size={12} /> Envoyer
                </Button>
              </div>

              <ul className="nx-ssh-sftp__list">
                {sftpFiles.map((file, index) => (
                  <li key={`${file.name}-${index}`} className="nx-ssh-file">
                    <div className="nx-ssh-file__main">
                      <span className={cx("nx-ssh-file__icon", file.type === "dir" && "is-dir")}>
                        {file.type === "dir" ? <Folder size={15} /> : <FileCode size={15} />}
                      </span>
                      <div className="min-w-0">
                        <div className="nx-ssh-file__name">{file.name}</div>
                        <div className="nx-ssh-file__meta">
                          {file.perms} • {file.size} • {file.modified}
                        </div>
                      </div>
                    </div>
                    {file.type === "file" ? (
                      <button
                        type="button"
                        className="nx-ssh-file__dl"
                        aria-label={`Télécharger ${file.name}`}
                        title="Télécharger en local"
                        onClick={() => showToast(`Téléchargement SFTP : ${file.name}`, "success")}
                      >
                        <Download size={14} />
                      </button>
                    ) : null}
                  </li>
                ))}
              </ul>
            </aside>
          ) : null}
        </div>
      </div>
    );
  }

  /* ---------- Rendu : hub ---------- */
  function renderEmptyHosts() {
    return (
      <EmptyState>
        <p>Aucun hôte ne correspond à cette vue.</p>
        <Button
          size="sm"
          onClick={() => {
            setSearchQuery("");
            setActiveNav(NAV_ALL);
          }}
        >
          Réinitialiser les filtres
        </Button>
      </EmptyState>
    );
  }

  function renderHostGrid() {
    if (filteredHosts.length === 0) return renderEmptyHosts();
    return (
      <div className="nx-ssh-host-grid">
        {filteredHosts.map((host) => (
          <article key={host.id} className="nx-ssh-card">
            <div className="nx-ssh-card__top">
              <div className="nx-ssh-card__id">
                <span className="nx-ssh-card__icon">
                  <Terminal size={16} />
                </span>
                <div className="min-w-0">
                  <h3 className="nx-ssh-card__name">{host.name}</h3>
                  <p className="nx-ssh-card__endpoint">
                    {host.user}@{host.host}:{host.port}
                  </p>
                </div>
              </div>
              <div className="nx-ssh-card__actions">
                <button
                  type="button"
                  className={cx("nx-ssh-iconbtn", host.pinned && "is-on")}
                  aria-pressed={host.pinned}
                  aria-label={host.pinned ? `Détacher ${host.name}` : `Épingler ${host.name}`}
                  title={host.pinned ? "Détacher" : "Épingler"}
                  onClick={() => togglePin(host.id)}
                >
                  <Star size={14} filled={host.pinned} />
                </button>
                <button
                  type="button"
                  className="nx-ssh-iconbtn"
                  aria-label={`Configurer ${host.name}`}
                  title="Configurer"
                  onClick={() => openEditDrawer(host)}
                >
                  <Settings size={14} />
                </button>
              </div>
            </div>

            <div className="nx-ssh-telemetry">
              <div>
                <span className="nx-ssh-telemetry__label">CPU</span>
                <span className="nx-ssh-telemetry__val">{host.stats.cpu}</span>
              </div>
              <div>
                <span className="nx-ssh-telemetry__label">RAM</span>
                <span className="nx-ssh-telemetry__val">{splitRam(host.stats.ram)}</span>
              </div>
              <div>
                <span className="nx-ssh-telemetry__label">PING</span>
                <span className="nx-ssh-telemetry__val is-ok">{host.latency} ms</span>
              </div>
            </div>

            <div className="nx-ssh-tags">
              <span className="nx-ssh-tag">{host.distro}</span>
              <span className="nx-ssh-tag nx-ssh-tag--mono">{host.keyLabel}</span>
              {host.tunnels.length > 0 ? (
                <span className="nx-ssh-tag nx-ssh-tag--accent">{host.tunnels.length} tunnel(s)</span>
              ) : null}
            </div>

            <div className="nx-ssh-card__foot">
              <span className="nx-ssh-card__folder">
                <Folder size={13} /> {host.folder}
              </span>
              <Button variant="primary" size="sm" onClick={() => handleConnect(host)}>
                <Play size={12} /> Terminal
              </Button>
            </div>
          </article>
        ))}
      </div>
    );
  }

  function renderHostTable() {
    if (filteredHosts.length === 0) return renderEmptyHosts();
    return (
      <div className="nx-ssh-table-wrap">
        <table className="nx-ssh-table">
          <thead>
            <tr>
              <th scope="col">Hôte</th>
              <th scope="col">Endpoint</th>
              <th scope="col">Système</th>
              <th scope="col">Latence</th>
              <th scope="col" className="is-right">
                Actions
              </th>
            </tr>
          </thead>
          <tbody>
            {filteredHosts.map((host) => (
              <tr key={host.id}>
                <td className="mono nx-ssh-strong">{host.name}</td>
                <td className="mono">
                  {host.user}@{host.host}:{host.port}
                </td>
                <td>{host.distro}</td>
                <td className="mono nx-ssh-ok">{host.latency} ms</td>
                <td className="is-right">
                  <div className="nx-ssh-table__actions">
                    <button
                      type="button"
                      className="nx-ssh-iconbtn"
                      aria-label={`Configurer ${host.name}`}
                      title="Configurer"
                      onClick={() => openEditDrawer(host)}
                    >
                      <Settings size={14} />
                    </button>
                    <Button variant="primary" size="sm" onClick={() => handleConnect(host)}>
                      <Play size={12} /> SSH
                    </Button>
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    );
  }

  function renderKeychain() {
    return (
      <div className="nx-ssh-key-grid">
        {SSH_KEYS.map((key) => (
          <article key={key.id} className="nx-ssh-keycard">
            <div className="nx-ssh-keycard__main">
              <span className="nx-ssh-keycard__icon">
                <Key size={18} />
              </span>
              <div className="min-w-0">
                <div className="nx-ssh-keycard__top">
                  <h3 className="nx-ssh-keycard__name">{key.name}</h3>
                  <span className="nx-ssh-tag nx-ssh-tag--accent">{key.type}</span>
                </div>
                <p className="nx-ssh-keycard__fp">{key.fingerprint}</p>
                <p className="nx-ssh-keycard__prot">{key.protected}</p>
              </div>
            </div>
            <Button size="sm" onClick={() => showToast(`Empreinte publique copiée pour ${key.name}`, "success")}>
              <Copy size={13} /> Copier la clé publique
            </Button>
          </article>
        ))}
      </div>
    );
  }

  function renderHub() {
    const pinnedCount = hosts.filter((host) => host.pinned).length;
    return (
      <div className="nx-ssh-hub">
        <aside
          className={cx("nx-ssh-sidebar", sidebarCollapsed && "is-collapsed")}
          aria-label="Navigation des hôtes SSH"
        >
          <div className="nx-ssh-sidebar__inner">
            <div className="nx-ssh-sidebar__head">
              {!sidebarCollapsed ? (
                <div className="nx-ssh-brand">
                  <span className="nx-ssh-brand__mark">
                    <Terminal size={16} />
                  </span>
                  <div className="min-w-0">
                    <div className="nx-ssh-brand__name">NexusSSH</div>
                    <div className="nx-ssh-brand__tag">v3.8 ZERO-TRUST</div>
                  </div>
                </div>
              ) : null}
              <button
                type="button"
                className="nx-ssh-iconbtn"
                aria-label={sidebarCollapsed ? "Déployer la barre latérale" : "Réduire la barre latérale"}
                aria-expanded={!sidebarCollapsed}
                onClick={() => setSidebarCollapsed((value) => !value)}
              >
                {sidebarCollapsed ? <PanelLeftOpen size={16} /> : <PanelLeftClose size={16} />}
              </button>
            </div>

            <nav className="nx-ssh-sidebar__nav" aria-label="Dossiers et vues">
              <ul className="nx-ssh-nav">
                <li>
                  <button
                    type="button"
                    className={cx("nx-ssh-nav__item", activeNav === NAV_ALL && "is-active")}
                    aria-current={activeNav === NAV_ALL ? "true" : undefined}
                    aria-label={sidebarCollapsed ? "Tous les hôtes" : undefined}
                    title="Tous les hôtes"
                    onClick={() => setActiveNav(NAV_ALL)}
                  >
                    <Server size={15} />
                    {!sidebarCollapsed ? <span className="nx-ssh-nav__text">Tous les hôtes</span> : null}
                    {!sidebarCollapsed ? <span className="nx-ssh-nav__count">{hosts.length}</span> : null}
                  </button>
                </li>
                <li>
                  <button
                    type="button"
                    className={cx("nx-ssh-nav__item", activeNav === NAV_PINNED && "is-active")}
                    aria-current={activeNav === NAV_PINNED ? "true" : undefined}
                    aria-label={sidebarCollapsed ? "Épinglés" : undefined}
                    title="Épinglés"
                    onClick={() => setActiveNav(NAV_PINNED)}
                  >
                    <Star size={15} filled={activeNav === NAV_PINNED} />
                    {!sidebarCollapsed ? <span className="nx-ssh-nav__text">Épinglés</span> : null}
                    {!sidebarCollapsed ? <span className="nx-ssh-nav__count">{pinnedCount}</span> : null}
                  </button>
                </li>
              </ul>

              {!sidebarCollapsed ? <div className="nx-ssh-nav__label">Clusters &amp; réseaux</div> : null}
              <ul className="nx-ssh-nav">
                {SSH_FOLDERS.map((folder) => (
                  <li key={folder}>
                    <button
                      type="button"
                      className={cx("nx-ssh-nav__item", activeNav === folder && "is-active")}
                      aria-current={activeNav === folder ? "true" : undefined}
                      aria-label={sidebarCollapsed ? folder : undefined}
                      title={folder}
                      onClick={() => setActiveNav(folder)}
                    >
                      <Folder size={15} />
                      {!sidebarCollapsed ? <span className="nx-ssh-nav__text">{folder}</span> : null}
                    </button>
                  </li>
                ))}
              </ul>

              {!sidebarCollapsed ? <div className="nx-ssh-nav__label">Cryptographie</div> : null}
              <ul className="nx-ssh-nav">
                <li>
                  <button
                    type="button"
                    className={cx("nx-ssh-nav__item", activeNav === NAV_KEYCHAIN && "is-active")}
                    aria-current={activeNav === NAV_KEYCHAIN ? "true" : undefined}
                    aria-label={sidebarCollapsed ? "Trousseau SSH" : undefined}
                    title="Trousseau SSH"
                    onClick={() => setActiveNav(NAV_KEYCHAIN)}
                  >
                    <Key size={15} />
                    {!sidebarCollapsed ? <span className="nx-ssh-nav__text">Trousseau SSH</span> : null}
                  </button>
                </li>
              </ul>
            </nav>
          </div>

          {!sidebarCollapsed ? (
            <div className="nx-ssh-agent">
              <div className="nx-ssh-agent__head">
                <span className="nx-ssh-agent__title">
                  <Shield size={14} /> ssh-agent
                </span>
                <Switch
                  checked={agentActive}
                  aria-label="Activer ou verrouiller ssh-agent"
                  onChange={(event) => {
                    const next = event.target.checked;
                    setAgentActive(next);
                    showToast(
                      next ? `ssh-agent déverrouillé (${SSH_KEYS.length} clés)` : "ssh-agent verrouillé",
                      next ? "success" : "info",
                    );
                  }}
                />
              </div>
              <p className="nx-ssh-agent__status">
                {agentActive ? `${SSH_KEYS.length} identités chargées en mémoire` : "Agent verrouillé"}
              </p>
            </div>
          ) : null}
        </aside>

        <div className="nx-ssh-main">
          <div className="nx-ssh-topbar">
            <div className="nx-ssh-search">
              <Search size={15} />
              <label className="sr-only" htmlFor="nx-ssh-search">
                Rechercher un serveur, une IP, un utilisateur ou un OS
              </label>
              <Input
                ref={searchInputRef}
                id="nx-ssh-search"
                value={searchQuery}
                onChange={(event) => setSearchQuery(event.target.value)}
                placeholder="Rechercher un serveur, IP, utilisateur ou OS…"
                autoComplete="off"
              />
              <span className="nx-ssh-kbd" aria-hidden="true">
                ⌘K
              </span>
            </div>

            <form className="nx-ssh-quick" onSubmit={handleQuickConnect}>
              <div className="nx-ssh-quick__field">
                <Terminal size={14} />
                <label className="sr-only" htmlFor="nx-ssh-quick">
                  Connexion rapide user@hôte:port
                </label>
                <Input
                  id="nx-ssh-quick"
                  value={quickConnectInput}
                  onChange={(event) => setQuickConnectInput(event.target.value)}
                  placeholder="deploy@10.0.4.12:22"
                  autoComplete="off"
                  spellCheck={false}
                />
              </div>
              <Button type="submit" size="sm">
                <ArrowUpRight size={13} /> Connexion SSH
              </Button>
            </form>

            <Button variant="primary" size="sm" onClick={openNewHostDrawer}>
              <Plus size={14} /> Nouvel hôte
            </Button>
          </div>

          {openTabs.length > 0 ? (
            <div className="nx-ssh-banner">
              <span className="nx-ssh-banner__msg">
                <span className="nx-ssh-banner__dot" aria-hidden="true" />
                {openTabs.length} session(s) SSH active(s) en arrière-plan
              </span>
              <div className="nx-ssh-banner__tabs">
                {openTabs.map((tab) => (
                  <button
                    key={tab.id}
                    type="button"
                    className="nx-ssh-banner__tab"
                    onClick={() => setActiveTabId(tab.id)}
                  >
                    {tab.name}
                  </button>
                ))}
              </div>
            </div>
          ) : null}

          <div className="nx-ssh-body">
            <div className="nx-ssh-body__head">
              <div className="min-w-0">
                <h2 className="nx-ssh-body__title">{navTitle(activeNav)}</h2>
                <p className="nx-ssh-body__sub">
                  {activeNav === NAV_KEYCHAIN
                    ? "Clés cryptographiques ED25519, RSA et jetons matériels FIDO2/YubiKey."
                    : "Cliquez sur un serveur pour ouvrir un terminal multiplexé avec explorateur SFTP."}
                </p>
              </div>
              {activeNav !== NAV_KEYCHAIN ? (
                <div className="nx-ssh-viewtoggle" role="group" aria-label="Mode d'affichage">
                  <button
                    type="button"
                    aria-label="Vue grille"
                    title="Vue grille"
                    aria-pressed={viewMode === "grid"}
                    onClick={() => setViewMode("grid")}
                  >
                    <LayoutGrid size={15} />
                  </button>
                  <button
                    type="button"
                    aria-label="Vue liste"
                    title="Vue liste"
                    aria-pressed={viewMode === "list"}
                    onClick={() => setViewMode("list")}
                  >
                    <List size={15} />
                  </button>
                </div>
              ) : null}
            </div>

            {activeNav === NAV_KEYCHAIN
              ? renderKeychain()
              : viewMode === "grid"
                ? renderHostGrid()
                : renderHostTable()}
          </div>
        </div>
      </div>
    );
  }

  /* ---------- Rendu : tiroir de configuration ---------- */
  function renderDrawer(host: DraftSshHost) {
    return (
      <div
        className="nx-ssh-drawer-backdrop"
        onClick={(event) => {
          if (event.target === event.currentTarget) setEditingHost(null);
        }}
      >
        <section className="nx-ssh-drawer" role="dialog" aria-modal="true" aria-labelledby="nx-ssh-drawer-title">
          <header className="nx-ssh-drawer__head">
            <div className="min-w-0">
              <h2 className="nx-ssh-drawer__title" id="nx-ssh-drawer-title">
                {host.isNew ? "Nouvel hôte SSH" : `Configurer ${host.name}`}
              </h2>
              <p className="nx-ssh-drawer__sub">
                {host.user}@{host.host}:{host.port}
              </p>
            </div>
            <button
              type="button"
              className="nx-ssh-iconbtn"
              aria-label="Fermer le tiroir de configuration"
              onClick={() => setEditingHost(null)}
            >
              <Close size={15} />
            </button>
          </header>

          <div className="nx-ssh-drawer__tabs">
            <TabList
              label="Onglets de configuration de l'hôte"
              items={DRAWER_TABS}
              value={drawerTab}
              onChange={(id) => setDrawerTab(id as DrawerTab)}
            />
          </div>

          <div
            className="nx-ssh-drawer__body tabs__panel"
            role="tabpanel"
            id={`panel-${drawerTab}`}
            aria-labelledby={`tab-${drawerTab}`}
          >
            {drawerTab === "connection" ? (
              <>
                <div className="field">
                  <Label htmlFor="nx-ssh-alias">Alias du serveur</Label>
                  <Input
                    id="nx-ssh-alias"
                    className="mono"
                    value={host.name}
                    onChange={(event) => updateDraft({ name: event.target.value })}
                  />
                </div>
                <div className="nx-ssh-formrow">
                  <div className="field span2">
                    <Label htmlFor="nx-ssh-host">Adresse IP / FQDN</Label>
                    <Input
                      id="nx-ssh-host"
                      className="mono"
                      value={host.host}
                      onChange={(event) => updateDraft({ host: event.target.value })}
                    />
                  </div>
                  <div className="field">
                    <Label htmlFor="nx-ssh-port">Port SSH</Label>
                    <Input
                      id="nx-ssh-port"
                      className="mono"
                      type="number"
                      min={1}
                      max={65535}
                      value={host.port}
                      onChange={(event) => updateDraft({ port: Number(event.target.value) || 22 })}
                    />
                  </div>
                </div>
                <div className="field">
                  <Label htmlFor="nx-ssh-user">Utilisateur</Label>
                  <Input
                    id="nx-ssh-user"
                    className="mono"
                    value={host.user}
                    onChange={(event) => updateDraft({ user: event.target.value })}
                  />
                </div>
                <div className="field">
                  <Label htmlFor="nx-ssh-key">Clé privée SSH</Label>
                  <Select
                    id="nx-ssh-key"
                    className="mono"
                    value={host.keyLabel}
                    onChange={(event) => updateDraft({ keyLabel: event.target.value })}
                  >
                    {SSH_KEYS.map((key) => (
                      <option key={key.id} value={key.name}>
                        {key.name} ({key.type})
                      </option>
                    ))}
                  </Select>
                </div>
              </>
            ) : null}

            {drawerTab === "tunnels" ? (
              <>
                <p className="hint">
                  Redirections de ports locales (-L) ou dynamiques SOCKS5 (-D) montées automatiquement à la connexion :
                </p>
                {host.tunnels.length === 0 ? (
                  <p className="hint">Aucune règle de tunnel pour cet hôte.</p>
                ) : null}
                {host.tunnels.map((tunnel, index) => (
                  <div key={tunnel.id} className="nx-ssh-tunnel-card">
                    <div className="nx-ssh-tunnel-card__head">
                      <span className="nx-ssh-tunnel-card__type">{tunnel.type}</span>
                      <button
                        type="button"
                        className="nx-ssh-iconbtn"
                        aria-label={`Supprimer la règle ${tunnel.bind}`}
                        onClick={() =>
                          updateDraft({ tunnels: host.tunnels.filter((_, itemIndex) => itemIndex !== index) })
                        }
                      >
                        <Close size={13} />
                      </button>
                    </div>
                    <div className="nx-ssh-tunnel-card__map">
                      {tunnel.bind} → {tunnel.target}
                    </div>
                  </div>
                ))}
                <button
                  type="button"
                  className="nx-ssh-addbtn"
                  onClick={() => updateDraft({ tunnels: [...host.tunnels, createTunnel(`tun-${Date.now()}`)] })}
                >
                  + Ajouter une règle de tunnel
                </button>
              </>
            ) : null}

            {drawerTab === "advanced" ? (
              <>
                <div className="field">
                  <Label htmlFor="nx-ssh-jump">ProxyJump / hôte bastion</Label>
                  <Input
                    id="nx-ssh-jump"
                    className="mono"
                    value={host.jumpHost}
                    onChange={(event) => updateDraft({ jumpHost: event.target.value })}
                  />
                </div>
                <label className="nx-ssh-toggle-row">
                  <span className="min-w-0">
                    <span className="nx-ssh-toggle-row__title">Agent SSH forwarding (-A)</span>
                    <span className="nx-ssh-toggle-row__desc">Transmettre les clés locales pour git/deploy</span>
                  </span>
                  <Switch
                    checked={host.agentForwarding}
                    onChange={(event) => updateDraft({ agentForwarding: event.target.checked })}
                  />
                </label>
                <label className="nx-ssh-toggle-row">
                  <span className="min-w-0">
                    <span className="nx-ssh-toggle-row__title">Mosh (Mobile Shell UDP)</span>
                    <span className="nx-ssh-toggle-row__desc">
                      Maintient la session en cas de changement d'IP / roaming
                    </span>
                  </span>
                  <Switch
                    checked={host.moshEnabled}
                    onChange={(event) => updateDraft({ moshEnabled: event.target.checked })}
                  />
                </label>
              </>
            ) : null}
          </div>

          <footer className="nx-ssh-drawer__foot">
            <Button onClick={() => setEditingHost(null)}>Annuler</Button>
            <Button variant="primary" onClick={saveHostConfig}>
              <Check size={14} /> Enregistrer
            </Button>
          </footer>
        </section>
      </div>
    );
  }

  return (
    <div className="screen nx-ssh">
      <PageHeader
        eyebrow="Chapitre 17 · Parcours — Sessions"
        title="Nexus SSH — terminal & SFTP"
        subtitle="Hub d'hôtes SSH, trousseau de clés, terminal multiplexé et explorateur SFTP — données simulées."
        hints={[
          "Le hub liste les hôtes simulés par dossier ; la recherche filtre sur le nom, l'IP, l'utilisateur et le système (⌘K / Ctrl+K).",
          "La connexion rapide accepte user@host:port et ouvre une session directement dans l'espace de travail.",
          "Le terminal, les tunnels, les snippets et le SFTP sont simulés : aucune commande n'est exécutée et aucun fichier n'est transféré.",
        ]}
      />

      <div className="nx-ssh-shell">
        {activeHost ? renderWorkspace(activeHost) : renderHub()}
        {editingHost ? renderDrawer(editingHost) : null}
        {toast ? (
          <div className="nx-ssh-toast" role="status">
            <span className={cx("nx-ssh-toast__dot", toast.tone === "success" && "is-ok")} aria-hidden="true" />
            {toast.message}
          </div>
        ) : null}
      </div>
    </div>
  );
}

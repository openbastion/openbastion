// Données SIMULÉES de l'écran « Nexus RDP — bureau distant » (maquette Atelier, ADR-0195).
// Aucune connexion réelle n'est ouverte : tout est local et illustratif.

export type RdpOsType = "windows" | "macos" | "linux";
export type RdpStatus = "online" | "sleeping";
export type RdpFolderId = "prod" | "lab" | "cloud";
export type RdpScaling = "fit" | "retina" | "1to1";
export type RdpProfile = "lan" | "balanced" | "low";
export type RdpWallpaper = "blue" | "emerald" | "amber" | "purple" | "cyan" | "rose" | "slate";
export type RdpRedirectionKey = "clipboard" | "audio" | "drives" | "smartcard" | "usb";
export type RdpTunnelKey = "wireguard" | "tailscale" | "rdGateway";

export interface RdpRedirection {
  clipboard: boolean;
  audio: boolean;
  drives: boolean;
  smartcard: boolean;
  usb: boolean;
}

export interface RdpConnection {
  id: string;
  name: string;
  host: string;
  port: number;
  user: string;
  os: string;
  osType: RdpOsType;
  folder: RdpFolderId;
  pinned: boolean;
  status: RdpStatus;
  latency: number | null;
  accent: string;
  gateway: string;
  scaling: RdpScaling;
  monitors: number[];
  profile: RdpProfile;
  redirection: RdpRedirection;
  wallpaper: RdpWallpaper;
  isNew?: boolean;
}

export const RDP_FOLDER_LABEL: Record<RdpFolderId, string> = {
  prod: "Serveurs de production",
  lab: "Labo maison",
  cloud: "VM cloud",
};

export const RDP_FOLDERS: RdpFolderId[] = ["prod", "lab", "cloud"];

export const RDP_INITIAL_CONNECTIONS: RdpConnection[] = [
  {
    id: "conn-1",
    name: "Prod-DB-Primary",
    host: "10.240.12.8",
    port: 3389,
    user: "CORP\\svc_dbadmin",
    os: "Windows Server 2025",
    osType: "windows",
    folder: "prod",
    pinned: true,
    status: "online",
    latency: 14,
    accent: "#3b82f6",
    gateway: "gw-eu-west.nexus.internal",
    scaling: "fit",
    monitors: [1, 2],
    profile: "lan",
    redirection: { clipboard: true, audio: false, drives: true, smartcard: true, usb: false },
    wallpaper: "blue",
  },
  {
    id: "conn-2",
    name: "Workstation-Dev01",
    host: "192.168.1.42",
    port: 3389,
    user: "alex.mercer",
    os: "Windows 11 Pro 24H2",
    osType: "windows",
    folder: "lab",
    pinned: true,
    status: "online",
    latency: 6,
    accent: "#10b981",
    gateway: "Direct (LAN)",
    scaling: "fit",
    monitors: [1, 2, 3],
    profile: "lan",
    redirection: { clipboard: true, audio: true, drives: true, smartcard: false, usb: true },
    wallpaper: "emerald",
  },
  {
    id: "conn-3",
    name: "M4-Build-Runner",
    host: "192.168.1.88",
    port: 5900,
    user: "ci-runner",
    os: "macOS Sequoia 15.2",
    osType: "macos",
    folder: "lab",
    pinned: false,
    status: "sleeping",
    latency: null,
    accent: "#f59e0b",
    gateway: "Direct (LAN)",
    scaling: "retina",
    monitors: [1],
    profile: "balanced",
    redirection: { clipboard: true, audio: true, drives: false, smartcard: false, usb: false },
    wallpaper: "amber",
  },
  {
    id: "conn-4",
    name: "Ubuntu-K8s-Jumpbox",
    host: "172.16.80.14",
    port: 3389,
    user: "ubuntu",
    os: "Ubuntu 24.04 LTS (xrdp)",
    osType: "linux",
    folder: "cloud",
    pinned: true,
    status: "online",
    latency: 42,
    accent: "#8b5cf6",
    gateway: "Tailscale Mesh",
    scaling: "fit",
    monitors: [1],
    profile: "balanced",
    redirection: { clipboard: true, audio: false, drives: true, smartcard: false, usb: false },
    wallpaper: "purple",
  },
  {
    id: "conn-5",
    name: "Azure-GPU-Render04",
    host: "20.114.88.201",
    port: 3389,
    user: "render_ops",
    os: "Windows 11 Enterprise",
    osType: "windows",
    folder: "cloud",
    pinned: false,
    status: "online",
    latency: 68,
    accent: "#06b6d4",
    gateway: "rdg-eastus.azure.net",
    scaling: "1to1",
    monitors: [1, 2],
    profile: "balanced",
    redirection: { clipboard: true, audio: true, drives: true, smartcard: true, usb: false },
    wallpaper: "cyan",
  },
  {
    id: "conn-6",
    name: "FinOps-Core-02",
    host: "10.240.18.91",
    port: 3389,
    user: "CORP\\auditor_01",
    os: "Windows Server 2022",
    osType: "windows",
    folder: "prod",
    pinned: false,
    status: "online",
    latency: 19,
    accent: "#ec4899",
    gateway: "gw-eu-west.nexus.internal",
    scaling: "fit",
    monitors: [1],
    profile: "low",
    redirection: { clipboard: false, audio: false, drives: false, smartcard: true, usb: false },
    wallpaper: "rose",
  },
];

export interface RdpCredential {
  id: string;
  label: string;
  username: string;
  method: string;
  lastUsed: string;
}

export const RDP_CREDENTIALS: RdpCredential[] = [
  { id: "cred-1", label: "Admin de domaine CORP", username: "CORP\\svc_dbadmin", method: "Kerberos / carte à puce", lastUsed: "il y a 2 min" },
  { id: "cred-2", label: "Clé locale du poste", username: "alex.mercer", method: "Windows Hello PIN", lastUsed: "il y a 1 h" },
  { id: "cred-3", label: "xrdp Linux cloud", username: "ubuntu", method: "Ed25519 + mot de passe", lastUsed: "hier" },
  { id: "cred-4", label: "Identité de rendu Azure", username: "render_ops", method: "Entra ID SSO", lastUsed: "il y a 3 jours" },
];

export interface RdpPhysicalMonitor {
  id: number;
  name: string;
  res: string;
  shape: "wide" | "medium" | "tall";
}

export const RDP_PHYSICAL_MONITORS: RdpPhysicalMonitor[] = [
  { id: 1, name: "Écran 1 (principal)", res: "3840 × 2160 • 144 Hz", shape: "wide" },
  { id: 2, name: "Écran 2 (gauche)", res: "2560 × 1440 • 120 Hz", shape: "medium" },
  { id: 3, name: "Écran 3 (vertical)", res: "1440 × 2560 • 60 Hz", shape: "tall" },
];

export const RDP_SCALING_MODES: { id: RdpScaling; title: string; desc: string }[] = [
  { id: "fit", title: "Ajuster à la fenêtre (redimensionnement EDID dynamique)", desc: "La barre des tâches distante se réorganise automatiquement au redimensionnement" },
  { id: "retina", title: "Retina / HiDPI 200 %", desc: "Mise à l'échelle fractionnaire nette pour les écrans 4K/5K" },
  { id: "1to1", title: "Pixel pour pixel (1:1 natif)", desc: "Aucun flou d'interpolation pour la CAO et le design" },
];

export const RDP_PROFILES: { id: RdpProfile; title: string; desc: string }[] = [
  { id: "lan", title: "LAN ultra (60 i/s • AVC 444)", desc: "Netteté du texte sans perte, composition complète du bureau, transport UDP" },
  { id: "balanced", title: "Haut débit équilibré (adaptatif)", desc: "Débit ajusté dynamiquement entre 5 et 25 Mbit/s en H.264" },
  { id: "low", title: "Cellulaire / bas débit", desc: "Couleurs 16 bits, arrière-plan et animations de fenêtres désactivés" },
];

export const RDP_REDIRECTIONS: { key: RdpRedirectionKey; label: string; desc: string }[] = [
  { key: "clipboard", label: "Presse-papiers bidirectionnel", desc: "Synchronise texte enrichi, images et fichiers copiés" },
  { key: "drives", label: "Lecteurs locaux (glisser-déposer)", desc: "Monte le dossier Téléchargements local comme lecteur réseau" },
  { key: "audio", label: "Audio et microphone distants", desc: "Passage audio PCM basse latence 48 kHz" },
  { key: "smartcard", label: "Cartes à puce et YubiKey FIDO2", desc: "Transmet les clés de sécurité matérielles pour l'authentification distante" },
  { key: "usb", label: "Redirection USB brute", desc: "Transmet débogueurs série et périphériques" },
];

export const RDP_TUNNELS: { key: RdpTunnelKey; label: string }[] = [
  { key: "wireguard", label: "WireGuard Prod" },
  { key: "tailscale", label: "Tailscale Mesh" },
  { key: "rdGateway", label: "Azure RD Gateway" },
];

export type RdpTunnelState = Record<RdpTunnelKey, boolean>;

export const RDP_INITIAL_TUNNELS: RdpTunnelState = {
  wireguard: true,
  tailscale: true,
  rdGateway: false,
};

export interface RdpRemoteFile {
  name: string;
  size: string;
  time: string;
}

export const RDP_INITIAL_REMOTE_FILES: RdpRemoteFile[] = [
  { name: "deploy-manifest-v4.yaml", size: "18,4 Ko", time: "Aujourd'hui, 09:41" },
  { name: "db-migration-snapshot.sql", size: "142,8 Mo", time: "Hier, 18:12" },
];

export const RDP_INITIAL_TERMINAL_LINES: string[] = [
  "Microsoft Windows [Version 10.0.26100.2314]",
  "(c) Microsoft Corporation. All rights reserved.",
  "",
  "PS C:\\Users\\Admin> Get-NetTCPConnection -LocalPort 3389 | Select State, RemoteAddress",
  "State       RemoteAddress",
  "-----       -------------",
  "Established 192.168.1.10",
  "PS C:\\Users\\Admin> _",
];

export const RDP_INITIAL_LATENCY_HISTORY: number[] = [15, 14, 16, 13, 14, 15, 14, 12, 14, 15, 14, 13];

// Modèle d'un nouvel espace de travail, éditable dans le tiroir de configuration.
export const RDP_NEW_CONNECTION_TEMPLATE: Omit<RdpConnection, "id" | "isNew"> = {
  name: "Nouvel-hote-distant",
  host: "10.0.0.50",
  port: 3389,
  user: "Administrator",
  os: "Windows 11 Pro",
  osType: "windows",
  folder: "lab",
  pinned: false,
  status: "online",
  latency: 15,
  accent: "#3b82f6",
  gateway: "Direct (LAN)",
  scaling: "fit",
  monitors: [1],
  profile: "lan",
  redirection: { clipboard: true, audio: true, drives: true, smartcard: false, usb: false },
  wallpaper: "blue",
};

// Connexion ad hoc : l'adresse saisie (`rdp://hote:port`) devient un espace de travail éphémère.
export function makeAdHocConnection(rawAddress: string, id: string): RdpConnection {
  const cleanHost = rawAddress.replace(/^rdp:\/\//i, "").trim();
  const [hostPart, portPart] = cleanHost.split(":");
  const host = hostPart || cleanHost;
  const port = Number(portPart) || 3389;
  return {
    id,
    name: host,
    host,
    port,
    user: "Administrator",
    os: "Hôte Windows distant",
    osType: "windows",
    folder: "lab",
    pinned: false,
    status: "online",
    latency: 22,
    accent: "#3b82f6",
    gateway: "Direct TLS",
    scaling: "fit",
    monitors: [1],
    profile: "balanced",
    redirection: { clipboard: true, audio: true, drives: true, smartcard: false, usb: false },
    wallpaper: "slate",
  };
}

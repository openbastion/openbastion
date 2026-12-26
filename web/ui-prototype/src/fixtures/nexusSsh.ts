/* Fixtures de la maquette Nexus SSH — données simulées, aucune connexion ni commande réelle. */

export type SshTunnelKind = "Local (-L)" | "Dynamic (-D)";

export interface SshTunnel {
  id: string;
  type: SshTunnelKind;
  bind: string;
  target: string;
  active: boolean;
}

export interface SshHostStats {
  cpu: string;
  ram: string;
  load: string;
  uptime: string;
}

export interface SshHost {
  id: string;
  name: string;
  host: string;
  port: number;
  user: string;
  distro: string;
  arch: string;
  folder: string;
  pinned: boolean;
  status: "online";
  latency: number;
  keyLabel: string;
  jumpHost: string;
  agentForwarding: boolean;
  moshEnabled: boolean;
  tunnels: SshTunnel[];
  stats: SshHostStats;
}

/** Brouillon du tiroir de configuration : un hôte en cours d'édition ou de création. */
export interface DraftSshHost extends SshHost {
  isNew?: boolean;
}

export interface SshKey {
  id: string;
  name: string;
  type: string;
  fingerprint: string;
  protected: string;
}

export interface SshSnippet {
  id: string;
  title: string;
  cmd: string;
}

export interface SftpFile {
  name: string;
  type: "file" | "dir";
  size: string;
  perms: string;
  modified: string;
}

export type TerminalLineKind = "system" | "motd" | "prompt" | "output";

export interface TerminalLine {
  kind: TerminalLineKind;
  text: string;
}

export const SSH_FOLDERS = [
  "Cluster de production",
  "Edge & réseau",
  "Labo maison",
  "Instances cloud",
] as const;

export const QUICK_SESSION_FOLDER = "Sessions rapides";

export const INITIAL_SSH_HOSTS: SshHost[] = [
  {
    id: "ssh-1",
    name: "prod-api-gateway-01",
    host: "10.240.10.14",
    port: 22,
    user: "deploy",
    distro: "Ubuntu 24.04.1 LTS",
    arch: "x86_64",
    folder: "Cluster de production",
    pinned: true,
    status: "online",
    latency: 11,
    keyLabel: "ed25519-prod-ops",
    jumpHost: "bastion-eu.nexus.internal",
    agentForwarding: true,
    moshEnabled: false,
    tunnels: [
      { id: "t1", type: "Local (-L)", bind: "127.0.0.1:5432", target: "db-master.internal:5432", active: true },
      { id: "t2", type: "Local (-L)", bind: "127.0.0.1:9090", target: "prometheus.internal:9090", active: false },
    ],
    stats: { cpu: "18%", ram: "4.2 / 16 GB", load: "0.42, 0.38, 0.31", uptime: "48d 14h" },
  },
  {
    id: "ssh-2",
    name: "k8s-worker-node-04",
    host: "10.240.12.88",
    port: 22,
    user: "root",
    distro: "Debian 12 (Bookworm)",
    arch: "arm64",
    folder: "Cluster de production",
    pinned: true,
    status: "online",
    latency: 15,
    keyLabel: "ed25519-prod-ops",
    jumpHost: "bastion-eu.nexus.internal",
    agentForwarding: true,
    moshEnabled: false,
    tunnels: [{ id: "t3", type: "Dynamic (-D)", bind: "127.0.0.1:1080", target: "Proxy SOCKS5", active: true }],
    stats: { cpu: "64%", ram: "24.8 / 32 GB", load: "2.14, 1.98, 1.85", uptime: "19d 06h" },
  },
  {
    id: "ssh-3",
    name: "edge-router-paris",
    host: "185.44.210.9",
    port: 2222,
    user: "netops",
    distro: "Alpine Linux 3.20",
    arch: "x86_64",
    folder: "Edge & réseau",
    pinned: true,
    status: "online",
    latency: 7,
    keyLabel: "yubikey-fido2-sk",
    jumpHost: "Direct TLS/SSH",
    agentForwarding: false,
    moshEnabled: true,
    tunnels: [],
    stats: { cpu: "6%", ram: "310 MB / 2 GB", load: "0.08, 0.05, 0.02", uptime: "142d 03h" },
  },
  {
    id: "ssh-4",
    name: "homelab-proxmox-01",
    host: "192.168.1.10",
    port: 22,
    user: "admin",
    distro: "Proxmox VE 8.3",
    arch: "x86_64",
    folder: "Labo maison",
    pinned: false,
    status: "online",
    latency: 3,
    keyLabel: "ed25519-personal",
    jumpHost: "Direct (LAN)",
    agentForwarding: true,
    moshEnabled: true,
    tunnels: [{ id: "t4", type: "Local (-L)", bind: "127.0.0.1:8006", target: "localhost:8006", active: true }],
    stats: { cpu: "31%", ram: "48.0 / 64 GB", load: "1.12, 1.05, 0.94", uptime: "61d 22h" },
  },
  {
    id: "ssh-5",
    name: "gpu-train-h100",
    host: "34.118.40.192",
    port: 22,
    user: "mlops",
    distro: "Ubuntu 22.04 CUDA 12.4",
    arch: "x86_64",
    folder: "Instances cloud",
    pinned: false,
    status: "online",
    latency: 48,
    keyLabel: "ed25519-cloud-ml",
    jumpHost: "Tailscale Mesh",
    agentForwarding: true,
    moshEnabled: true,
    tunnels: [{ id: "t5", type: "Local (-L)", bind: "127.0.0.1:8888", target: "localhost:8888", active: false }],
    stats: { cpu: "89%", ram: "112 / 128 GB", load: "6.40, 5.90, 5.12", uptime: "4d 11h" },
  },
];

export const SSH_KEYS: SshKey[] = [
  {
    id: "k1",
    name: "ed25519-prod-ops",
    type: "ED25519",
    fingerprint: "SHA256:9xK2pL+mR8vQ4zW1nB7cT0yH6jF5dG3sA8eU2iO9pL0",
    protected: "Phrase secrète + agent",
  },
  {
    id: "k2",
    name: "yubikey-fido2-sk",
    type: "ED25519-SK",
    fingerprint: "SHA256:4mN8vB2xC7zL9kP1qW5eR3tY6uI0oP2aS4dF8gH1jK3",
    protected: "Toucher matériel (FIDO2)",
  },
  {
    id: "k3",
    name: "ed25519-personal",
    type: "ED25519",
    fingerprint: "SHA256:7bV5cX2zN9mK4jH1gF6dS3aP8oI0uY7tR4eW2qQ9wE1",
    protected: "Trousseau macOS",
  },
  {
    id: "k4",
    name: "ed25519-cloud-ml",
    type: "RSA-4096",
    fingerprint: "SHA256:1qA2zW3sX4eD5cR6fV7tG8bY9hN0uJ1mI2kO3lP4pQ5",
    protected: "Chargée dans l'agent",
  },
];

export const SSH_SNIPPETS: SshSnippet[] = [
  { id: "s1", title: "Docker : conteneurs en cours", cmd: 'docker ps --format "table {{.Names}}\\t{{.Status}}\\t{{.Ports}}"' },
  { id: "s2", title: "Systemd : unités en échec", cmd: "systemctl --failed --no-pager" },
  { id: "s3", title: "Disque & inodes", cmd: "df -hT | grep -v tmpfs" },
  { id: "s4", title: "Ports en écoute", cmd: "ss -tulpn | grep LISTEN" },
  { id: "s5", title: "Journal d'erreurs Nginx", cmd: "sudo tail -n 30 /var/log/nginx/error.log" },
];

export const INITIAL_SFTP_FILES: SftpFile[] = [
  { name: "docker-compose.prod.yml", type: "file", size: "4.2 KB", perms: "-rw-r--r--", modified: "10:14" },
  { name: "nginx", type: "dir", size: "4.0 KB", perms: "drwxr-xr-x", modified: "Hier" },
  { name: "scripts", type: "dir", size: "4.0 KB", perms: "drwxr-x---", modified: "18 Nov" },
  { name: ".env.production", type: "file", size: "1.8 KB", perms: "-rw-------", modified: "14 Nov" },
  { name: "deploy.sh", type: "file", size: "3.1 KB", perms: "-rwxr-xr-x", modified: "12 Nov" },
];

/** Partie « utilisée » de la RAM, telle que la maquette l'affiche dans la télémétrie. */
export function splitRam(ram: string): string {
  return ram.split("/")[0]?.trim() ?? ram;
}

/** Analyse `user@host:port` — mêmes défauts que le prototype : root et port 22. */
export function parseQuickConnect(raw: string): { user: string; host: string; port: number } {
  const value = raw.trim();
  let user = "root";
  let hostPart = value;
  const at = value.indexOf("@");
  if (at >= 0) {
    user = value.slice(0, at) || "root";
    hostPart = value.slice(at + 1);
  }
  const colon = hostPart.lastIndexOf(":");
  const hostname = colon >= 0 ? hostPart.slice(0, colon) : hostPart;
  const port = colon >= 0 ? Number(hostPart.slice(colon + 1)) : 22;
  return {
    user,
    host: hostname || value,
    port: Number.isFinite(port) && port > 0 ? port : 22,
  };
}

export function createQuickHost(raw: string, id: string): SshHost {
  const { user, host, port } = parseQuickConnect(raw);
  return {
    id,
    name: host,
    host,
    port,
    user,
    distro: "Linux 6.8 Generic",
    arch: "x86_64",
    folder: QUICK_SESSION_FOLDER,
    pinned: false,
    status: "online",
    latency: 18,
    keyLabel: "ed25519-prod-ops",
    jumpHost: "SSH direct",
    agentForwarding: true,
    moshEnabled: false,
    tunnels: [],
    stats: { cpu: "12%", ram: "2.1 / 8 GB", load: "0.15, 0.12, 0.10", uptime: "12d 04h" },
  };
}

export function createDraftHost(id: string): DraftSshHost {
  return {
    id,
    name: "staging-worker-02",
    host: "10.240.20.45",
    port: 22,
    user: "ubuntu",
    distro: "Ubuntu 24.04 LTS",
    arch: "x86_64",
    folder: "Cluster de production",
    pinned: false,
    status: "online",
    latency: 14,
    keyLabel: "ed25519-prod-ops",
    jumpHost: "bastion-eu.nexus.internal",
    agentForwarding: true,
    moshEnabled: false,
    tunnels: [],
    stats: { cpu: "9%", ram: "1.8 / 8 GB", load: "0.11, 0.09, 0.08", uptime: "3d 18h" },
    isNew: true,
  };
}

/** Retire le drapeau `isNew` avant d'enregistrer un brouillon dans la liste des hôtes. */
export function withoutDraftFlag(draft: DraftSshHost): SshHost {
  return {
    id: draft.id,
    name: draft.name,
    host: draft.host,
    port: draft.port,
    user: draft.user,
    distro: draft.distro,
    arch: draft.arch,
    folder: draft.folder,
    pinned: draft.pinned,
    status: draft.status,
    latency: draft.latency,
    keyLabel: draft.keyLabel,
    jumpHost: draft.jumpHost,
    agentForwarding: draft.agentForwarding,
    moshEnabled: draft.moshEnabled,
    tunnels: draft.tunnels,
    stats: draft.stats,
  };
}

export function createTunnel(id: string): SshTunnel {
  return { id, type: "Local (-L)", bind: "127.0.0.1:8080", target: "localhost:80", active: true };
}

export function createUploadedFile(): SftpFile {
  return {
    name: `config-backup-${Math.floor(10 + Math.random() * 89)}.tar.gz`,
    type: "file",
    size: "12.4 MB",
    perms: "-rw-r--r--",
    modified: "À l'instant",
  };
}

export function initialSessionLogs(host: SshHost): TerminalLine[] {
  return [
    { kind: "system", text: `Connexion à ${host.host}:${host.port} via ${host.jumpHost}…` },
    { kind: "system", text: `Authentifié avec la clé [${host.keyLabel}] (ED25519)` },
    { kind: "motd", text: `Bienvenue sur ${host.distro} (${host.arch}) — charge : ${host.stats.load}` },
    { kind: "motd", text: `Uptime système : ${host.stats.uptime} | Mémoire : ${host.stats.ram}` },
    { kind: "output", text: "" },
  ];
}

/**
 * Commandes simulées du terminal : `clear` renvoie `null` (vidage du tampon), une commande vide
 * renvoie un tableau vide, toute autre commande renvoie ses lignes de sortie.
 */
export function simulateCommand(host: SshHost, command: string): string[] | null {
  const trimmed = command.trim();
  if (trimmed === "clear") return null;
  if (!trimmed) return [];
  if (trimmed === "ls" || trimmed.startsWith("ls ")) {
    return ["docker-compose.prod.yml  nginx/  scripts/  deploy.sh"];
  }
  if (trimmed === "whoami") return [host.user];
  if (trimmed === "uptime") {
    return [` 22:48:12 up ${host.stats.uptime},  1 user,  load average: ${host.stats.load}`];
  }
  if (trimmed.startsWith("df")) {
    return [
      "Filesystem     Type      Size  Used Avail Use% Mounted on",
      "/dev/nvme0n1p1 ext4      160G   48G  112G  30% /",
    ];
  }
  if (trimmed.startsWith("docker ps")) {
    return [
      "NAMES               STATUS              PORTS",
      "nexus-api-core      Up 14 days          0.0.0.0:8080->8080/tcp",
      "redis-cache-01      Up 48 days          6379/tcp",
    ];
  }
  if (trimmed.startsWith("ss ")) {
    return [
      "Netid  State   Recv-Q  Send-Q   Local Address:Port",
      "tcp    LISTEN  0       511            0.0.0.0:22",
      "tcp    LISTEN  0       4096           0.0.0.0:443",
    ];
  }
  return [`[exec] ${trimmed} -> exit status 0 (12ms)`];
}

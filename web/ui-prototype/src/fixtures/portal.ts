// Données SIMULÉES du portail utilisateur : reprise rapide, cibles assignées, activité et profil.

export type PortalResourceState = "online" | "degraded" | "offline" | "maintenance";
export type PortalFamily = "all" | "favorites" | "active" | "vdi" | "ssh" | "db" | "web" | "k8s";

export interface PortalResource {
  id: string;
  name: string;
  subtitle: string;
  kind: string;
  family: "vdi" | "ssh" | "db" | "web" | "k8s";
  state: PortalResourceState;
  latencyMs?: number;
  lastConnection: string;
  tags: string[];
  favorite: boolean;
  active: boolean;
}

export const PORTAL_STATE_LABEL: Record<PortalResourceState, string> = {
  online: "En ligne",
  degraded: "Dégradée",
  offline: "Hors ligne",
  maintenance: "Maintenance",
};

export const PORTAL_STATE_TONE: Record<PortalResourceState, "ok" | "warn" | "danger" | "info"> = {
  online: "ok",
  degraded: "warn",
  offline: "danger",
  maintenance: "info",
};

export const PORTAL_RESOURCES: PortalResource[] = [
  { id: "res-01", name: "srv-fin-01", subtitle: "srv-fin-01.corp.example · Windows Server", kind: "RDP", family: "vdi", state: "online", latencyMs: 24, lastConnection: "Aujourd'hui 21:38", tags: ["finance", "prod"], favorite: true, active: true },
  { id: "res-02", name: "srv-erp-02", subtitle: "srv-erp-02.corp.example · Linux", kind: "VNC", family: "vdi", state: "degraded", latencyMs: 86, lastConnection: "Aujourd'hui 21:20", tags: ["erp", "prod"], favorite: false, active: true },
  { id: "res-03", name: "bastion-01", subtitle: "bastion-01.corp.example · Jump host", kind: "SSH", family: "ssh", state: "online", latencyMs: 12, lastConnection: "Hier 18:02", tags: ["bastion", "prod"], favorite: true, active: false },
  { id: "res-04", name: "pg-prod-eu-01", subtitle: "PostgreSQL · lecture seule", kind: "Base de données", family: "db", state: "online", latencyMs: 18, lastConnection: "Hier 14:02", tags: ["postgresql", "prod"], favorite: false, active: false },
  { id: "res-05", name: "app-k8s-staging", subtitle: "Cluster Kubernetes · kubectl", kind: "K8s", family: "k8s", state: "online", lastConnection: "Il y a 3 jours", tags: ["staging", "k8s"], favorite: false, active: false },
  { id: "res-06", name: "console-web-01", subtitle: "console-web-01.corp.example · interne", kind: "Web", family: "web", state: "maintenance", lastConnection: "Il y a 5 jours", tags: ["web", "prod"], favorite: false, active: false },
  { id: "res-07", name: "pool-vdi-compta", subtitle: "Pool VDI · 8 / 12 postes", kind: "RDP", family: "vdi", state: "offline", lastConnection: "Il y a 1 semaine", tags: ["vdi", "drainage"], favorite: false, active: false },
];

export const PORTAL_FILTERS: { id: PortalFamily; label: string }[] = [
  { id: "all", label: "Tout" },
  { id: "favorites", label: "Favoris" },
  { id: "active", label: "Actifs" },
  { id: "vdi", label: "Postes / VDI" },
  { id: "ssh", label: "SSH / Jump" },
  { id: "db", label: "Bases de données" },
  { id: "web", label: "Web" },
  { id: "k8s", label: "K8s" },
];

export const PORTAL_RESUME = [
  { id: "ses_1a2b3c4d5e6f7a8b9c0d1e2f", resource: "srv-fin-01", protocol: "RDP", state: "active" as const, elapsed: "8 min", detail: "Session active · enregistrée" },
  { id: "ses_7b1d3e5f9a2c4d6e8f0a1b2c", resource: "srv-erp-02", protocol: "VNC", state: "disconnected" as const, elapsed: "19 min", detail: "Détachée · reprenable pendant 10 min" },
];

export const PORTAL_ACTIVITY = [
  { at: "Aujourd'hui 21:38", label: "Connexion à srv-fin-01", detail: "RDP · demande approuvée (INC-4844)" },
  { at: "Aujourd'hui 21:20", label: "Connexion à srv-erp-02", detail: "VNC · session détachée" },
  { at: "Hier 18:02", label: "Demande refusée", detail: "pg-prod-eu-01 · accès en écriture interdit" },
  { at: "Hier 14:02", label: "Connexion à pg-prod-eu-01", detail: "Base de données · lecture seule" },
];

export const PORTAL_PROFILE = {
  name: "Patrick Luzolo",
  handle: "@pluzolo",
  role: "Admin",
  email: "patrick.luzolo@corp.example",
  mfa: "FIDO2 enrôlée",
  tenant: "corp-eu-production",
  sourceIp: "10.0.4.21",
  availability: "Disponible",
};

export const PORTAL_RDP_PREFERENCES = {
  resolution: "1920 × 1080",
  codec: "H.264 / AVC444",
  dpi: "Auto",
  clipboard: "Bidirectionnel",
  audio: false,
  drives: false,
  printers: false,
  smartcard: true,
};

export const PORTAL_MFA_KEYS = [
  { id: "key-01", name: "YubiKey 5 NFC", scope: "Connexion Portail · Step-Up", addedAt: "2026-11-02", lastUsed: "Aujourd'hui 08:14" },
  { id: "key-02", name: "Passkey — ordinateur portable", scope: "Connexion Portail", addedAt: "2026-12-10", lastUsed: "Hier 19:02" },
];

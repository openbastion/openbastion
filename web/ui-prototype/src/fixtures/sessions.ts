// Données SIMULÉES de la maquette. Aucun nom, identifiant ou horaire ne vient d'un service réel.
// Fixtures isolées : aucune requête réseau ne les alimente et rien ne les envoie.

export type SessionProtocol = "rdp" | "vnc" | "ssh";
export type SessionState = "active" | "idle" | "disconnected" | "shadowed";
export type InterventionMode = "shadow" | "shared" | "exclusive";

export interface ActivityEntry {
  at: string;
  command: string;
}

export interface RedirectionState {
  id: string;
  label: string;
  state: "active" | "allowed" | "refused" | "unsupported";
  detail?: string;
}

export interface ProtoSession {
  id: string;
  requester: string;
  requesterId: string;
  account: string;
  accountId: string;
  protocol: SessionProtocol;
  target: string;
  createdAt: string;
  expiresAt: string;
  breakGlass: boolean;
  ticket: string;
  justification: string;
  decision: string;
  activity: ActivityEntry[];
  // Champs ajoutés par la proposition : état, passerelle, durée, télémétrie et identités duales.
  state: SessionState;
  gateway: string;
  durationMinutes: number;
  latencyMs?: number;
  fps?: number;
  bitrateMbps?: number;
  quality?: string;
  correlationId: string;
  // Identité de l'opérateur qui a ouvert la session pour un tiers (ADR-0207).
  initiator?: string;
  executionIdentity: string;
  intervention?: { mode: InterventionMode; by: string };
}

export const PROTOCOL_LABEL: Record<SessionProtocol, string> = {
  rdp: "RDP",
  vnc: "VNC",
  ssh: "SSH",
};

export const STATE_LABEL: Record<SessionState, string> = {
  active: "Active",
  idle: "Idle",
  disconnected: "Disconnected",
  shadowed: "Shadowed",
};

export const STATE_TONE: Record<SessionState, "ok" | "warn" | "neutral" | "info"> = {
  active: "ok",
  idle: "warn",
  disconnected: "neutral",
  shadowed: "info",
};

export const INTERVENTION_LABEL: Record<InterventionMode, string> = {
  shadow: "Shadow",
  shared: "Take-Over partagé",
  exclusive: "Take-Over exclusif",
};

export const REDIRECTION_LABEL: Record<RedirectionState["state"], string> = {
  active: "Active",
  allowed: "Autorisée",
  refused: "Refusée par politique",
  unsupported: "Non prise en charge",
};

export const REDIRECTION_TONE: Record<RedirectionState["state"], "ok" | "warn" | "danger" | "neutral"> = {
  active: "ok",
  allowed: "ok",
  refused: "danger",
  unsupported: "neutral",
};

// États effectifs des redirections renvoyés par le proxy (simulés) : une option refusée ne peut pas
// être réactivée côté client.
export const REDIRECTIONS_BY_PROTOCOL: Record<SessionProtocol, RedirectionState[]> = {
  rdp: [
    { id: "clipboard-to", label: "Presse-papiers — vers la cible", state: "active" },
    { id: "clipboard-from", label: "Presse-papiers — depuis la cible", state: "refused", detail: "droit clipboard:from-target absent" },
    { id: "audio", label: "Audio", state: "active" },
    { id: "drives", label: "Lecteurs / disques", state: "unsupported" },
    { id: "printers", label: "Imprimantes", state: "refused", detail: "politique DLP" },
    { id: "smartcard", label: "SmartCard", state: "unsupported" },
    { id: "usb", label: "USB", state: "unsupported" },
  ],
  vnc: [
    { id: "clipboard-to", label: "Presse-papiers — vers la cible", state: "active" },
    { id: "clipboard-from", label: "Presse-papiers — depuis la cible", state: "refused", detail: "droit clipboard:from-target absent" },
    { id: "audio", label: "Audio", state: "unsupported" },
    { id: "drives", label: "Lecteurs / disques", state: "unsupported" },
    { id: "printers", label: "Imprimantes", state: "unsupported" },
    { id: "smartcard", label: "SmartCard", state: "unsupported" },
    { id: "usb", label: "USB", state: "unsupported" },
  ],
  ssh: [
    { id: "clipboard", label: "Presse-papiers", state: "unsupported", detail: "session SSH" },
    { id: "audio", label: "Audio", state: "unsupported" },
    { id: "drives", label: "Lecteurs / disques", state: "unsupported" },
    { id: "printers", label: "Imprimantes", state: "unsupported" },
    { id: "smartcard", label: "SmartCard", state: "unsupported" },
    { id: "usb", label: "USB", state: "unsupported" },
  ],
};

export function formatDuration(minutes: number): string {
  if (minutes < 60) return `${minutes} min`;
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return rest === 0 ? `${hours} h` : `${hours} h ${String(rest).padStart(2, "0")}`;
}

export function telemetryProvided(session: ProtoSession): boolean {
  return session.latencyMs !== undefined;
}

// Heure de la dernière lecture « auditée » (instantané daté, jamais un direct).
export const SIMULATED_READ_BASE_MINUTES = 21 * 60 + 47;

export const SIMULATED_READ_LABEL = "21:47:12";

export const SESSIONS: ProtoSession[] = [
  {
    id: "ses_4f2a9c1e8b7d6035a1c2e4f6",
    requester: "camille.durand",
    requesterId: "usr-9c1e4f6a",
    account: "acc_prod_pg_01",
    accountId: "acc-4f2a9c1e",
    protocol: "rdp",
    target: "srv-prod-pg-01.corp.example",
    createdAt: "21:12:40",
    expiresAt: "22:30:00",
    breakGlass: false,
    ticket: "INC-4821",
    justification: "Diagnostic de saturation sur la base de production",
    decision: "Approuvée par marc.lefevre à 21:12",
    activity: [
      { at: "21:32:05", command: "psql -U postgres -d production" },
      { at: "21:32:48", command: "select count(*) from pg_stat_activity;" },
      { at: "21:33:10", command: "select pid, state from pg_stat_activity where state <> 'idle';" },
      { at: "21:34:02", command: "select * from pg_stat_activity where wait_event_type = 'Lock';" },
      { at: "21:35:41", command: "\\dt" },
      { at: "21:36:12", command: "\\q" },
    ],
    state: "active",
    gateway: "gw-eu-1",
    durationMinutes: 34,
    latencyMs: 48,
    fps: 30,
    bitrateMbps: 4.2,
    quality: "Bonne",
    correlationId: "corr-4f2a9c1e",
    executionIdentity: "acc_prod_pg_01",
  },
  {
    id: "ses_7b1d3e5f9a2c4d6e8f0a1b2c",
    requester: "yanis.moreau",
    requesterId: "usr-2b4d6f8a",
    account: "acc_prod_erp_02",
    accountId: "acc-7b1d3e5f",
    protocol: "vnc",
    target: "srv-erp-02.corp.example",
    createdAt: "21:20:18",
    expiresAt: "23:10:00",
    breakGlass: false,
    ticket: "INC-4830",
    justification: "Contrôle visuel de l'interface comptable",
    decision: "Approuvée par claire.martin à 21:21",
    activity: [],
    state: "idle",
    gateway: "gw-eu-1",
    durationMinutes: 19,
    latencyMs: 86,
    fps: 12,
    bitrateMbps: 1.1,
    quality: "Correcte",
    correlationId: "corr-7b1d3e5f",
    executionIdentity: "acc_prod_erp_02",
  },
  {
    id: "ses_9c8e7d6f5a4b3c2d1e0f9a8b",
    requester: "sofia.benali",
    requesterId: "usr-5e7a9c1b",
    account: "acc_bastion_admin",
    accountId: "acc-9c8e7d6f",
    protocol: "ssh",
    target: "bastion-01.corp.example",
    createdAt: "21:25:02",
    expiresAt: "22:25:00",
    breakGlass: true,
    ticket: "BG-0117",
    justification: "Urgence : perte d'accès administrateur",
    decision: "Break-Glass approuvée — revue sous 24 h",
    activity: [
      { at: "21:25:40", command: "sudo -i" },
      { at: "21:26:05", command: "systemctl status sshd" },
      { at: "21:27:22", command: "journalctl -u sshd -n 50" },
      { at: "21:28:03", command: "tail -f /var/log/auth.log" },
    ],
    state: "shadowed",
    gateway: "gw-eu-2",
    durationMinutes: 22,
    correlationId: "corr-9c8e7d6f",
    initiator: "marc.lefevre",
    executionIdentity: "acc_bastion_admin",
    intervention: { mode: "shadow", by: "admin.demo" },
  },
  {
    id: "ses_1a2b3c4d5e6f7a8b9c0d1e2f",
    requester: "lucas.petit",
    requesterId: "usr-8f0a1b2c",
    account: "acc_finance_db",
    accountId: "acc-1a2b3c4d",
    protocol: "rdp",
    target: "srv-fin-01.corp.example",
    createdAt: "21:38:55",
    expiresAt: "22:05:00",
    breakGlass: false,
    ticket: "INC-4844",
    justification: "Correction d'un lot de paie bloqué",
    decision: "En attente d'approbation",
    activity: [],
    state: "active",
    gateway: "gw-eu-2",
    durationMinutes: 8,
    latencyMs: 95,
    fps: 24,
    bitrateMbps: 2.8,
    quality: "Correcte",
    correlationId: "corr-1a2b3c4d",
    executionIdentity: "acc_finance_db",
  },
  {
    id: "ses_5d4c3b2a1f0e9d8c7b6a5f4e",
    requester: "nadia.roche",
    requesterId: "usr-6b2c4d6e",
    account: "acc_web_admin",
    accountId: "acc-5d4c3b2a",
    protocol: "rdp",
    target: "console-web-01.corp.example",
    createdAt: "20:55:10",
    expiresAt: "22:15:00",
    breakGlass: false,
    ticket: "INC-4850",
    justification: "Redémarrage d'un service web bloqué",
    decision: "Approuvée par claire.martin à 20:56",
    activity: [],
    state: "disconnected",
    gateway: "gw-eu-2",
    durationMinutes: 72,
    latencyMs: 132,
    fps: 8,
    bitrateMbps: 0.6,
    quality: "Dégradée",
    correlationId: "corr-5d4c3b2a",
    executionIdentity: "acc_web_admin",
  },
];

export function sessionById(id: string): ProtoSession | undefined {
  return SESSIONS.find((session) => session.id === id);
}

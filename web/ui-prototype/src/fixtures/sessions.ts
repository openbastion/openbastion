// Données SIMULÉES de la maquette. Aucun nom, identifiant ou horaire ne vient d'un service réel.
// Fixtures isolées : aucune requête réseau ne les alimente et rien ne les envoie.

export type SessionProtocol = "rdp" | "vnc" | "ssh";

export interface ActivityEntry {
  at: string;
  command: string;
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
}

export const PROTOCOL_LABEL: Record<SessionProtocol, string> = {
  rdp: "RDP",
  vnc: "VNC",
  ssh: "SSH",
};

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
  },
];

export function sessionById(id: string): ProtoSession | undefined {
  return SESSIONS.find((session) => session.id === id);
}

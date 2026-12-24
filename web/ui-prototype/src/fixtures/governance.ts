// Données SIMULÉES de la maquette pour les écrans de pilotage : vue d'ensemble, inventaire,
// utilisateurs, politiques et journal d'audit. Aucune valeur ne vient d'un service réel.

/* ---------- Vue d'ensemble ---------- */

export const OVERVIEW_KPIS = [
  { id: "sessions", label: "Sessions actives", value: "6", sub: "+2 sur 1 h · 4 RDP, 1 VNC, 1 SSH" },
  { id: "fleet", label: "Parc de cibles", value: "9 / 11", sub: "1 en maintenance · 1 hors ligne" },
  { id: "transport", label: "Qualité de transport", value: "68 ms", sub: "Latence médiane · 2 flux dégradés" },
  { id: "security", label: "Sécurité (24 h)", value: "3", sub: "1 refus d'auth · 2 interventions en cours" },
];

// Série d'illustration sur 24 h : sessions concurrentes observées (valeurs simulées).
export const ACTIVITY_SERIES = [3, 2, 2, 1, 1, 2, 3, 5, 7, 8, 7, 6, 7, 8, 9, 8, 7, 6, 5, 4, 4, 3, 3, 2];

export const OVERVIEW_GATEWAYS = [
  { name: "gw-eu-1", role: "Gateway RDP/VNC", sessions: 3, capacity: 12, state: "online" as const },
  { name: "gw-eu-2", role: "Gateway RDP/VNC", sessions: 2, capacity: 12, state: "online" as const },
  { name: "ssh-eu-1", role: "Proxy SSH", sessions: 1, capacity: 20, state: "online" as const },
  { name: "gw-us-1", role: "Gateway RDP/VNC", sessions: 0, capacity: 12, state: "degraded" as const },
];

/* ---------- Inventaire des cibles & passerelles ---------- */

export type TargetKind = "rdp" | "vnc" | "ssh" | "db" | "web" | "k8s" | "network" | "gateway";
export type TargetState = "online" | "degraded" | "offline" | "maintenance";
export type TargetFamily = "hosts" | "databases" | "other" | "gateways";

export interface InventoryTarget {
  id: string;
  name: string;
  kind: TargetKind;
  family: TargetFamily;
  environment: string;
  endpoint: string;
  state: TargetState;
  load?: number;
  maxSessions?: number;
  tags: string[];
  version?: string;
  lastSeen: string;
}

export const TARGET_KIND_LABEL: Record<TargetKind, string> = {
  rdp: "RDP",
  vnc: "VNC",
  ssh: "SSH / Jump",
  db: "Base de données",
  web: "Web",
  k8s: "Kubernetes",
  network: "Réseau",
  gateway: "Passerelle",
};

export const TARGET_STATE_LABEL: Record<TargetState, string> = {
  online: "En ligne",
  degraded: "Dégradée",
  offline: "Hors ligne",
  maintenance: "Maintenance",
};

export const TARGET_STATE_TONE: Record<TargetState, "ok" | "warn" | "danger" | "info"> = {
  online: "ok",
  degraded: "warn",
  offline: "danger",
  maintenance: "info",
};

export const TARGET_FAMILY_TABS = [
  { id: "all", label: "Tout" },
  { id: "hosts", label: "Bureaux & hôtes" },
  { id: "databases", label: "Bases de données" },
  { id: "other", label: "Autres cibles" },
  { id: "gateways", label: "Passerelles" },
];

export const TARGETS: InventoryTarget[] = [
  { id: "tgt-01", name: "srv-fin-01.corp.example", kind: "rdp", family: "hosts", environment: "prod", endpoint: "srv-fin-01.corp.example:3389", state: "online", load: 2, maxSessions: 4, tags: ["finance", "windows"], lastSeen: "il y a 12 s" },
  { id: "tgt-02", name: "srv-erp-02.corp.example", kind: "vnc", family: "hosts", environment: "prod", endpoint: "srv-erp-02.corp.example:5900", state: "degraded", load: 1, maxSessions: 2, tags: ["erp", "linux"], lastSeen: "il y a 40 s" },
  { id: "tgt-03", name: "bastion-01.corp.example", kind: "ssh", family: "hosts", environment: "prod", endpoint: "bastion-01.corp.example:22", state: "online", load: 1, maxSessions: 8, tags: ["bastion", "linux"], lastSeen: "il y a 5 s" },
  { id: "tgt-04", name: "pool-vdi-compta", kind: "rdp", family: "hosts", environment: "prod", endpoint: "pool-vdi-compta.corp.example", state: "maintenance", load: 0, maxSessions: 12, tags: ["vdi", "drainage"], lastSeen: "il y a 3 min" },
  { id: "tgt-05", name: "pg-prod-eu-01", kind: "db", family: "databases", environment: "prod", endpoint: "pg-prod-eu-01.corp.example:5432", state: "online", load: 1, maxSessions: 3, tags: ["postgresql", "lecture seule"], lastSeen: "il y a 18 s" },
  { id: "tgt-06", name: "mysql-staging-02", kind: "db", family: "databases", environment: "staging", endpoint: "mysql-staging-02.corp.example:3306", state: "online", load: 0, maxSessions: 2, tags: ["mysql"], lastSeen: "il y a 55 s" },
  { id: "tgt-07", name: "app-k8s-staging", kind: "k8s", family: "other", environment: "staging", endpoint: "app-k8s-staging.corp.example", state: "online", load: 0, maxSessions: 4, tags: ["kubernetes"], lastSeen: "il y a 1 min" },
  { id: "tgt-08", name: "console-web-01.corp.example", kind: "web", family: "other", environment: "prod", endpoint: "console-web-01.corp.example", state: "online", load: 1, maxSessions: 2, tags: ["web", "interne"], lastSeen: "il y a 22 s" },
  { id: "tgt-09", name: "fw-edge-01.corp.example", kind: "network", family: "other", environment: "prod", endpoint: "fw-edge-01.corp.example:443", state: "offline", load: 0, maxSessions: 1, tags: ["réseau", "pare-feu"], lastSeen: "il y a 14 min" },
  { id: "tgt-10", name: "gw-eu-1", kind: "gateway", family: "gateways", environment: "prod", endpoint: "gw-eu-1.internal", state: "online", load: 3, maxSessions: 12, tags: ["gateway", "rdp"], version: "2.4.1", lastSeen: "il y a 3 s" },
  { id: "tgt-11", name: "gw-eu-2", kind: "gateway", family: "gateways", environment: "prod", endpoint: "gw-eu-2.internal", state: "online", load: 2, maxSessions: 12, tags: ["gateway", "rdp"], version: "2.4.1", lastSeen: "il y a 3 s" },
  { id: "tgt-12", name: "gw-us-1", kind: "gateway", family: "gateways", environment: "prod", endpoint: "gw-us-1.internal", state: "degraded", load: 0, maxSessions: 12, tags: ["gateway", "rdp"], version: "2.3.9", lastSeen: "il y a 28 s" },
];

/* ---------- Utilisateurs & groupes ---------- */

export interface Assignment {
  target: string;
  level: "standard" | "admin-local" | "shadow";
}

export interface GovernanceUser {
  id: string;
  name: string;
  displayName: string;
  role: "user" | "helpdesk" | "auditor" | "admin";
  status: "active" | "suspended";
  source: "annuaire" | "local";
  groups: string[];
  maxSessions: number;
  maxDurationMin: number;
  idleTimeoutMin: number;
  assignments: Assignment[];
  recentSessions: { at: string; target: string; result: string }[];
}

export const ROLE_LABEL: Record<GovernanceUser["role"], string> = {
  user: "Utilisateur",
  helpdesk: "Helpdesk / Auditeur",
  auditor: "Auditeur",
  admin: "Admin",
};

export const ACCESS_LEVEL_LABEL: Record<Assignment["level"], string> = {
  standard: "Standard",
  "admin-local": "Admin local",
  shadow: "Shadow autorisé",
};

export const GOVERNANCE_USERS: GovernanceUser[] = [
  {
    id: "usr-4b8e20d1",
    name: "lucas.petit",
    displayName: "Lucas Petit",
    role: "user",
    status: "active",
    source: "annuaire",
    groups: ["finance"],
    maxSessions: 2,
    maxDurationMin: 120,
    idleTimeoutMin: 15,
    assignments: [
      { target: "srv-fin-01.corp.example", level: "standard" },
      { target: "pg-prod-eu-01", level: "standard" },
    ],
    recentSessions: [
      { at: "2026-12-23T21:38:55Z", target: "srv-fin-01.corp.example", result: "Approuvée" },
      { at: "2026-12-22T14:02:10Z", target: "pg-prod-eu-01", result: "Terminée" },
    ],
  },
  {
    id: "usr-9d1f7c02",
    name: "sofia.benali",
    displayName: "Sofia Benali",
    role: "admin",
    status: "active",
    source: "annuaire",
    groups: ["secops", "admins"],
    maxSessions: 4,
    maxDurationMin: 240,
    idleTimeoutMin: 30,
    assignments: [
      { target: "bastion-01.corp.example", level: "admin-local" },
      { target: "app-k8s-staging", level: "admin-local" },
    ],
    recentSessions: [
      { at: "2026-12-23T21:25:02Z", target: "bastion-01.corp.example", result: "Break-Glass" },
    ],
  },
  {
    id: "usr-2b4d6f8a",
    name: "yanis.moreau",
    displayName: "Yanis Moreau",
    role: "user",
    status: "active",
    source: "local",
    groups: ["comptabilite"],
    maxSessions: 2,
    maxDurationMin: 90,
    idleTimeoutMin: 15,
    assignments: [{ target: "srv-erp-02.corp.example", level: "standard" }],
    recentSessions: [{ at: "2026-12-23T21:20:18Z", target: "srv-erp-02.corp.example", result: "Active" }],
  },
  {
    id: "usr-6b2c4d6e",
    name: "nadia.roche",
    displayName: "Nadia Roche",
    role: "helpdesk",
    status: "active",
    source: "annuaire",
    groups: ["helpdesk"],
    maxSessions: 3,
    maxDurationMin: 180,
    idleTimeoutMin: 20,
    assignments: [
      { target: "console-web-01.corp.example", level: "standard" },
      { target: "pool-vdi-compta", level: "shadow" },
    ],
    recentSessions: [{ at: "2026-12-23T20:55:10Z", target: "console-web-01.corp.example", result: "Active" }],
  },
  {
    id: "usr-7c3e5a9d",
    name: "claire.martin",
    displayName: "Claire Martin",
    role: "auditor",
    status: "suspended",
    source: "annuaire",
    groups: ["audit"],
    maxSessions: 1,
    maxDurationMin: 60,
    idleTimeoutMin: 10,
    assignments: [],
    recentSessions: [],
  },
];

export interface GovernanceGroup {
  id: string;
  name: string;
  role: GovernanceUser["role"];
  members: number;
  assignments: Assignment[];
}

export const GOVERNANCE_GROUPS: GovernanceGroup[] = [
  { id: "grp-finance", name: "finance", role: "user", members: 14, assignments: [{ target: "srv-fin-01.corp.example", level: "standard" }] },
  { id: "grp-helpdesk", name: "helpdesk", role: "helpdesk", members: 5, assignments: [{ target: "pool-vdi-compta", level: "shadow" }] },
  { id: "grp-secops", name: "secops", role: "admin", members: 3, assignments: [{ target: "bastion-01.corp.example", level: "admin-local" }] },
  { id: "grp-audit", name: "audit", role: "auditor", members: 2, assignments: [] },
];

/* ---------- Politiques & sécurité ---------- */

export interface PolicyRule {
  id: string;
  name: string;
  effect: "allow" | "deny";
  subject: string;
  target: string;
  action: string;
  condition: string;
  priority: number;
  updatedAt: string;
}

export const POLICY_RULES: PolicyRule[] = [
  { id: "pol-01", name: "Refus bases de données en écriture", effect: "deny", subject: "*", target: "pg-prod-eu-01", action: "session:write", condition: "rôle ≠ admin", priority: 10, updatedAt: "2026-12-18T09:12:00Z" },
  { id: "pol-02", name: "Accès finance au serveur de paie", effect: "allow", subject: "groupe:finance", target: "srv-fin-01.corp.example", action: "session:connect", condition: "MFA validée · 08:00–20:00", priority: 20, updatedAt: "2026-12-20T16:40:00Z" },
  { id: "pol-03", name: "Observation autorisée au helpdesk", effect: "allow", subject: "groupe:helpdesk", target: "pool-vdi-compta", action: "session:shadow", condition: "motif obligatoire", priority: 30, updatedAt: "2026-12-19T11:05:00Z" },
  { id: "pol-04", name: "Break-Glass administrateurs", effect: "allow", subject: "groupe:secops", target: "bastion-01.corp.example", action: "session:breakglass", condition: "double validation · enregistrement forcé", priority: 40, updatedAt: "2026-12-21T08:30:00Z" },
  { id: "pol-05", name: "Refus par défaut", effect: "deny", subject: "*", target: "*", action: "*", condition: "aucune règle ne correspond", priority: 999, updatedAt: "2026-12-01T00:00:00Z" },
];

export const POLICY_BLOCKS = [
  {
    id: "auth",
    title: "Authentification & MFA",
    description: "Exigence MFA à l'ouverture du portail et pour les actions sensibles.",
    settings: [
      { label: "MFA à l'ouverture du portail", value: "Obligatoire" },
      { label: "Step-Up MFA — cibles sensibles", value: "FIDO2 / WebAuthn" },
      { label: "Durée de validité du jeton", value: "60 min" },
    ],
  },
  {
    id: "dlp",
    title: "Presse-papiers & périphériques (DLP)",
    description: "Contrôle des échanges entre le poste et la session distante.",
    settings: [
      { label: "Mode presse-papiers", value: "Bidirectionnel" },
      { label: "Transfert de fichiers", value: "Autorisé sur srv-fin-01" },
      { label: "Audio / imprimantes / capture", value: "Désactivés" },
    ],
  },
  {
    id: "shadow",
    title: "Shadowing & contrôle à distance",
    description: "Observation et prise en main encadrées par rôle et par motif.",
    settings: [
      { label: "Observation (Shadow)", value: "SecOps + Helpdesk" },
      { label: "Prise en main", value: "Consentement explicite" },
      { label: "Motif d'intervention", value: "Obligatoire" },
    ],
  },
  {
    id: "recording",
    title: "Enregistrement de session",
    description: "Capture vidéo et événements, conservation et accès restreint.",
    settings: [
      { label: "Capture vidéo / événements", value: "Activée (WORM)" },
      { label: "Rétention", value: "90 jours" },
      { label: "Lecture des enregistrements", value: "session-auditor" },
    ],
  },
  {
    id: "schedule",
    title: "Horaires & restrictions réseau",
    description: "Plages horaires autorisées et listes d'adresses.",
    settings: [
      { label: "Plage horaire", value: "Lun–Ven · 07:00–20:00 (Europe/Paris)" },
      { label: "Plages autorisées", value: "10.0.0.0/8" },
      { label: "Plages bloquées", value: "Aucune" },
    ],
  },
];

export const POLICY_SUBJECTS = [
  { id: "groupe:finance", label: "groupe:finance" },
  { id: "groupe:helpdesk", label: "groupe:helpdesk" },
  { id: "groupe:secops", label: "groupe:secops" },
  { id: "groupe:audit", label: "groupe:audit" },
];

export const POLICY_TARGETS = [
  { id: "srv-fin-01.corp.example", label: "srv-fin-01.corp.example" },
  { id: "pg-prod-eu-01", label: "pg-prod-eu-01" },
  { id: "pool-vdi-compta", label: "pool-vdi-compta" },
  { id: "bastion-01.corp.example", label: "bastion-01.corp.example" },
];

export const POLICY_ACTIONS = [
  { id: "session:connect", label: "session:connect" },
  { id: "session:write", label: "session:write" },
  { id: "session:shadow", label: "session:shadow" },
  { id: "session:breakglass", label: "session:breakglass" },
];

// Évaluation strictement explicative : première règle applicable par priorité, refus par défaut.
export function simulatePolicy(subject: string, target: string, action: string) {
  const candidates = POLICY_RULES.filter(
    (rule) =>
      (rule.subject === "*" || rule.subject === subject) &&
      (rule.target === "*" || rule.target === target) &&
      (rule.action === "*" || rule.action === action),
  ).sort((a, b) => a.priority - b.priority);
  const rule = candidates[0] ?? POLICY_RULES[POLICY_RULES.length - 1];
  const explanation = candidates.map(
    (candidate, index) => `${index === 0 ? "Retenue" : "Écartée"} · priorité ${candidate.priority} — ${candidate.name}`,
  );
  return { decision: rule.effect, rule, explanation };
}

/* ---------- Journal d'audit ---------- */

export type AuditResult = "success" | "denied" | "error";

export interface AuditEvent {
  id: string;
  at: string;
  type: string;
  actor: string;
  target: string;
  sourceIp: string;
  result: AuditResult;
  correlationId: string;
  sessionId?: string;
  details: Record<string, string>;
}

export const AUDIT_RESULT_LABEL: Record<AuditResult, string> = {
  success: "Succès",
  denied: "Refusé",
  error: "Erreur",
};

export const AUDIT_RESULT_TONE: Record<AuditResult, "ok" | "danger" | "warn"> = {
  success: "ok",
  denied: "danger",
  error: "warn",
};

export const AUDIT_TYPES = [
  "auth.login",
  "auth.failed",
  "session.start",
  "session.disconnect",
  "session.shadow.start",
  "session.takeover.start",
  "session.admin_launch.start",
  "session.breakglass.start",
  "policy.updated",
  "host.maintenance",
];

export const AUDIT_EVENTS: AuditEvent[] = [
  { id: "evt-01", at: "2026-12-23T21:38:55Z", type: "session.start", actor: "lucas.petit", target: "srv-fin-01.corp.example", sourceIp: "10.0.4.21", result: "success", correlationId: "corr-1a2b3c4d", sessionId: "ses_1a2b3c4d5e6f7a8b9c0d1e2f", details: { protocol: "rdp", gateway: "gw-eu-2", ticket: "INC-4844" } },
  { id: "evt-02", at: "2026-12-23T21:25:02Z", type: "session.breakglass.start", actor: "sofia.benali", target: "bastion-01.corp.example", sourceIp: "10.0.4.33", result: "success", correlationId: "corr-9c8e7d6f", sessionId: "ses_9c8e7d6f5a4b3c2d1e0f9a8b", details: { justification: "Perte d'accès administrateur", recording: "forcé", reference: "BG-0117" } },
  { id: "evt-03", at: "2026-12-23T21:22:10Z", type: "session.shadow.start", actor: "admin.demo", target: "bastion-01.corp.example", sourceIp: "10.0.4.10", result: "success", correlationId: "corr-9c8e7d6f", sessionId: "ses_9c8e7d6f5a4b3c2d1e0f9a8b", details: { consent_mode: "notified", justification: "Diagnostic sshd" } },
  { id: "evt-04", at: "2026-12-23T21:14:47Z", type: "auth.failed", actor: "inconnu", target: "auth", sourceIp: "10.0.7.88", result: "denied", correlationId: "corr-2f6b8a0c", details: { reason: "mot de passe invalide", attempts: "2" } },
  { id: "evt-05", at: "2026-12-23T20:58:31Z", type: "policy.updated", actor: "sofia.benali", target: "pol-02", sourceIp: "10.0.4.33", result: "success", correlationId: "corr-5a1c9e3f", details: { change: "Plage horaire 07:00–20:00", before: "06:00–22:00" } },
  { id: "evt-06", at: "2026-12-23T20:41:12Z", type: "host.maintenance", actor: "sofia.benali", target: "pool-vdi-compta", sourceIp: "10.0.4.33", result: "success", correlationId: "corr-7d3f1b9a", details: { mode: "drainage", newSessions: "bloquées" } },
  { id: "evt-07", at: "2026-12-23T20:20:05Z", type: "session.takeover.start", actor: "nadia.roche", target: "pool-vdi-compta", sourceIp: "10.0.4.18", result: "denied", correlationId: "corr-8e4a2c6b", details: { mode: "exclusive", reason: "consentement refusé" } },
  { id: "evt-08", at: "2026-12-23T19:55:40Z", type: "session.disconnect", actor: "yanis.moreau", target: "srv-erp-02.corp.example", sourceIp: "10.0.4.27", result: "success", correlationId: "corr-7b1d3e5f", sessionId: "ses_7b1d3e5f9a2c4d6e8f0a1b2c", details: { duration_sec: "1140", reason: "inactivité" } },
  { id: "evt-09", at: "2026-12-23T18:10:22Z", type: "session.admin_launch.start", actor: "sofia.benali", target: "app-k8s-staging", sourceIp: "10.0.4.33", result: "error", correlationId: "corr-3c9e7a1d", details: { protocol: "k8s", reason: "passerelle indisponible" } },
  { id: "evt-10", at: "2026-12-23T17:45:00Z", type: "auth.login", actor: "nadia.roche", target: "auth", sourceIp: "10.0.4.18", result: "success", correlationId: "corr-6b2c4d6e", details: { method: "passkey", mfa: "validée" } },
];

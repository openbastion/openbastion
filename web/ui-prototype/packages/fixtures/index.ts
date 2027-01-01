import type { DemoRequest, DemoResource, DemoSession } from "../types";

export const resources: DemoResource[] = [
  { id: "ast-001", name: "api-prod-01", description: "API gateway de production", protocol: "ssh", environment: "Production", host: "10.24.8.11", group: "Core Platform", health: "healthy", lastAccess: "Il y a 12 min", favorite: true, tags: ["linux", "critical"] },
  { id: "ast-002", name: "postgres-primary", description: "Base transactionnelle principale", protocol: "postgresql", environment: "Production", host: "db-prod.internal:5432", group: "Data Platform", health: "healthy", lastAccess: "Il y a 34 min", favorite: true, tags: ["database", "critical"] },
  { id: "ast-003", name: "win-finance-02", description: "Serveur applicatif Finance", protocol: "rdp", environment: "Production", host: "10.24.12.42", group: "Finance", health: "degraded", lastAccess: "Hier, 16:42", favorite: true, tags: ["windows", "finance"] },
  { id: "ast-004", name: "k8s-prod-eu1", description: "Cluster Kubernetes Europe", protocol: "kubernetes", environment: "Production", host: "k8s-eu1.internal", group: "Platform Engineering", health: "healthy", lastAccess: "Il y a 1 h", favorite: false, tags: ["kubernetes", "cluster"] },
  { id: "ast-005", name: "bastion-staging-01", description: "Nœud de validation staging", protocol: "ssh", environment: "Staging", host: "10.25.4.19", group: "Core Platform", health: "healthy", lastAccess: "Il y a 2 h", favorite: false, tags: ["linux", "staging"] },
  { id: "ast-006", name: "redis-cache-dev", description: "Cache de développement", protocol: "mysql", environment: "Development", host: "cache-dev.internal:6379", group: "Data Platform", health: "offline", lastAccess: "Il y a 3 jours", favorite: false, tags: ["cache", "dev"] },
  { id: "ast-007", name: "web-admin-prod", description: "Console interne d'administration", protocol: "https", environment: "Production", host: "admin.internal", group: "Internal Apps", health: "healthy", lastAccess: "Il y a 18 min", favorite: false, tags: ["web", "internal"] },
  { id: "ast-008", name: "jump-vnc-01", description: "Poste de support distant", protocol: "vnc", environment: "Staging", host: "10.25.7.30", group: "Support", health: "healthy", lastAccess: "Il y a 5 h", favorite: false, tags: ["desktop", "support"] },
];

export const sessions: DemoSession[] = [
  { id: "ses-8F2A91", resourceId: "ast-001", resourceName: "api-prod-01", protocol: "ssh", user: "a.martin", status: "active", startedAt: "14:32:08", duration: "18 min", risk: "low" },
  { id: "ses-8F2A87", resourceId: "ast-003", resourceName: "win-finance-02", protocol: "rdp", user: "s.dubois", status: "active", startedAt: "14:18:42", duration: "31 min", risk: "medium" },
  { id: "ses-8F2A61", resourceId: "ast-002", resourceName: "postgres-primary", protocol: "postgresql", user: "j.bernard", status: "recorded", startedAt: "13:56:11", duration: "12 min", risk: "low" },
  { id: "ses-8F2A54", resourceId: "ast-004", resourceName: "k8s-prod-eu1", protocol: "kubernetes", user: "m.rousseau", status: "active", startedAt: "13:42:05", duration: "46 min", risk: "high" },
];

export const requests: DemoRequest[] = [
  { id: "REQ-2026-0418", resourceName: "postgres-primary", protocol: "postgresql", requestedAt: "14:41", status: "pending", duration: "2 heures", justification: "Diagnostic incident transactionnel INC-2841" },
  { id: "REQ-2026-0417", resourceName: "win-finance-02", protocol: "rdp", requestedAt: "13:08", status: "pending", duration: "1 heure", justification: "Maintenance planifiée CHG-1192" },
  { id: "REQ-2026-0412", resourceName: "api-prod-01", protocol: "ssh", requestedAt: "Hier", status: "approved", duration: "30 minutes", justification: "Déploiement correctif" },
];

export const activity = [
  { time: "14:42:18", title: "Session SSH démarrée", detail: "api-prod-01 · a.martin", tone: "success" },
  { time: "14:39:02", title: "Demande d'accès soumise", detail: "postgres-primary · REQ-2026-0418", tone: "info" },
  { time: "14:31:44", title: "Politique d'accès évaluée", detail: "POL-PROD-SSH · Autorisation accordée", tone: "success" },
  { time: "14:20:10", title: "Connecteur Active Directory synchronisé", detail: "ad-eu-west · 1 248 identités", tone: "neutral" },
];

export const metrics = [
  { label: "Sessions actives", value: "128", change: "+12,4 %", note: "vs. période précédente", icon: "sessions" },
  { label: "Demandes en attente", value: "14", change: "4 urgentes", note: "à examiner aujourd'hui", icon: "requests" },
  { label: "Assets protégés", value: "1 284", change: "+38", note: "sur les 30 derniers jours", icon: "assets" },
  { label: "Alertes critiques", value: "03", change: "2 non traitées", note: "nécessitent une investigation", icon: "alerts" },
];

import type { ComponentType } from "react";
import {
  Dashboard,
  Database,
  List,
  Monitor,
  Copy,
  Eye,
  FileTransfer,
  Home,
  Key,
  Play,
  Search,
  Shield,
  Sliders,
  Terminal,
  User,
  Users,
} from "./design/icons";

// Les icônes du parcours sont des composants de l'Atelier (aucune dépendance externe).
export type PrototypeIcon = ComponentType<{ size?: number; className?: string }>;

export type RouteId =
  | "sessions"
  | "inspection"
  | "toolbar"
  | "shadowing"
  | "clipboard"
  | "transfers"
  | "replay"
  | "step-up"
  | "approval"
  | "overview"
  | "inventory"
  | "identities"
  | "policies"
  | "audit"
  | "portal"
  | "requests"
  | "profile"
  | "nexus-ssh"
  | "nexus-rdp"
  | "tenant-model"
  | "tenant-isolation"
  | "ops-readiness";

export type RouteGroup = "sessions" | "securite" | "pilotage" | "portail";

export interface PrototypeRoute {
  id: RouteId;
  path: string;
  label: string;
  description: string;
  group: RouteGroup;
  icon: PrototypeIcon;
}

// Les seize écrans de la maquette interactive : parcours sessions et sécurité, puis pilotage
// (proposition Admin UI) et portail/compte.
export const ROUTES: PrototypeRoute[] = [
  { id: "sessions", path: "/sessions", label: "Liste des sessions", description: "Sessions actives et filtres", group: "sessions", icon: Search },
  { id: "inspection", path: "/inspection", label: "Tiroir d'inspection", description: "Détail d'une session", group: "sessions", icon: Shield },
  { id: "toolbar", path: "/barre-ecran", label: "Barre d'outils RDP", description: "HUD de l'écran distant", group: "sessions", icon: Monitor },
  { id: "shadowing", path: "/supervision", label: "Supervision et shadowing", description: "Observation en lecture seule", group: "sessions", icon: Eye },
  { id: "clipboard", path: "/presse-papiers", label: "Politiques presse-papiers", description: "Copier et coller par sens", group: "sessions", icon: Copy },
  { id: "transfers", path: "/transferts", label: "Transferts", description: "États d'un transfert de fichier", group: "sessions", icon: FileTransfer },
  { id: "replay", path: "/replay", label: "Replay", description: "Timeline d'un enregistrement", group: "sessions", icon: Play },
  { id: "step-up", path: "/step-up-mfa", label: "Demande de step-up MFA", description: "Second facteur pour une action sensible", group: "securite", icon: Key },
  { id: "approval", path: "/approbation", label: "Approbation de connexion", description: "Décider une demande de session", group: "securite", icon: Shield },
  { id: "overview", path: "/vue-ensemble", label: "Vue d'ensemble", description: "KPIs, activité et santé", group: "pilotage", icon: Dashboard },
  { id: "inventory", path: "/inventaire", label: "Inventaire des cibles", description: "Cibles, pools et passerelles", group: "pilotage", icon: Database },
  { id: "identities", path: "/utilisateurs", label: "Utilisateurs & groupes", description: "Droits, quotas, affectations", group: "pilotage", icon: Users },
  { id: "policies", path: "/politiques", label: "Politiques & sécurité", description: "MFA, DLP, shadowing, horaires", group: "pilotage", icon: Sliders },
  { id: "audit", path: "/journal-audit", label: "Journal d'audit", description: "Événements et corrélation", group: "pilotage", icon: List },
  { id: "portal", path: "/portail", label: "Portail — Mes accès", description: "Reprise rapide et cibles", group: "portail", icon: Home },
  { id: "requests", path: "/demandes-acces", label: "Demandes d’accès", description: "Créer et suivre ses demandes", group: "portail", icon: Key },
  { id: "profile", path: "/profil", label: "Profil & WebAuthn", description: "Préférences et enrôlement", group: "portail", icon: User },
  { id: "nexus-ssh", path: "/nexus-ssh", label: "Nexus SSH", description: "Terminal & SFTP (maquette portée)", group: "sessions", icon: Terminal },
  { id: "nexus-rdp", path: "/nexus-rdp", label: "Nexus RDP", description: "Bureau distant (maquette portée)", group: "sessions", icon: Monitor },
  { id: "tenant-model", path: "/multi-tenant", label: "Modèle Multi-Tenant", description: "Contexte, rôles et frontières", group: "pilotage", icon: Users },
  { id: "tenant-isolation", path: "/isolation-tenant", label: "Isolation inter-tenant", description: "Scénarios d'autorisation négatifs", group: "pilotage", icon: Shield },
  { id: "ops-readiness", path: "/readiness-shadow-takeover", label: "Readiness Shadow / Takeover", description: "Préconditions et preuves ADR-0205/0206", group: "pilotage", icon: Eye },
];

export const GROUP_LABELS: Record<RouteGroup, string> = {
  sessions: "Parcours — Sessions",
  securite: "Parcours — Sécurité",
  pilotage: "Pilotage — Admin UI",
  portail: "Portail & compte",
};

export const DEFAULT_ROUTE: RouteId = "sessions";

export function routeOf(id: RouteId): PrototypeRoute {
  return ROUTES.find((route) => route.id === id) ?? ROUTES[0];
}

export function chapterOf(id: RouteId): string {
  const index = ROUTES.findIndex((route) => route.id === id);
  return String((index < 0 ? 0 : index) + 1).padStart(2, "0");
}

// `#/sessions`, `#/inspection`… — une route par ancre, partageable sans serveur.
export function routeFromHash(hash: string): RouteId {
  const path = hash.replace(/^#/, "");
  return ROUTES.find((route) => route.path === path)?.id ?? DEFAULT_ROUTE;
}

export function hashFor(id: RouteId): string {
  return `#${routeOf(id).path}`;
}

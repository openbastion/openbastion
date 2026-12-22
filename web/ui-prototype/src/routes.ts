import type { ComponentType } from "react";
import {
  Monitor,
  Copy,
  Eye,
  FileTransfer,
  Key,
  Play,
  Search,
  Shield,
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
  | "approval";

export type RouteGroup = "sessions" | "securite";

export interface PrototypeRoute {
  id: RouteId;
  path: string;
  label: string;
  description: string;
  group: RouteGroup;
  icon: PrototypeIcon;
}

// Les neuf écrans de la maquette interactive, dans l'ordre du propriétaire.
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
];

export const GROUP_LABELS: Record<RouteGroup, string> = {
  sessions: "Parcours — Sessions",
  securite: "Parcours — Sécurité",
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

import type { AppNavigationIcon } from "@openbastion/ui";
import {
  Approval,
  ClipboardControl,
  FileTransfer,
  LiveSession,
  Mfa,
  Rdp,
  Session,
  SessionMonitoring,
  SessionReplay,
} from "@openbastion/icons";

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
  icon: AppNavigationIcon;
}

// The nine screens of the interactive mock-up, in the owner's order.
export const ROUTES: PrototypeRoute[] = [
  { id: "sessions", path: "/sessions", label: "Liste des sessions", description: "Sessions actives et filtres", group: "sessions", icon: LiveSession },
  { id: "inspection", path: "/inspection", label: "Tiroir d'inspection", description: "Détail d'une session", group: "sessions", icon: Session },
  { id: "toolbar", path: "/barre-ecran", label: "Barre d'outils RDP", description: "HUD de l'écran distant", group: "sessions", icon: Rdp },
  { id: "shadowing", path: "/supervision", label: "Supervision et shadowing", description: "Observation en lecture seule", group: "sessions", icon: SessionMonitoring },
  { id: "clipboard", path: "/presse-papiers", label: "Politiques presse-papiers", description: "Copier et coller par sens", group: "sessions", icon: ClipboardControl },
  { id: "transfers", path: "/transferts", label: "Transferts", description: "États d'un transfert de fichier", group: "sessions", icon: FileTransfer },
  { id: "replay", path: "/replay", label: "Replay", description: "Timeline d'un enregistrement", group: "sessions", icon: SessionReplay },
  { id: "step-up", path: "/step-up-mfa", label: "Demande de step-up MFA", description: "Second facteur pour une action sensible", group: "securite", icon: Mfa },
  { id: "approval", path: "/approbation", label: "Approbation de connexion", description: "Décider une demande de session", group: "securite", icon: Approval },
];

export const GROUP_LABELS: Record<RouteGroup, string> = {
  sessions: "Sessions",
  securite: "Sécurité",
};

export const DEFAULT_ROUTE: RouteId = "sessions";

export function routeOf(id: RouteId): PrototypeRoute {
  return ROUTES.find((route) => route.id === id) ?? ROUTES[0];
}

// `#/sessions`, `#/inspection`… — a hash route keeps the prototype shareable without a server.
export function routeFromHash(hash: string): RouteId {
  const path = hash.replace(/^#/, "");
  return ROUTES.find((route) => route.path === path)?.id ?? DEFAULT_ROUTE;
}

export function hashFor(id: RouteId): string {
  return `#${routeOf(id).path}`;
}

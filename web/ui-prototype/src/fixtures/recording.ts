// Enregistrement SIMULÉ pour l'écran Replay. Les événements reprennent la forme de ceux que le
// Video Recorder produit (commandes, presse-papiers, observation) — sans contenu de presse-papiers.

export type ReplayEventKind = "command" | "clipboard" | "session";

export interface ReplayEvent {
  id: string;
  atSeconds: number;
  kind: ReplayEventKind;
  label: string;
  detail: string;
}

export const REPLAY_SESSION_ID = "ses_4f2a9c1e8b7d6035a1c2e4f6";
export const REPLAY_DURATION_SECONDS = 760;

export const REPLAY_EVENTS: ReplayEvent[] = [
  { id: "evt_01", atSeconds: 4, kind: "session", label: "Début de l'enregistrement", detail: "Rattachement de l'écran RDP à la session" },
  { id: "evt_02", atSeconds: 38, kind: "command", label: "psql -U postgres -d production", detail: "Terminal" },
  { id: "evt_03", atSeconds: 96, kind: "command", label: "select count(*) from pg_stat_activity;", detail: "47 lignes" },
  { id: "evt_04", atSeconds: 152, kind: "clipboard", label: "Copier depuis la cible — 128 octets", detail: "Empreinte SHA-256 : 3f9a…c2e1 — texte dans l'enregistrement chiffré" },
  { id: "evt_05", atSeconds: 231, kind: "command", label: "select pid, state from pg_stat_activity where state <> 'idle';", detail: "9 lignes" },
  { id: "evt_06", atSeconds: 318, kind: "clipboard", label: "Coller vers la cible — 42 octets", detail: "Empreinte SHA-256 : 9b17…04ad" },
  { id: "evt_07", atSeconds: 402, kind: "command", label: "select * from pg_stat_activity where wait_event_type = 'Lock';", detail: "2 lignes" },
  { id: "evt_08", atSeconds: 510, kind: "command", label: "\\dt", detail: "18 tables" },
  { id: "evt_09", atSeconds: 604, kind: "session", label: "Observation en lecture seule", detail: "Un observateur a rejoint la session (ADR-0205)" },
  { id: "evt_10", atSeconds: 735, kind: "session", label: "Fin de l'enregistrement", detail: "Déconnexion de l'opérateur" },
];

export interface ReplayGap {
  id: string;
  fromSeconds: number;
  toSeconds: number;
  reason: string;
}

// Segment que le Recorder n'a pas fourni : l'interface le signale au lieu de l'inventer.
export const REPLAY_GAPS: ReplayGap[] = [
  { id: "gap_01", fromSeconds: 445, toSeconds: 480, reason: "Segment absent — non fourni par le Recorder" },
];

export function gapAt(seconds: number): ReplayGap | undefined {
  return REPLAY_GAPS.find((gap) => seconds >= gap.fromSeconds && seconds <= gap.toSeconds);
}

export const KIND_LABEL: Record<ReplayEventKind, string> = {
  command: "Commande",
  clipboard: "Presse-papiers",
  session: "Session",
};

export function formatTimecode(totalSeconds: number): string {
  const clamped = Math.max(0, Math.min(REPLAY_DURATION_SECONDS, Math.round(totalSeconds)));
  const minutes = Math.floor(clamped / 60);
  const seconds = clamped % 60;
  return `${String(minutes).padStart(2, "0")}:${String(seconds).padStart(2, "0")}`;
}

export function eventsUpTo(seconds: number): ReplayEvent[] {
  return REPLAY_EVENTS.filter((event) => event.atSeconds <= seconds);
}

export function lastEventAt(seconds: number): ReplayEvent | undefined {
  return eventsUpTo(seconds).at(-1);
}

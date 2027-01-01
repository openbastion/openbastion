import type { TerminalProtocol } from "./contract";

// Why the Kubernetes Proxy ended a terminal, or did not open it: the closed list of the Gateway
// (pkg/terminalstream, KnownKubernetesEnd). SSH gives no reason.
export const terminalEnds = [
  "pin_mismatch", "target_auth_failed", "target_refused", "cluster_unreachable", "site_unreachable", "cluster_answer", "cluster_forbidden",
  "token_too_broad", "pod_unavailable", "pod_replaced", "pod_not_chosen", "node_access", "shell_unavailable", "configuration",
  "too_many_connections", "proxy_stopping", "audit_unavailable", "recording_unavailable",
  "session_revoked", "session_expired", "session_unavailable",
] as const;
export type TerminalEnd = (typeof terminalEnds)[number];

export function terminalEnd(protocol: TerminalProtocol, event: Pick<CloseEvent, "code" | "reason">): TerminalEnd | null {
  if (protocol !== "kubernetes" || event.code !== 1008) return null;
  return terminalEnds.find((end) => end === event.reason) ?? null;
}

const fr: Record<TerminalEnd, string> = {
  pin_mismatch: "Le serveur n'a pas présenté le certificat attendu de ce cluster. Le jeton n'a pas été envoyé. Prévenez un administrateur.",
  target_auth_failed: "Le cluster refuse le jeton du compte : il a expiré ou a été révoqué. Un administrateur doit créer un compte avec un nouveau jeton.",
  target_refused: "L'adresse de ce cluster n'est pas autorisée par le bastion.",
  cluster_unreachable: "Le cluster ne répond pas. Réessayez plus tard.",
  site_unreachable: "Le site du cluster ne répond pas. Réessayez plus tard, ou prévenez un administrateur.",
  cluster_answer: "Le cluster a donné une réponse inattendue. Rien n'a été ouvert.",
  cluster_forbidden: "Le jeton du compte n'a pas les droits nécessaires : lire le pod et y ouvrir un shell.",
  token_too_broad: "Le jeton du compte a plus de droits que ce qu'il faut pour un shell : le bastion refuse de l'utiliser. Un administrateur doit le restreindre.",
  pod_unavailable: "Le pod ou le conteneur n'existe pas, ou n'est pas en cours d'exécution.",
  pod_replaced: "Le pod a été remplacé pendant l'ouverture. Ouvrez un nouveau terminal pour rejoindre le nouveau pod.",
  pod_not_chosen: "Aucun pod de la liste n'a été choisi à temps. Rien n'a été ouvert.",
  node_access: "Ce conteneur peut agir sur le nœud du cluster, et ce compte n'y est pas autorisé.",
  shell_unavailable: "Le shell du compte n'a pas démarré dans ce conteneur.",
  configuration: "Le compte n'est pas configuré correctement. Prévenez un administrateur.",
  too_many_connections: "Trop de terminaux sont ouverts sur ce bastion. Réessayez plus tard.",
  proxy_stopping: "Le bastion redémarre. Ouvrez un nouveau terminal dans quelques instants.",
  audit_unavailable: "Le journal d'audit ne répond pas : aucune session ne s'ouvre sans lui.",
  recording_unavailable: "L'enregistrement ne répond plus : le terminal est fermé, et la dernière ligne n'a pas été envoyée.",
  session_revoked: "La session a été terminée.",
  session_expired: "La session a expiré.",
  session_unavailable: "La session n'a pas pu continuer. Ouvrez un nouveau terminal.",
};

const en: Record<TerminalEnd, string> = {
  pin_mismatch: "The server did not present the certificate expected of this cluster. The token was not sent. Tell an administrator.",
  target_auth_failed: "The cluster refuses the token of the account: it expired or was revoked. An administrator has to create an account with a new token.",
  target_refused: "The address of this cluster is not allowed by the bastion.",
  cluster_unreachable: "The cluster does not answer. Try again later.",
  site_unreachable: "The site of the cluster does not answer. Try again later, or tell an administrator.",
  cluster_answer: "The cluster gave an unexpected answer. Nothing was opened.",
  cluster_forbidden: "The token of the account lacks the rights it needs: to read the pod and to open a shell in it.",
  token_too_broad: "The token of the account has more rights than a shell needs: the bastion refuses to use it. An administrator has to restrict it.",
  pod_unavailable: "The pod or the container does not exist, or is not running.",
  pod_replaced: "The pod was replaced while the shell was opening. Open a new terminal to reach the new pod.",
  pod_not_chosen: "No pod of the list was chosen in time. Nothing was opened.",
  node_access: "This container can act on the node of the cluster, and this account is not allowed to.",
  shell_unavailable: "The shell of the account did not start in this container.",
  configuration: "The account is not configured correctly. Tell an administrator.",
  too_many_connections: "Too many terminals are open on this bastion. Try again later.",
  proxy_stopping: "The bastion is restarting. Open a new terminal in a moment.",
  audit_unavailable: "The audit log does not answer: no session opens without it.",
  recording_unavailable: "Recording no longer answers: the terminal is closed, and the last line was not sent.",
  session_revoked: "The session was ended.",
  session_expired: "The session has expired.",
  session_unavailable: "The session could not go on. Open a new terminal.",
};

/** What an end means for the person; undefined for one this page does not know. */
export function describeEnd(end: string | null, language: "fr" | "en"): string | undefined {
  return end === null ? undefined : (language === "en" ? en : fr)[end as TerminalEnd];
}

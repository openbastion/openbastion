import type { Mode, State, Transaction } from "./protocol";

// The words of the workbench, the same in the Admin UI and in the User Portal, which only say the
// language. A code this page does not know reads as the plain sentence.
export type WorkbenchLanguage = "fr" | "en";

const fr = {
  tabs: "Connexions à la base", tab: (n: number) => `Connexion ${n}`, newTab: "Nouvelle connexion", closeTab: (n: number) => `Fermer la connexion ${n}`,
  limit: (n: number) => `${n} connexions au plus par session.`, noTab: "Aucune connexion ouverte.",
  connecting: "Connexion à la base…", reopen: "Ouvrir une nouvelle connexion",
  mode: { read_only: "Lecture seule", read_write: "Lecture et écriture" } satisfies Record<Mode, string>,
  modeHint: { read_only: "Chaque requête s'exécute dans une transaction en lecture seule, puis est annulée.", read_write: "Ce compte peut modifier la base, dans la limite de ses droits sur elle." } satisfies Record<Mode, string>,
  recorded: "Chaque requête est enregistrée, y compris celles de l'explorateur. Les résultats ne le sont pas. Quitter cette page ferme les connexions et annule ce qui n'est pas validé.",
  server: (version: string) => `Serveur ${version}`,
  editor: "Requête SQL", run: "Exécuter", runHint: "Ctrl+Entrée ou ⌘+Entrée exécute la requête où se trouve le curseur, ou la sélection.", explain: "Plan d'exécution", cancel: "Arrêter", cancelling: "Arrêt demandé…",
  running: (seconds: number) => `En cours depuis ${seconds} s`, timeout: "Durée maximale", timeoutDefault: "Par défaut", minutes: (n: number) => `${n} min`,
  transaction: { idle: "Aucune transaction ouverte", open: "Transaction ouverte", failed: "Transaction en échec : seule l'annulation est possible" } satisfies Record<Transaction, string>,
  begin: "Ouvrir une transaction", commit: "Valider", rollback: "Annuler la transaction",
  undone: "La transaction laissée sans requête a été annulée. Rien de ce qu'elle contenait n'a été gardé.",
  nothing: "Écrivez une requête avant de l'exécuter.", tooLong: "Cette requête dépasse 256 Kio.",
  confirmTitle: "Exécuter cette requête ?", confirmText: "Elle retire un objet entier ou modifie toutes les lignes d'une table.", confirm: "Exécuter", keep: "Ne pas exécuter",
  explorer: "Explorateur", reload: "Actualiser", loading: "Lecture…", schemas: "Schémas", empty: "Rien à montrer.", readFailed: "Lecture impossible.", rowsAbout: (n: string) => `environ ${n} lignes`,
  result: "Résultat", structure: "Structure", noResult: "Le résultat de la requête s'affichera ici.", noStructure: "Choisissez une table dans l'explorateur.",
  viewRows: "Voir les lignes", columns: "Colonnes", indexes: "Index", constraints: "Contraintes", statement: "Requête exécutée",
  state: { ok: "Terminée", error: "Refusée par la base", cancelled: "Arrêtée", refused: "Non envoyée", unknown: "Issue inconnue" } satisfies Record<State, string>,
  unknownHint: "La connexion s'est perdue après l'envoi : la requête a pu s'exécuter. Vérifiez avant de la refaire.",
  took: (ms: number) => (ms < 1000 ? `${ms} ms` : `${(ms / 1000).toLocaleString("fr-FR", { maximumFractionDigits: 1 })} s`),
  rows: (n: number) => `${n.toLocaleString("fr-FR")} ligne${n > 1 ? "s" : ""}`, truncated: "Résultat tronqué : la base a rendu plus que ce qui est montré.",
  grid: "Lignes du résultat", rowNumber: "N°", page: (from: number, to: number, total: number) => `${from}–${to} sur ${total}`, previous: "Précédentes", next: "Suivantes",
  position: (line: number, column: number) => `Ligne ${line}, colonne ${column}`, detail: "Détail", hint: "Piste", notices: "Messages de la base",
  cell: (column: string, row: number) => `${column}, ligne ${row}`, cellTitle: "Valeur", cellCut: "Cette valeur est plus longue : seul son début est montré.", close: "Fermer",
  edit: "Modifier", value: "Nouvelle valeur", setNull: "Mettre à NULL", editConfirm: "Exécuter cette requête", editPreview: "Requête qui sera exécutée",
  refused: {
    busy: "Une autre requête est en cours sur cette connexion.", proxy_busy: "Trop de résultats sont en cours de lecture. Réessayez dans un instant.", statement_too_long: "Cette requête est trop longue pour être enregistrée.",
    invalid_statement: "Cette requête ne peut pas être envoyée telle quelle.", session_statement_limit: "Cette session a atteint son nombre maximal de requêtes. Demandez-en une autre.",
    not_a_read: "Ce compte est en lecture seule : seule une requête qui rend des lignes est exécutée.",
    copy_refused: "COPY depuis ou vers le poste n'est pas permis.", not_sent: "La requête n'est pas partie.",
  } as Record<string, string>,
  end: {
    closed: "La connexion est fermée.", revoked: "La session a été terminée.", expired: "La session est arrivée à échéance.", recording_lost: "L'enregistrement n'est plus assuré : la connexion a été coupée.",
    unavailable: "Un service nécessaire ne répond pas ou a refusé. Réessayez.", target_lost: "La base a fermé la connexion.", malformed_message: "Un message illisible a été refusé.",
    too_many_connections: "Trop de connexions sont ouvertes. Fermez-en une.", audit_unavailable: "Le journal d'audit ne répond pas : aucune connexion n'est ouverte.", proxy_stopping: "Le proxy s'arrête. Ouvrez une nouvelle connexion.",
    pin_missing: "Ce compte n'a pas de certificat épinglé. Prévenez un administrateur.", pin_mismatch: "Le certificat de la base n'est pas celui attendu : rien ne lui a été envoyé. Prévenez un administrateur.",
    tls_required: "La base refuse TLS : la connexion est refusée.", target_auth_failed: "La base a refusé ce compte. Prévenez un administrateur.", target_auth_method: "La base demande une authentification qui n'est pas prise en charge.",
    target_unreachable: "La base est injoignable.", target_refused: "L'adresse de cette base n'est pas permise par l'installation.",
    account_too_powerful: "Ce compte est en lecture seule, mais a trop de droits sur la base : la connexion est refusée. Prévenez un administrateur.", target_error: "La base a refusé la connexion.",
    unsupported: "Ce navigateur n'est pas pris en charge.", ticket_invalid: "L'autorisation a expiré avant la connexion.", rate_limited: "Trop de connexions en peu de temps. Attendez une minute.", proxy_unavailable: "Le proxy de bases de données ne répond pas.",
    connect_failed: "La connexion a été refusée.", unreadable: "Un message illisible est arrivé : la connexion est fermée.", connection_lost: "La connexion s'est perdue.",
  } as Record<string, string>,
};

export type WorkbenchText = typeof fr;

const en: WorkbenchText = {
  tabs: "Database connections", tab: (n) => `Connection ${n}`, newTab: "New connection", closeTab: (n) => `Close connection ${n}`,
  limit: (n) => `At most ${n} connections per session.`, noTab: "No open connection.",
  connecting: "Connecting to the database…", reopen: "Open a new connection",
  mode: { read_only: "Read only", read_write: "Read and write" },
  modeHint: { read_only: "Each statement runs in a read-only transaction, then is rolled back.", read_write: "This account can change the database, within its rights on it." },
  recorded: "Every statement is recorded, the explorer's included. Results are not. Leaving this page closes the connections and undoes what is not committed.",
  server: (version) => `Server ${version}`,
  editor: "SQL statement", run: "Run", runHint: "Ctrl+Enter or ⌘+Enter runs the statement at the cursor, or the selection.", explain: "Execution plan", cancel: "Stop", cancelling: "Stopping…",
  running: (seconds) => `Running for ${seconds} s`, timeout: "Time limit", timeoutDefault: "Default", minutes: (n) => `${n} min`,
  transaction: { idle: "No open transaction", open: "Transaction open", failed: "Transaction failed: it can only be rolled back" },
  begin: "Begin a transaction", commit: "Commit", rollback: "Roll back",
  undone: "The transaction left idle was rolled back. Nothing of it was kept.",
  nothing: "Write a statement before running it.", tooLong: "This statement is over 256 KiB.",
  confirmTitle: "Run this statement?", confirmText: "It removes a whole object, or changes every row of a table.", confirm: "Run", keep: "Do not run",
  explorer: "Explorer", reload: "Refresh", loading: "Reading…", schemas: "Schemas", empty: "Nothing to show.", readFailed: "Could not be read.", rowsAbout: (n) => `about ${n} rows`,
  result: "Result", structure: "Structure", noResult: "The result of the statement will show here.", noStructure: "Choose a table in the explorer.",
  viewRows: "View rows", columns: "Columns", indexes: "Indexes", constraints: "Constraints", statement: "Statement run",
  state: { ok: "Done", error: "Refused by the database", cancelled: "Stopped", refused: "Not sent", unknown: "Outcome unknown" },
  unknownHint: "The connection was lost after sending: the statement may have run. Check before running it again.",
  took: (ms) => (ms < 1000 ? `${ms} ms` : `${(ms / 1000).toLocaleString("en-GB", { maximumFractionDigits: 1 })} s`),
  rows: (n) => `${n.toLocaleString("en-GB")} row${n === 1 ? "" : "s"}`, truncated: "Truncated: the database returned more than what is shown.",
  grid: "Rows of the result", rowNumber: "No.", page: (from, to, total) => `${from}–${to} of ${total}`, previous: "Previous", next: "Next",
  position: (line, column) => `Line ${line}, column ${column}`, detail: "Detail", hint: "Hint", notices: "Messages of the database",
  cell: (column, row) => `${column}, row ${row}`, cellTitle: "Value", cellCut: "This value is longer: only its beginning is shown.", close: "Close",
  edit: "Edit", value: "New value", setNull: "Set to NULL", editConfirm: "Run this statement", editPreview: "Statement that will run",
  refused: {
    busy: "Another statement is running on this connection.", proxy_busy: "Too many results are being read. Try again in a moment.", statement_too_long: "This statement is too long to be recorded.",
    invalid_statement: "This statement cannot be sent as it is.", session_statement_limit: "This session has reached its number of statements. Ask for another one.",
    not_a_read: "This account is read only: only a statement that returns rows is run.",
    copy_refused: "COPY from or to this computer is not allowed.", not_sent: "The statement was not sent.",
  },
  end: {
    closed: "The connection is closed.", revoked: "The session was terminated.", expired: "The session has reached its end.", recording_lost: "Recording can no longer be guaranteed: the connection was cut.",
    unavailable: "A required service did not answer, or refused. Try again.", target_lost: "The database closed the connection.", malformed_message: "An unreadable message was refused.",
    too_many_connections: "Too many connections are open. Close one.", audit_unavailable: "The audit journal does not answer: no connection is opened.", proxy_stopping: "The proxy is stopping. Open a new connection.",
    pin_missing: "This account has no pinned certificate. Tell an administrator.", pin_mismatch: "The database's certificate is not the expected one: nothing was sent to it. Tell an administrator.",
    tls_required: "The database refuses TLS: the connection is refused.", target_auth_failed: "The database refused this account. Tell an administrator.", target_auth_method: "The database asks for an authentication that is not supported.",
    target_unreachable: "The database cannot be reached.", target_refused: "This installation does not allow the address of this database.",
    account_too_powerful: "This account is read only, but has too many rights on the database: the connection is refused. Tell an administrator.", target_error: "The database refused the connection.",
    unsupported: "This browser is not supported.", ticket_invalid: "The authorisation lapsed before the connection.", rate_limited: "Too many connections in a short time. Wait a minute.", proxy_unavailable: "The database proxy does not answer.",
    connect_failed: "The connection was refused.", unreadable: "An unreadable message arrived: the connection is closed.", connection_lost: "The connection was lost.",
  },
};

export const workbenchText = (language: WorkbenchLanguage): WorkbenchText => (language === "en" ? en : fr);
export const endText = (text: WorkbenchText, code: string | null): string => text.end[code ?? ""] ?? text.end.closed;

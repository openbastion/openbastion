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
  cell: (column: string, row: number) => `${column}, ligne ${row}`, cellTitle: "Valeur", cellCut: "Cette valeur est plus longue : seul son début est montré.", cellQuoted: "Cette valeur n'est pas du texte : elle est écrite comme l'argument d'une commande.", scanNext: (cursor: string) => `Le parcours continue au curseur ${cursor}.`, close: "Fermer",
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
    target_unreachable: "La base est injoignable.", site_unreachable: "Le site de la base ne répond pas. Réessayez plus tard, ou prévenez un administrateur.", target_refused: "L'adresse de cette base n'est pas permise par l'installation.",
    account_too_powerful: "Ce compte est en lecture seule, mais a trop de droits sur la base : la connexion est refusée. Prévenez un administrateur.", target_error: "La base a refusé la connexion.",
    session_account_failed: "Le compte de cette session n'a pas pu être créé sur la base. Réessayez ; si cela dure, prévenez un administrateur.", session_accounts_pending: "Trop d'anciens comptes de session restent à supprimer sur cette base : aucune connexion n'est ouverte. Prévenez un administrateur.",
    session_accounts_limit: "Cette session a ouvert trop de connexions à la base. Demandez-en une autre.",
    unsupported: "Ce navigateur n'est pas pris en charge.", ticket_invalid: "L'autorisation a expiré avant la connexion.", rate_limited: "Trop de connexions en peu de temps. Attendez une minute.", proxy_unavailable: "Le proxy de bases de données ne répond pas.",
    connect_failed: "La connexion a été refusée.", unreadable: "Un message illisible est arrivé : la connexion est fermée.", connection_lost: "La connexion s'est perdue.",
  } as Record<string, string>,
};

export type WorkbenchText = typeof fr;

// What the workbench of Redis says its own way, and what it alone says.
const redisFr = {
  modeHint: { read_only: "Seules des commandes de lecture sont envoyées.", read_write: "Ce compte peut modifier la base, dans la limite de ses droits sur elle." },
  recorded: fr.recorded,
  editor: "Commande", runHint: "Entrée exécute la commande. Les flèches haut et bas rappellent les précédentes. Un texte avec des espaces s'écrit entre guillemets.",
  undone: "La transaction laissée sans commande a été abandonnée. Rien de ce qu'elle contenait n'a été exécuté.",
  nothing: "Écrivez une commande avant de l'exécuter.", confirmTitle: "Exécuter cette commande ?", confirmText: "Elle touche toute la base, ou le serveur lui-même.",
  commit: "Exécuter la transaction", rollback: "Abandonner la transaction",
  statement: "Commande exécutée", noResult: "Le résultat de la commande s'affichera ici.",
  unknownHint: "La connexion s'est perdue après l'envoi : la commande a pu s'exécuter. Vérifiez avant de la refaire.",
  refused: {
    ...fr.refused,
    busy: "Une autre commande est en cours sur cette connexion.", statement_too_long: "Cette commande est trop longue pour être enregistrée.",
    invalid_statement: "Cette commande ne peut pas être lue : une seule par envoi, et chaque guillemet refermé.", session_statement_limit: "Cette session a atteint son nombre maximal de commandes. Demandez-en une autre.",
    not_a_read: "Ce compte est en lecture seule : cette commande n'est pas de celles qui ne font que lire.",
    command_refused: "Cette commande n'est pas permise ici : elle attend, s'abonne, ou change la connexion elle-même.", not_sent: "La commande n'est pas partie.",
    connection_lost: "La connexion est fermée : la commande n'est pas partie.",
  } as Record<string, string>,
  keys: "Clés", prefix: "Préfixe", search: "Chercher", noKey: "Aucune clé.", moreKeys: "Continuer la recherche", keysShown: (n: number) => `${n.toLocaleString("fr-FR")} clé${n > 1 ? "s" : ""}`, keysUnfinished: "Toutes les clés n'ont pas été parcourues.",
  paused: "Les clés ne se lisent pas pendant une transaction : terminez-la d'abord.",
  key: "Clé", chooseKey: "Choisissez une clé dans la liste.", kind: "Type",
  kinds: { string: "Chaîne", hash: "Table de hachage", list: "Liste", set: "Ensemble", zset: "Ensemble trié", stream: "Flux" } as Record<string, string>,
  gone: "Cette clé n'existe plus.", unknownKind: (kind: string) => `L'explorateur ne montre pas ce type (${kind}). Utilisez la ligne de commande.`,
  noExpiry: "Sans expiration", expiry: (s: number) => `Expire dans ${s.toLocaleString("fr-FR")} s`, entries: "Contenu de la clé", firstPage: "Depuis le début", nextPage: "Suite", emptyPage: "Rien dans cette partie : la suite peut en contenir.",
  setExpiry: "Fixer une expiration", seconds: "Durée en secondes", persist: "Retirer l'expiration", removeKey: "Supprimer la clé", removeEntry: "Retirer cet élément",
  willRun: "Commande qui sera exécutée", runThis: "Exécuter cette commande", notChanged: "Une valeur tronquée ou binaire ne se modifie pas ici.",
};

// What SQL Server does its own way: it has no read-only transaction, and runs batches.
const sqlserverFr = {
  modeHint: { read_only: "Les droits de ce compte ont été contrôlés à l'ouverture : il ne peut que lire. Ce qu'un lot laisse ouvert est annulé.", read_write: fr.modeHint.read_write },
  runHint: "Ctrl+Entrée ou ⌘+Entrée exécute le lot où se trouve le curseur, ou la sélection. Une ligne GO sépare deux lots. Seul le premier résultat d'un lot est montré. Ce qu'un lot a fait avant une erreur ou un arrêt est gardé, sauf dans une transaction.",
  truncated: "Résultat incomplet : le lot a rendu plus que ce qui est montré.",
};

// What the workbench of MongoDB says its own way, and what it alone says.
const mongoFr = {
  modeHint: { read_only: "Seules des commandes de lecture sont envoyées, sans JavaScript.", read_write: fr.modeHint.read_write },
  recorded: "Chaque commande est enregistrée, y compris celles de l'explorateur. Les résultats ne le sont pas. Quitter cette page ferme les connexions.",
  editor: "Commande", runHint: "Ctrl+Entrée ou ⌘+Entrée exécute. Tout s'écrit en JSON étendu, par exemple {\"_id\": {\"$oid\": \"…\"}} : ce n'est ni du JavaScript, ni mongosh.",
  nothing: "Écrivez une commande avant de l'exécuter.", tooLong: "Cette commande dépasse 256 Kio.", confirmTitle: "Exécuter cette commande ?", confirmText: "Elle retire ou modifie une collection entière, ou touche le serveur lui-même.",
  statement: "Commande exécutée", noResult: "Le résultat s'affichera ici.",
  unknownHint: "La connexion s'est perdue après l'envoi : la commande a pu s'exécuter, en tout ou en partie. Vérifiez avant de la refaire.",
  rows: (n: number) => `${n.toLocaleString("fr-FR")} document${n > 1 ? "s" : ""}`, grid: "Documents du résultat", cell: (_: string, row: number) => `Document ${row}`, cellTitle: "Document", cellCut: "Ce document est plus long : seul son début est montré. Il ne se modifie pas ici.", cellLossy: "Ce document contient des octets qui ne sont pas du texte, montrés par « � ». Il ne se modifie pas ici.",
  refused: {
    ...fr.refused,
    busy: "Une autre commande est en cours sur cette connexion.", statement_too_long: "Cette commande est trop longue pour être enregistrée.",
    invalid_statement: "Cette commande ne peut pas être lue : un seul document en JSON étendu, dont aucun champ n'est écrit deux fois.", session_statement_limit: "Cette session a atteint son nombre maximal de commandes. Demandez-en une autre.",
    not_a_read: "Ce compte est en lecture seule : cette commande écrit, exécute du JavaScript, ou n'est pas de celles qui ne font que lire.",
    command_refused: "Cette commande n'est pas permise ici : elle nomme une autre base, ou change la connexion, une session ou une transaction.", not_sent: "La commande n'est pas partie.",
    connection_lost: "La connexion est fermée : la commande n'est pas partie.",
  } as Record<string, string>,
  collections: "Collections", noCollection: "Aucune collection visible pour ce compte.", someCollections: "Toutes les collections ne sont pas montrées.", collection: "Collection", chooseCollection: "Choisissez une collection dans la liste.",
  ways: "Ce que vous écrivez", way: { find: "Recherche", aggregate: "Agrégation", command: "Commande" },
  filter: "Filtre", projection: "Projection", sort: "Tri", limitTo: "Nombre au plus", skip: "Nombre à passer", pipeline: "Étapes",
  wrong: { collection: "Nommez une collection.", filter: "Le filtre n'est pas un objet JSON.", projection: "La projection n'est pas un objet JSON.", sort: "Le tri n'est pas un objet JSON.", limit: "Le nombre de documents est un entier.", skip: "Le nombre à passer est un entier.", pipeline: "Les étapes ne sont pas une liste JSON." },
  type: (type: string) => (type === "view" ? "vue" : type), insert: "Ajouter un document", document: "Document", remove: "Supprimer", notReplaced: "Pour modifier un document, montrez-le par une recherche sans projection.",
  willRun: "Commande qui sera exécutée", runThis: "Exécuter cette commande",
};

export type MongoText = WorkbenchText & typeof mongoFr;

export type RedisText = WorkbenchText & typeof redisFr;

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
  cell: (column, row) => `${column}, row ${row}`, cellTitle: "Value", cellCut: "This value is longer: only its beginning is shown.", cellQuoted: "This value is not text: it is written as the argument of a command.", scanNext: (cursor) => `The scan goes on at cursor ${cursor}.`, close: "Close",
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
    target_unreachable: "The database cannot be reached.", site_unreachable: "The site of the database does not answer. Try again later, or tell an administrator.", target_refused: "This installation does not allow the address of this database.",
    account_too_powerful: "This account is read only, but has too many rights on the database: the connection is refused. Tell an administrator.", target_error: "The database refused the connection.",
    session_account_failed: "The account of this session could not be created on the database. Try again; if it lasts, tell an administrator.", session_accounts_pending: "Too many accounts of past sessions are still to be removed from this database: no connection is opened. Tell an administrator.",
    session_accounts_limit: "This session has opened too many connections to the database. Ask for another one.",
    unsupported: "This browser is not supported.", ticket_invalid: "The authorisation lapsed before the connection.", rate_limited: "Too many connections in a short time. Wait a minute.", proxy_unavailable: "The database proxy does not answer.",
    connect_failed: "The connection was refused.", unreadable: "An unreadable message arrived: the connection is closed.", connection_lost: "The connection was lost.",
  },
};

const redisEn: typeof redisFr = {
  modeHint: { read_only: "Only commands that read are sent.", read_write: "This account can change the database, within its rights on it." },
  recorded: en.recorded,
  editor: "Command", runHint: "Enter runs the command. The up and down arrows bring back the previous ones. A text with spaces goes in quotes.",
  undone: "The transaction left idle was discarded. Nothing of it was run.",
  nothing: "Write a command before running it.", confirmTitle: "Run this command?", confirmText: "It touches the whole database, or the server itself.",
  commit: "Run the transaction", rollback: "Discard the transaction",
  statement: "Command run", noResult: "The result of the command will show here.",
  unknownHint: "The connection was lost after sending: the command may have run. Check before running it again.",
  refused: {
    ...en.refused,
    busy: "Another command is running on this connection.", statement_too_long: "This command is too long to be recorded.",
    invalid_statement: "This command cannot be read: one at a time, and every quote closed.", session_statement_limit: "This session has reached its number of commands. Ask for another one.",
    not_a_read: "This account is read only: this command is not one of those that only read.",
    command_refused: "This command is not allowed here: it waits, subscribes, or changes the connection itself.", not_sent: "The command was not sent.",
    connection_lost: "The connection is closed: the command was not sent.",
  },
  keys: "Keys", prefix: "Prefix", search: "Search", noKey: "No key.", moreKeys: "Go on searching", keysShown: (n) => `${n.toLocaleString("en-GB")} key${n === 1 ? "" : "s"}`, keysUnfinished: "Not every key was looked at.",
  paused: "Keys are not read during a transaction: end it first.",
  key: "Key", chooseKey: "Choose a key in the list.", kind: "Type",
  kinds: { string: "String", hash: "Hash", list: "List", set: "Set", zset: "Sorted set", stream: "Stream" },
  gone: "This key no longer exists.", unknownKind: (kind) => `The explorer does not show this type (${kind}). Use the command line.`,
  noExpiry: "Never expires", expiry: (s) => `Expires in ${s.toLocaleString("en-GB")} s`, entries: "Content of the key", firstPage: "From the start", nextPage: "Next", emptyPage: "Nothing in this part: the next one may hold some.",
  setExpiry: "Set an expiry", seconds: "Time in seconds", persist: "Remove the expiry", removeKey: "Delete the key", removeEntry: "Remove this entry",
  willRun: "Command that will run", runThis: "Run this command", notChanged: "A value that is cut or binary is not changed here.",
};

const sqlserverEn: typeof sqlserverFr = {
  modeHint: { read_only: "The rights of this account were checked on opening: it can only read. What a batch leaves open is rolled back.", read_write: en.modeHint.read_write },
  runHint: "Ctrl+Enter or ⌘+Enter runs the batch at the cursor, or the selection. A line that says GO parts two batches. Only the first result of a batch is shown. What a batch did before an error or a stop is kept, unless in a transaction.",
  truncated: "Incomplete result: the batch gave more than what is shown.",
};

const mongoEn: typeof mongoFr = {
  modeHint: { read_only: "Only commands that read are sent, without JavaScript.", read_write: en.modeHint.read_write },
  recorded: "Every command is recorded, the explorer's included. Results are not. Leaving this page closes the connections.",
  editor: "Command", runHint: "Ctrl+Enter or ⌘+Enter runs it. Everything is written in Extended JSON, such as {\"_id\": {\"$oid\": \"…\"}}: neither JavaScript nor mongosh.",
  nothing: "Write a command before running it.", tooLong: "This command is over 256 KiB.", confirmTitle: "Run this command?", confirmText: "It removes or changes a whole collection, or touches the server itself.",
  statement: "Command run", noResult: "The result will show here.",
  unknownHint: "The connection was lost after sending: the command may have run, in whole or in part. Check before running it again.",
  rows: (n) => `${n.toLocaleString("en-GB")} document${n === 1 ? "" : "s"}`, grid: "Documents of the result", cell: (_, row) => `Document ${row}`, cellTitle: "Document", cellCut: "This document is longer: only its beginning is shown. It is not changed here.", cellLossy: "This document holds bytes that are not text, shown as “�”. It is not changed here.",
  refused: {
    ...en.refused,
    busy: "Another command is running on this connection.", statement_too_long: "This command is too long to be recorded.",
    invalid_statement: "This command cannot be read: one document of Extended JSON, with no field written twice.", session_statement_limit: "This session has reached its number of commands. Ask for another one.",
    not_a_read: "This account is read only: this command writes, runs JavaScript, or is not one of those that only read.",
    command_refused: "This command is not allowed here: it names another database, or changes the connection, a session or a transaction.", not_sent: "The command was not sent.",
    connection_lost: "The connection is closed: the command was not sent.",
  },
  collections: "Collections", noCollection: "No collection this account can see.", someCollections: "Not every collection is shown.", collection: "Collection", chooseCollection: "Choose a collection in the list.",
  ways: "What you write", way: { find: "Search", aggregate: "Aggregation", command: "Command" },
  filter: "Filter", projection: "Projection", sort: "Sort", limitTo: "At most", skip: "Skip", pipeline: "Stages",
  wrong: { collection: "Name a collection.", filter: "The filter is not a JSON object.", projection: "The projection is not a JSON object.", sort: "The sort is not a JSON object.", limit: "The number of documents is a whole number.", skip: "The number to skip is a whole number.", pipeline: "The stages are not a JSON list." },
  type: (type) => type, insert: "Add a document", document: "Document", remove: "Delete", notReplaced: "To change a document, show it by a search without a projection.",
  willRun: "Command that will run", runThis: "Run this command",
};

export const sqlserverText = (language: WorkbenchLanguage): WorkbenchText => (language === "en" ? { ...en, ...sqlserverEn } : { ...fr, ...sqlserverFr });
export const mongoText = (language: WorkbenchLanguage): MongoText => (language === "en" ? { ...en, ...mongoEn } : { ...fr, ...mongoFr });
export const redisText = (language: WorkbenchLanguage): RedisText => (language === "en" ? { ...en, ...redisEn } : { ...fr, ...redisFr });
export const workbenchText = (language: WorkbenchLanguage): WorkbenchText => (language === "en" ? en : fr);
export const endText = (text: WorkbenchText, code: string | null): string => text.end[code ?? ""] ?? text.end.closed;

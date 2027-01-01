# Interfaces inter-services (gRPC/Protobuf)

Contrats internes du périmètre MVP, entre Session Broker, Proxy protocolaire, Vault, Session Recorder, Audit Service et Authorization Service. Les messages sont ceux de `proto/` ; le transport est HTTP/JSON sous mTLS, avec les noms de ces messages (ADR-0050 : une décision, plus un écart) ; chaque divergence d'une route avec son message est décrite section par section ci-dessous, et déclarée avec sa raison dans `test/integration/contract_test.go`, qui échoue sur toute autre.

## 1. Conventions

| Aspect | Convention |
|---|---|
| Nommage des packages | `openbastion.<domaine>.v1` — un dossier `proto/<domaine>/v1/` par contrat (arborescence, `docs/development/repository-structure.md` §2) |
| Identité de l'appelant | Jamais un champ de message : dérivée du certificat mTLS et propagée via `RequestContext.calling_service_id` reconstruit côté serveur. **Implémenté (ADR-0010)** : l'identité est l'unique SAN URI `spiffe://<domaine>/<service>` ; chaque service porte une table `{méthode, chemin, appelants}` avec refus par défaut — les tables sont le contrat de qui peut appeler quoi, au même titre que les `.proto` le sont de la forme des messages. Les champs de corps qui prétendaient nommer l'appelant (`calling_proxy_id`) sont devenus facultatifs et doivent concorder avec le certificat |
| Valeur zéro des enums | Toujours `..._UNSPECIFIED = 0`, pour distinguer un champ non renseigné d'une valeur métier |
| Évolution de contrat | Ajout de champs/RPC uniquement sur v1 ; toute rupture (renumérotation, suppression, changement de type) impose un nouveau package `v2`, les deux coexistant pendant la migration |
| Suppression de champ | Le numéro est réservé (`reserved`), jamais réutilisé |
| Détection de rupture | `buf breaking` exécuté en CI sur `proto/` avant tout merge |

## 2. Types communs

```protobuf
// proto/common/v1/common.proto
syntax = "proto3";
package openbastion.common.v1;

option go_package = "github.com/openbastion/openbastion/proto/common/v1;commonv1";

// Reconstruit côté serveur à partir du JWT vérifié en périphérie et du
// certificat mTLS de l'appelant — jamais un secret de session ici.
message RequestContext {
  string trace_id = 1;
  string actor_user_id = 2;       // vide pour un appel système (Scheduler, ...)
  repeated string actor_roles = 3;
  string calling_service_id = 4;  // identité mTLS du service appelant — le nom de service du SAN URI, jamais une valeur du message
}
```

## 3. Session Broker ↔ API Gateway — `SessionOrchestration`

```protobuf
// proto/access/v1/session_orchestration.proto
syntax = "proto3";
package openbastion.access.v1;

import "common/v1/common.proto";
import "google/protobuf/timestamp.proto";

option go_package = "github.com/openbastion/openbastion/proto/access/v1;accessv1";

service SessionOrchestration {
  rpc CreateSession(CreateSessionRequest) returns (Session);
  rpc GetSession(GetSessionRequest) returns (Session);
  rpc TerminateSession(TerminateSessionRequest) returns (Session);
  // Double validation du break-glass (ADR-0011). L'identité de celui qui décide est
  // celle de context (vérifiée par le Gateway), jamais un champ du message. Approuver
  // exige une autre personne que le demandeur et une politique RBAC sur
  // breakglass-approve:account:{privileged_account_id} ; rejeter exige la même autorité.
  rpc ApproveBreakGlass(DecideBreakGlassRequest) returns (Session);
  rpc RejectBreakGlass(DecideBreakGlassRequest) returns (Session);
  // Découverte des demandes break-glass en attente (ADR-0012) : celles que l'appelant
  // pourrait approuver MAINTENANT (pas de lui, politique breakglass-approve:account:{id}
  // sur le compte, dérogation active, durée dans la limite du jour). Aucune autorité :
  // liste vide, jamais une erreur (la réponse ne dit pas si des demandes existent). Une
  // dépendance muette : erreur UNAVAILABLE, jamais une liste partielle.
  rpc ListPendingApprovals(ListPendingApprovalsRequest) returns (ListPendingApprovalsResponse);
}

enum SessionStatus {
  SESSION_STATUS_UNSPECIFIED = 0;
  SESSION_STATUS_PENDING_APPROVAL = 1;
  SESSION_STATUS_ACTIVE = 2;
  SESSION_STATUS_EXPIRED = 3;
  SESSION_STATUS_TERMINATED = 4;
  SESSION_STATUS_DENIED = 5;
}

enum Protocol {
  PROTOCOL_UNSPECIFIED = 0;
  PROTOCOL_SSH = 1;
  // PROTOCOL_RDP, PROTOCOL_VNC, PROTOCOL_DATABASE, ... ajoutés en v0.0.1
  // sans renumérotation des valeurs existantes.
}

message CreateSessionRequest {
  openbastion.common.v1.RequestContext context = 1;
  string privileged_account_id = 2;
  Protocol protocol = 3;
  string justification = 4;
  // Session ordinaire : 1..480, 60 si absente ; hors bornes, INVALID_ARGUMENT (400).
  int32 duration_minutes = 5;
  // Dérogation d'urgence à l'enregistrement (ADR-0009). Exige une justification
  // d'au moins 10 caractères, une durée bornée par la plateforme et une politique
  // RBAC sur breakglass:account:{privileged_account_id}. Refusée par défaut.
  bool break_glass = 6;
}

message Session {
  string id = 1;
  SessionStatus status = 2;
  Protocol protocol = 3;
  string requested_by = 4;
  string privileged_account_id = 5;
  google.protobuf.Timestamp created_at = 6;
  google.protobuf.Timestamp expires_at = 7;
  bool break_glass = 8;  // autorisée à s'exécuter sans recorder — pas « l'a fait » (audit : session.breakglass)
  // Qui a approuvé ou rejeté une demande break-glass, et quand (ADR-0011) ; vide sinon.
  // Tant que le statut est PENDING_APPROVAL, expires_at est l'échéance de la décision ;
  // à l'approbation il devient décision + durée demandée.
  string decided_by = 9;
  google.protobuf.Timestamp decided_at = 10;
  bool approval_required = 11;  // la demande attend l'approbation d'une autre personne (ADR-0067)
  string ticket = 12;           // référence de la demande, absente si aucun ticket accepté
  // La personne pour qui un administrateur a ouvert la session (ADR-0207) ; vide sinon. Elle
  // seule s'y connecte ; requested_by reste l'administrateur.
  string on_behalf_of = 13;
}

message DecideBreakGlassRequest {
  openbastion.common.v1.RequestContext context = 1;
  string session_id = 2;
}

message ListPendingApprovalsRequest {
  openbastion.common.v1.RequestContext context = 1;  // l'identité et les rôles de l'appelant : ceux du jeton, jamais un champ
  int32 page = 2;       // < 1 → 1
  int32 page_size = 3;  // < 1 → 20 ; > 100 → 100 (comme les listes de docs/api/rest/openapi.yaml)
}

message ListPendingApprovalsResponse {
  repeated Session items = 1;  // les plus proches de leur échéance d'abord
  int32 page = 2;              // la page SERVIE (après bornage)
  int32 page_size = 3;
  int32 total_items = 4;       // de la liste déjà filtrée
  // Vrai si le Broker a dû couper sa lecture à 100 demandes en attente : il y en avait d'autres.
  bool truncated = 5;
}

message GetSessionRequest {
  openbastion.common.v1.RequestContext context = 1;
  string session_id = 2;
}

message TerminateSessionRequest {
  openbastion.common.v1.RequestContext context = 1;
  string session_id = 2;
  string reason = 3;
}
```

**Durée d'une session ordinaire.** Le Broker tient les bornes du contrat REST : 60 minutes si la durée est absente, refus `400` hors de 1 à 480. Le refus vient après le contrôle d'accès ; il est enregistré comme session `denied` et audité (`session.create`, échec), sans conserver la durée demandée. Une demande en attente enregistrée auparavant hors de ces bornes ne peut plus être approuvée (`403`), seulement rejetée. Le break-glass garde sa propre limite (`BREAKGLASS_MAX_MINUTES`).

**Double validation du break-glass (ADR-0011).** Sous la configuration par défaut (`BREAKGLASS_APPROVAL=required`), `CreateSession(break_glass=true)` qui passe les verrous d'ADR-0009 renvoie une session au statut `PENDING_APPROVAL` : pas de `session.create`, pas de scope, pas de ticket. `ApproveBreakGlass` la rend `ACTIVE` (la durée demandée court à partir de l'approbation) ; `RejectBreakGlass` la rend `DENIED`. Mise en œuvre HTTP/JSON dans le sandbox : `POST /sessions/{id}/approve|reject`, corps `{decidedBy, actorRoles}` **construit par le Gateway** à partir du jeton vérifié (le corps du client est écarté) ; réponses `200`, `403` (soi-même, politique `breakglass-approve:account:{id}` absente, dérogation coupée ou hors limite), `404`, `409` (déjà décidée, périmée, pas une demande break-glass), `503` (une dépendance ne répond pas : la décision n'est pas prise). La décision est auditée **avant** d'agir (`session.breakglass_approved` / `session.breakglass_rejected`) et passe par une comparaison-échange atomique : une seule décision par demande.

**Découverte des demandes en attente et notification (ADR-0012).** `ListPendingApprovals` est ce que l'approbateur appelle pour voir ce qu'il peut décider ; mise en œuvre HTTP/JSON dans le sandbox : `GET /sessions?status=pending_approval&page=&pageSize=` (`docs/api/rest/openapi.yaml`), où le Gateway ne relaie que `status`, `page` et `pageSize` et pose `callerId` et `actorRoles` (rôles séparés par des virgules) d'après le jeton vérifié. Réponses : `200` (liste, vide pour qui n'a aucune autorité), `400` (autre statut que `pending_approval`), `403` (appelant non identifié), `503` (une dépendance ne répond pas : jamais de liste partielle). Le Broker interroge l'Authorization Service une fois par compte distinct. Côté sortie, le Broker déclare un port `ApprovalNotifier` — sans valeur de retour, appelé après coup (demande enregistrée ; décision gagnée) — dont l'adaptateur est un webhook `POST` JSON (`BREAKGLASS_NOTIFY_URL`, hors maillage mTLS) portant `event` (`breakglass.requested|approved|rejected`), `sessionId`, `accountId`, `requestedBy`, `decidedBy`, `durationMinutes`, `expiresAt`, `at` et `text` ; ni justification ni rien de la cible. Ce n'est pas un contrat gRPC : le Notification Service de la v0.0.1 remplacera l'adaptateur sans toucher le Broker.

**Plafond de demandes en attente et signature du webhook (ADR-0013).** Le port `SessionRepository` gagne deux méthodes : `CountPending(requestedBy, now)` (demandes en attente, non échues, de ce demandeur) et `SaveIfUnderPendingLimit(session, limit, now)` — compter et enregistrer **en une opération atomique** (verrou de la base : `pg_advisory_xact_lock` par demandeur en PostgreSQL ; un seul verrou en mémoire), de sorte que plusieurs réplicas du Broker ne dépassent jamais le plafond. Le Broker compte d'abord (après l'Authorization Service : seul qui peut demander apprend quelque chose), puis enregistre atomiquement ; la demande qui perd la course est enregistrée `denied` et son second événement d'audit `session.breakglass_requested` dit `success=false` (le dernier décide). Sur le HTTP/JSON du sandbox : `POST /sessions` répond `429` (plafond atteint, le corps le dit) ou `503` (décompte impossible — refus par défaut, cause dans le journal seulement). Le webhook, lui, porte deux en-têtes quand `BREAKGLASS_NOTIFY_SECRET` est fixé : `X-OpenBastion-Timestamp` (secondes Unix, à l'envoi) et `X-OpenBastion-Signature: v1=<hex HMAC-SHA256(secret, timestamp "." corps exact)>`. Origine, intégrité, fraîcheur ; ni confidentialité ni anti-rejeu dans la tolérance du récepteur.

**Connexion réservée au demandeur (ADR-0011).** `POST /sessions/{id}/connect` (HTTP, `docs/api/rest/openapi.yaml` — hors de ce proto) porte désormais `{callerId}`, posé par le Gateway ; le Broker refuse (`403`) tout autre que `requested_by`, approbateur compris. Le Broker ne transmet la dérogation au proxy (`break_glass` de `EstablishSession`) que si la session a été approuvée, quand l'approbation est requise.

**Demandeur et détenteur (ADR-0207).** Quand `on_behalf_of` est renseigné, `requested_by` est l'administrateur qui a ouvert la session et `on_behalf_of` la personne qui la détient. Partout où ce document dit « le demandeur » pour se connecter, obtenir un ticket ou un écran, saisir un secret, être observé ou pris en main, voir ses droits réévalués ou lister « ses » sessions, il s'agit alors du **détenteur seul**. Les deux peuvent la lire et la terminer ; aucun des deux ne la décide ni ne la revoit. Le plafond d'ADR-0013 reste celui de l'administrateur.

**Ouvrir une session pour un tiers (ADR-0207).** `POST /sessions/on-behalf`, appelable par `api-gateway` seul, corps `{targetAccountId, protocol, onBehalfOf, justification, ticket, durationMinutes, requestedBy, actorRoles}` (64 Kio au plus, champ inconnu refusé). La Gateway pose les deux derniers d'après le jeton et refuse un corps client qui les porte. HTTP/JSON seulement, pas de RPC.
- Ordre : forme (`400`) ; `session:create-on-behalf` sur `session-on-behalf:account:{id}` pour l'appelant (`403`) ; bénéficiaire connu, actif et titulaire de `session:create` sur le compte (`403`, même réponse pour les trois causes) ; compte (`404`, `409`) ; approbateur, si le compte en exige un (`409`) ; `session.admin_launch_started` (`503` s'il ne peut pas être écrit) ; création.
- Les refus portent `{code, message}`. À partir du droit de l'appelant, chacun est aussi un événement d'audit, dont `reason_code` dit la cause. Aucun n'écrit de ligne : elle apparaîtrait dans « Mes sessions » du bénéficiaire.
- `POST /sessions` refuse `onBehalfOf` (`400`), quelle que soit sa casse et même nul.
- Le webhook d'ADR-0012 porte en plus `onBehalfOf` pour ces sessions.

**Lecture d'une session : son demandeur, son décideur ou une politique de lecture (ADR-0019).** `GetSession` est implémenté en HTTP/JSON par `GET /sessions/{id}?callerId=&actorRoles=`, où `callerId` et `actorRoles` (rôles séparés par des virgules, **encodés**) sont **construits par le Gateway** à partir du jeton vérifié : la requête et le corps du client sont écartés, et la route n'est appelable que par le Gateway (ADR-0010 ; le Vault, le proxy, l'enregistreur et l'outil d'exploitation sont refusés à la porte). Le Broker sert le demandeur de la session et la personne qui l'a décidée (`DecidedBy`) sans consulter personne, et tout autre appelant seulement s'il détient une politique sur la ressource `session-read:account:{accountId}` (action `session:read`, refusée par défaut, préfixe distinct de `vault:`, `breakglass:`, `breakglass-approve:` et `session-terminate:`). Ordre : l'appelant vide (`403`), la session (`404`), l'appelant (`403`, quel que soit l'état), l'Authorization Service (`503`, échec fermé, pour un tiers seulement), l'audit (`503`, pour un tiers seulement, ADR-0021) ; une erreur du store qui n'est pas « introuvable » est un `503`, jamais un `404`. Le refus ne dit rien de la session (pas même la raison de l'Authorization Service, qui nomme le compte). **Une lecture servie à un titulaire de politique est enregistrée *avant* d'être servie (ADR-0021)** : événement `session.read`, `success=true`, ressource `session`, sous le nom de l'appelant que le Gateway a nommé, sans budget ; si l'événement ne peut pas être écrit la lecture n'est pas servie (`503`, la cause dans le journal du Broker) — c'est « enregistrer ou refuser » appliqué à ce qui divulgue. **Une lecture servie au demandeur ou au décideur n'écrit rien** et ne dépend pas de l'audit, et toute lecture reste hors du budget d'actions (ADR-0016) ; **un refus est audité, dans la limite d'un budget par identité (ADR-0020)** : événement `session.read`, `success=false`, ressource `session`, sous le nom de l'appelant que le Gateway a nommé (jamais le demandeur, jamais une valeur de la requête du client), au plus une rafale `SESSION_READ_AUDIT_BURST` (10) puis `SESSION_READ_AUDIT_RATE_PER_MINUTE` (6) par minute, par processus ; le refus est identique que l'événement soit écrit ou non, et une panne de l'audit n'en change pas la réponse (elle est dans le journal du Broker). Aucun changement de schéma ni de proto : `GetSessionRequest` portait déjà `RequestContext`. Réponses : `200`, `401`, `403`, `404`, `503`.

**Les sessions de leur demandeur (ADR-0161 § 2).** `GET /sessions/mine?callerId=&limit=&status=&cursor=`, appelable par le seul Gateway.
- `callerId` est l'utilisateur du jeton vérifié, posé par le Gateway. Le client donne `limit` (1 à 100, 50 par défaut), `status` (statut effectif) et `before`, relayé en `cursor`. Tout autre paramètre, ou un paramètre répété, donne `400`.
- Le Broker relit les sessions de ce demandeur, les plus récentes d'abord, par la même requête que la recherche (index `sessions_requester_created_idx`, migration 009). Il vérifie que chaque ligne a bien ce demandeur et qu'elle est attestée (ADR-0116 § 8).
- Une ligne non attestée, ou qui échoue sa vérification, rend la page indisponible (`503`), sans dire quelle session.
- Pas de politique ni d'écriture d'audit : ce sont les lectures que `GetSession` sert déjà au demandeur.
- Le Gateway ne relaie une page que si chaque session a pour demandeur l'utilisateur du jeton.

**Fin de session : son demandeur ou une autorité déclarée (ADR-0017).** `TerminateSession` est implémenté en HTTP/JSON par `DELETE /sessions/{id}` avec un corps `{callerId, actorRoles}` **construit par le Gateway** à partir du jeton vérifié (le corps du client est écarté ; sans `callerId`, `403`). Le Broker accepte le demandeur de la session sans consulter personne, et tout autre appelant seulement s'il détient une politique sur la ressource `session-terminate:account:{accountId}` (refusé par défaut, préfixe distinct de `vault:`, `breakglass:` et `breakglass-approve:`). Ordre : la session (`404`), l'appelant (`403`, quel que soit l'état), l'état (`409`) ; Authorization injoignable : `503`, rien n'est terminé. Le refus est audité (`session.terminate`, échec) sous le nom **de l'appelant** ; le succès l'est, après l'action, sous le nom de celui qui a terminé. Le passage à `terminated` est une comparaison-échange (`SaveIfStatus`, depuis `active`) : de deux personnes simultanées, une réussit. Aucun changement de schéma ni de proto : `TerminateSessionRequest` portait déjà `RequestContext`. Réponses : `200`, `403`, `404`, `409`, `429` (budget d'actions, ADR-0016), `503`. **Terminer coupe (ADR-0018, voir §4) :** le Broker appelle la révocation du proxy **avant** de changer son enregistrement ; si le proxy ne confirme pas, rien n'est terminé (`503`).

**Terminaison groupée (ADR-0224).** `POST /sessions/terminate`, appelable par `api-gateway` seul, corps `{sessionIds, reason, callerId, actorRoles}` construit par la Gateway à partir du jeton (64 Kio au plus, champ inconnu refusé). Réponse `{batchId, results: [{sessionId, outcome}]}`, dans l'ordre reçu ; `outcome` vaut `terminated`, `forbidden`, `not_found`, `not_active` ou `unavailable`. Chaque session suit `TerminateSession` ; 8 à la fois, 15 s par révocation, 60 s pour le lot. Lot hors bornes : `400` ; sans `callerId` : `403`. La cause d'un `unavailable` est dans le journal du Broker, pas dans la réponse. Pas de message proto : la route n'existe qu'en HTTP/JSON.

## 4. Session Broker → Proxy — `ProxyControl`

Implémenté identiquement par les 9 proxies protocolaires. Ne transporte **jamais** de secret — seulement les métadonnées nécessaires à l'établissement de connexion (ADR-0003).

```protobuf
// proto/proxy/v1/proxy_control.proto
syntax = "proto3";
package openbastion.proxy.v1;

import "common/v1/common.proto";
import "google/protobuf/timestamp.proto";

option go_package = "github.com/openbastion/openbastion/proto/proxy/v1;proxyv1";

service ProxyControl {
  // Refuse d'établir la session (UNAVAILABLE, « recording unavailable ») si le
  // Command Recorder n'est pas prêt : une session qui ne peut pas être
  // enregistrée n'a pas lieu (ADR-0008). Le scope Vault n'est alors pas
  // consommé — l'appel peut être renouvelé tel quel.
  rpc EstablishSession(EstablishSessionRequest) returns (EstablishSessionResponse);
  rpc TerminateSession(TerminateSessionRequest) returns (TerminateSessionResponse);
  rpc StreamHealth(HealthRequest) returns (stream HealthStatus);
}

message EstablishSessionRequest {
  openbastion.common.v1.RequestContext context = 1;
  string session_id = 2;
  string target_host = 3;
  string vault_scope_token = 4;    // jeton d'autorisation émis par le Broker — pas un secret
  google.protobuf.Timestamp expires_at = 5;
  string target_user = 6;          // nom du compte sur la cible — voir docs/architecture/data-architecture.md §3, privileged_accounts.username
  // Autorisation du Broker de déroger à l'enregistrement (ADR-0009). Une demande,
  // pas un ordre : le proxy ne l'honore que s'il a lui-même été configuré pour
  // (BREAKGLASS_ENABLED) ET que le recorder n'est pas prêt ; sinon il refuse
  // comme d'habitude. La dérogation est auditée (session.breakglass) avant que
  // le credential ne soit récupéré.
  bool break_glass = 7;
  // Famille du protocole cible (ssh, vnc, rdp, postgresql, mysql, redis, mongodb, sqlserver, kubernetes). Les proxies refusent les moteurs non implémentés.
  string protocol = 8;
  // Sens du presse-papiers accordés par le Broker à la création (ADR-0096 §1), chacun son
  // droit ; faux = refusé. RDP seulement : rdp-vnc-proxy refuse un droit pour un autre protocole.
  bool clipboard_to_target = 9;
  bool clipboard_from_target = 10;
  // Écran d'une session RDP (ADR-0132), résolu par le Broker contre le profil du compte :
  // canal (graphics, bitmap) et profondeur de couleur (16, 32). Vides : le défaut du proxy.
  // RDP seulement.
  string screen_channel = 11;
  int32 color_depth = 12;
  // Droits directionnels de l'explorateur SFTP navigateur (ADR-0202), résolus
  // par le Broker depuis la politique du compte. Faux par défaut ; consommés
  // uniquement par SSH Proxy, jamais interprétés comme une autorisation globale.
  bool browser_sftp_upload_enabled = 13;
  bool browser_sftp_download_enabled = 14;
  // Actor/account identities and the tunnel grant are injected by Session Broker over mTLS.
  string actor_id = 15;
  string account_id = 16;
  bool ssh_tunnel_allowed = 17;
  SSHTunnelPolicy ssh_tunnel_policy = 18;
  // SSH et Kubernetes (ADR-0228, ADR-0238) : politique de commande du compte, figée pour cette connexion. Absente : aucune.
  CommandPolicy command_policy = 19;
  // ADR-0250 : site dont les agents atteignent target_host ; vide : le proxy l'atteint lui-même.
  string site = 21;
}

message CommandPolicy {
  repeated CommandRule rules = 1; // 64 au plus ; l'audit nomme une règle par son rang
  string otherwise = 2;           // allow ou deny : commande qu'aucune règle ne nomme
}

message CommandRule {
  string command = 1; // un programme et, si besoin, ses premiers mots
  string outcome = 2; // allow, alert ou deny
}

message SSHTunnelPolicy {
  repeated SSHTunnelDestination destinations = 1;
}

message SSHTunnelDestination {
  string host = 1; // DNS ASCII canonical or IP literal; no wildcard.
  uint32 port = 2; // explicit TCP port, 1..65535.
}

message EstablishSessionResponse {
  string proxy_endpoint = 1;
  string connection_ticket = 2;    // jeton à usage unique, consommé à la connexion du client
  string command_policy_sha256 = 3; // empreinte de la politique que le proxy appliquera (ADR-0228)
}

message TerminateSessionRequest {
  openbastion.common.v1.RequestContext context = 1;
  string session_id = 2;
}

message TerminateSessionResponse {
  bool terminated = 1;
}

message HealthRequest {
  string proxy_instance_id = 1;
}

message HealthStatus {
  int32 active_sessions = 1;
  google.protobuf.Timestamp reported_at = 2;
}
```

**Droits SFTP navigateur (ADR-0202).** `browser_sftp_upload_enabled` et `browser_sftp_download_enabled` sont résolus par le Session Broker depuis la politique persistée du compte ; ils sont faux si la fonctionnalité ou la direction n'est pas explicitement activée. Le Broker les transmet à l'instance SSH Proxy sélectionnée dans `EstablishSessionRequest`. Seul le SSH Proxy les consomme pour ouvrir le canal SFTP navigateur et appliquer les contrôles de direction ; les autres proxies les ignorent. Ils ne contiennent ni chemin, ni nom d'utilisateur cible, ni secret et ne remplacent jamais le ticket à usage unique de session.

**Transfert local SSH (ADR-0204).** `ssh_tunnel_allowed` est un droit lié à la session, vérifié par Authorization sur `ssh-tunnel:account:{id}` / `session:tunnel:open` lors de la création, signé avec les métadonnées de session et transmis par le Broker. `ssh_tunnel_policy` est la liste exacte des destinations `{host, port}` issue du Vault ; elle est vide par défaut et limitée à 32 entrées. `actor_id` et `account_id` sont injectés par le Broker mTLS, jamais par le client SSH. Le proxy n'accepte `direct-tcpip` que si le droit et l'entrée exacte sont présents. Il résout le DNS côté serveur, valide toutes les adresses et se connecte à une IP validée. Il acquitte `session.tunnel_opened` avant `Accept`, refuse si l'audit est indisponible, puis émet `session.tunnel_closed` avec octets et durée. Le contenu du tunnel n'est pas enregistré ni inspecté ; les canaux autres que `session` et `direct-tcpip` ainsi que le forwarding distant restent refusés. Un proxy SOCKS (`-D`) peut ouvrir des canaux `direct-tcpip`, mais chacun reste borné à la même allowlist exacte. Limite de protocole : `ProxyJump` vers un serveur SSH explicitement présent dans l'allowlist est techniquement possible ; le proxy ne peut distinguer ce flux TCP d'un flux applicatif sans inspecter le contenu. La politique de compte et le droit sont figés au moment où le ticket est émis ; les changements s'appliquent aux connexions suivantes, la révocation de session coupe les canaux existants.

**Politique de commande (ADR-0228).** À chaque connexion SSH ou Kubernetes, le Broker lit la politique du compte au Vault (`GET /vault/v1/accounts/{id}`, champ `commandPolicy`, toujours présent). Un champ absent ou invalide refuse la connexion (`503`) : un Vault trop ancien n'est pas pris pour un compte sans politique. Une politique qui refuse ou signale quelque chose est envoyée dans `command_policy` ; le proxy la valide, la fige avec le ticket et rend son empreinte SHA-256 dans `command_policy_sha256`. Le Broker compare ; une empreinte absente ou différente (proxy trop ancien) refuse la connexion. Le proxy répond `400` si la politique est invalide, si le protocole n'est pas le sien ou si l'acteur ou le compte manque, `503` s'il n'a pas de client d'audit. `rdp-vnc-proxy` et `database-proxy` ne reçoivent jamais ce champ.

**Database Proxy (ADR-0237).** `POST /internal/v1/establish-session` et `/internal/v1/revoke-session`, appelables par le seul Session Broker. Il ne reçoit que `session_id`, `actor_id`, `protocol`, `vault_scope_token`, `ttl_seconds` et `native` : tout autre champ est refusé (`400`), dont `break_glass`. `actor_id` ne sert qu'à la limite de connexions par personne. La cible, le compte, la base, le mode et l'épinglage viennent du Vault, par `FetchCredential`. Un moteur que `DATABASE_ENGINES` ne nomme pas répond `409`. Avec `native: true` (ADR-0139), le ticket est celui d'un client natif : la réponse porte `native: true`, `ticket_expires_at` et l'adresse publique du moteur ; sans écouteur pour lui, `409` `native database clients disabled`. Le Broker refuse une réponse sans `native: true` : elle vient d'un proxy trop ancien. Le ticket d'un client natif n'ouvre pas l'atelier, ni l'inverse.

**Kubernetes Proxy (ADR-0238).** Mêmes routes et mêmes refus que le Database Proxy, pour le seul protocole `kubernetes`. Il ne prend pas `native`, et reçoit en plus `account_id` et `command_policy`, qu'il applique et confirme comme le SSH Proxy. Le cluster, son autorité, le pod, le conteneur et le shell viennent du Vault, par `FetchCredential` (`kubernetes`). Sans `KUBERNETES_ENABLED=true`, chaque `establish-session` répond `409`.

**Compte d'un site isolé (ADR-0250).** `site` accompagne `establish-session` vers le proxy du protocole, qui le rend dans sa réponse ; sans `AGENT_CONTROL_URL`, il répond `503`. Le Broker refuse la session s'il manque ou diffère : un proxy plus ancien aurait joint la même adresse sur un autre réseau. Le Broker l'envoie aussi au Vault (`authorize-scope`, champ `site`), qui refuse un scope dont le site n'est pas celui du compte ; `FetchCredential` le rend, et le proxy refuse un secret d'un autre site avant de l'envoyer.

**Révocation d'une session (ADR-0018).** `TerminateSession` est implémenté côté proxy SSH par une route HTTP interne, `POST /internal/v1/revoke-session`, **appelable par le seul Session Broker** (ADR-0010 : une règle par route ; Vault, Gateway et outil d'exploitation sont refusés à la porte). Corps : `{"session_id": "...", "ttl_seconds": N}` — `N` est le temps que la session avait encore, plus une marge d'une minute (`RevocationMargin`) : c'est la durée pendant laquelle le proxy se souvient de la révocation (plafonnée à 7 jours). Réponse `200` `{"tickets_revoked": n, "connections_cut": m}` **seulement quand plus aucune connexion de la session ne reste ouverte** ; `503` si une connexion ne s'est pas fermée dans les 5 secondes (ou si le proxy n'a pas de registre), `400` pour un corps invalide (identifiant vide, `ttl_seconds` nul ou négatif), `405` hors `POST`. Idempotente : une session inconnue du proxy est un `200` qui ne coupe rien. Dans cet ordre, le proxy se souvient de la révocation, signale l'arrêt à chaque connexion ouverte (cause `ErrSessionRevoked`), jette les tickets non utilisés (leur jeton de portée Vault avec eux), attend la fin des relais. Dès lors, `establish-session` répond `409` pour cette session, et `Serve` refuse d'enregistrer une connexion pour elle (`proxycore.LiveSessions`, partagé avec le pipeline). Le proxy audite `session.revoked` (succès) pour chaque connexion coupée, puis `session.terminate`. **Limites :** le proxy est en instance unique dans le MVP (tickets, connexions et mémoire des révocations sont en mémoire : avec plusieurs réplicas la révocation en atteindrait un) ; la mémoire est perdue au redémarrage (sans danger : le Broker n'émet plus de ticket pour une session terminée).

**Plusieurs instances (ADR-0046).** Les routes ne changent pas. Le Broker appelle `establish-session` sur **une** instance, choisie d'après l'identifiant de la session, sans repli si elle échoue (`503 proxy stopping` : elle s'arrête et ne prend plus de session, ADR-0241), et rend à l'opérateur le `proxy_endpoint` de celle-ci, qui vient de son `SSH_PUBLIC_ENDPOINT`. Il appelle `revoke-session` sur **toutes**, en parallèle ; la terminaison n'est faite que si toutes répondent `200`.

## 4 bis. API Gateway ↔ SSH Proxy — flux terminal navigateur (ADR-0201)

Ce flux n'est pas un RPC gRPC : il transporte un flux PTY bidirectionnel et utilise WebSocket sur HTTP Upgrade sous mTLS. La Gateway appelle `GET /internal/v1/terminal` sur `SSH_PROXY_URL`, avec l'identité mTLS `api-gateway` ; le SSH Proxy n'autorise que cet appelant sur cette route. Le sous-protocole est `openbastion.ssh-terminal.v1`. L'en-tête `Authorization: Bearer <connection_ticket>` transporte le ticket émis par `EstablishSession`, qui est consommé atomiquement par le même registre que le listener SSH natif. Le ticket ne vient jamais du navigateur et ne figure ni dans l'URL ni dans les trames.

Le Proxy ne répond `ready` qu'après admission d'enregistrement, récupération du credential via Vault, vérification de la clé hôte, authentification SSH cible et ouverture du PTY. Le message `ready` est un texte JSON strict ; ensuite, les deux sens transportent les octets PTY en trames binaires et le contrôle `resize` en texte JSON strict. Les deux services réappliquent les limites décrites dans ADR-0201 et `pkg/terminalstream`. La fermeture, la révocation, l'expiration ou la perte de l'enregistrement annule le flux et ferme la connexion cible. Le chemin natif SSH TCP demeure inchangé.

## 4 ter. API Gateway ↔ Database Proxy — flux de l'atelier (ADR-0237)

WebSocket sur HTTP Upgrade sous mTLS, `GET /internal/v1/workbench`, réservé à l'identité `api-gateway`. Le ticket d'`EstablishSession` voyage dans `Authorization: Bearer`, sert une fois et ne vient jamais du navigateur. Les messages sont du JSON strict et borné, définis dans `pkg/workbench` : le navigateur demande (`Request`), le proxy répond par `Ready`, `Result` et `End`. La Gateway relaie sans interpréter le SQL. Entre le navigateur et la Gateway, le sous-protocole est `openbastion.workbench.v1`.

Dans l'ordre, pour chaque requête : entrée `statement` acquittée par le Command Recorder, exécution, entrée `outcome` acquittée, résultat rendu. Le message d'erreur de la base est montré à l'opérateur, jamais enregistré.

## 4 quater. API Gateway ↔ Kubernetes Proxy — flux du terminal (ADR-0238)

WebSocket sur HTTP Upgrade sous mTLS, `GET /internal/v1/terminal`, réservé à l'identité `api-gateway`, avec le ticket d'`EstablishSession` dans `Authorization: Bearer`. Les trames sont celles du terminal SSH (`pkg/terminalstream`) : `ready` puis octets en binaire, `resize` et `ping` en JSON strict. Le proxy ferme avec l'un des codes de la liste fermée de `pkg/terminalstream` ; la Gateway les laisse passer, et rien d'autre. Quand c'est elle qui coupe, elle cesse d'abord de relayer, puis attend une seconde le code du proxy.

Pour un compte par étiquettes, deux messages texte précèdent `ready` : le proxy envoie `{"type":"choose-pod","protocol":"kubernetes","channel":"terminal","pods":[…],"cut":false}` (100 pods et 32 Kio au plus), et attend `{"type":"choose-pod","pod":"web-1"}` (512 octets au plus) pendant 60 s. La Gateway vérifie la forme des deux et les réécrit ; le proxy seul juge si le pod choisi était offert, et répond sinon `pod_not_chosen`.

## Session Shadow — ADR-0205 (contrat planifié)

Le contrat d'observation est défini dans `proto/access/v1/session_orchestration.proto`,
`proto/proxy/v1/shadow_control.proto`, `proto/vault/v1/vault.proto` et
`proto/authentication/v1/action_step_up.proto`. La projection REST publique est dans
`docs/api/rest/openapi.yaml` ; les routes HTTP/JSON privées Gateway → Broker, les
ports applicatifs Go et les appels internes sont détaillés dans
`docs/api/rest/session-shadow-internal.md`.

| Flux | RPC | Garantie normative |
|---|---|---|
| Gateway → Broker | `StartShadowStepUp`, `CreateShadowRequest`, `GetCurrentShadowRequest`, `DecideShadowRequest`, `IssueShadowAttachTicket`, `RevokeShadowObservation` | Identité reconstruite dans `RequestContext`; MFA grant conservé dans le Broker; demande et budget atomiques. |
| Proxy → Broker | `ReportShadowEnded` | Appel mTLS du proxy graphique uniquement ; confirme la fermeture. Le Broker calcule la durée depuis `active_since` avec son horloge serveur. |
| Broker → Vault | `VaultShadowPolicy.GetShadowPolicy` | Politique de compte uniquement, jamais de secret ni de décision d'autorisation. |
| Gateway → Vault Admin | `VaultAccountAdmin.GetShadowPolicy`, `SetShadowPolicy` | Lecture et configuration par un administrateur de compte ; `vault.shadow_policy_set` acquitté avant persistance. |
| Broker → Proxy | `ShadowProxyControl.CreateShadowAttachment`, `RevokeShadowAttachment`, `NotifyShadowRequester` (contrats HTTP/JSON sous mTLS) | Capacité opaque one-shot liée à session/demande/observateur ; notification dans le flux existant du demandeur ; aucun `EstablishSession` ni scope Vault. |
| Gateway → Proxy | WebSocket privé `/internal/v1/shadow` sous mTLS (pas un RPC gRPC) | Ticket proxy présenté côté serveur ; frames seules, aucune trame d'entrée définie. Le transport reste HTTP/WebSocket conformément à ADR-0050. |
| Broker → Authentication | `MFAActionStepUp` existant, action `session:observe` | Challenge lié à l'acteur, la session, le compte et le protocole ; grant à usage unique, jamais transmis au proxy. |

Le proxy ne publie que des frames déjà acquittées durablement par Video Recorder. Il
acquitte `session.shadow_started` à Audit Service avant HELLO/keyframe. Une erreur
d'audit ou d'enregistrement interdit toute image. Le canal observateur est strictement
unidirectionnel ; un abonné lent est coupé indépendamment du demandeur. RDP/VNC
uniquement dans le premier incrément ; SSH est reporté.

Ces messages et services Protobuf sont des contrats planifiés, non une déclaration d'implémentation disponible. À l'exception du flux Video Recorder déjà décidé, ils ne créent pas de nouveau transport gRPC : les appels interservices restent HTTP/JSON sous mTLS et le flux Shadow est WebSocket sous mTLS (ADR-0050).

## 5. Proxy ↔ Vault — le contrat le plus sensible

Modélisé en **deux services distincts** pour matérialiser la séparation d'autorité posée par ADR-0003 : le Broker autorise un *scope*, seul le proxy peut l'échanger contre un secret.

```protobuf
// proto/vault/v1/vault.proto
syntax = "proto3";
package openbastion.vault.v1;

import "common/v1/common.proto";
import "google/protobuf/timestamp.proto";

option go_package = "github.com/openbastion/openbastion/proto/vault/v1;vaultv1";

// Appelé par le Session Broker. Ne renvoie jamais de secret.
service VaultAuthorization {
  rpc AuthorizeScope(AuthorizeScopeRequest) returns (AuthorizeScopeResponse);
}

// Appelé UNIQUEMENT par un proxy protocolaire, jamais par le control plane.
// Seul RPC de tout le système qui transporte un secret.
service VaultCredentialIssuance {
  rpc FetchCredential(FetchCredentialRequest) returns (FetchCredentialResponse);
}

// Administration du cycle de vie d'un compte privilégié — appelé par
// l'Administration UI/API Gateway, jamais au fil d'une session (ce qui
// distingue ce service des deux ci-dessus). Contrairement à eux,
// PrivilegedAccount porte délibérément des métadonnées (username compris)
// — ADR-0003 ne l'interdit pas ici : seul un secret en est protégé, et
// aucun des trois RPC n'en renvoie un. Miroir de la surface REST
// documentée dans docs/api/rest/openapi.yaml (/vault/accounts,
// .../{id}, .../{id}/rotate) et du modèle de données de docs/architecture/data-architecture.md §3 —
// formalisé ici après avoir existé un moment comme API REST sans contrat
// gRPC propre ; voir NOTES_SANDBOX.md.
service VaultAccountAdmin {
  rpc OnboardAccount(OnboardAccountRequest) returns (PrivilegedAccount);
  rpc GetAccount(GetAccountRequest) returns (PrivilegedAccount);
  rpc RotateSecret(RotateSecretRequest) returns (RotateSecretResponse);
  rpc SetHostKey(SetHostKeyRequest) returns (SetHostKeyResponse);   // clé SSH épinglée (ADR-0039), audité avant
  rpc SetDatabaseMode(SetDatabaseModeRequest) returns (SetDatabaseModeResponse); // lecture seule ou écriture d'un compte de base (ADR-0237), audité avant
  rpc SetDatabaseIdentity(SetDatabaseIdentityRequest) returns (SetDatabaseIdentityResponse); // un compte créé pour chaque session (ADR-0240) ; la cible est interrogée, puis l'audit
  rpc SetKubernetesAuthority(SetKubernetesAuthorityRequest) returns (SetKubernetesAuthorityResponse); // autorité et nom du cluster (ADR-0238), audité avant
  rpc SetKubernetesNodeAccess(SetKubernetesNodeAccessRequest) returns (SetKubernetesNodeAccessResponse); // conteneurs qui atteignent leur nœud (ADR-0238), audité avant
  rpc SetTLSPin(SetTLSPinRequest) returns (SetTLSPinResponse);       // certificat TLS + nom de cible (ADR-0071), audité avant
}

message AuthorizeScopeRequest {
  openbastion.common.v1.RequestContext context = 1;
  string session_id = 2;
  string privileged_account_id = 3;
  string proxy_service_id = 4;     // identité mTLS du proxy autorisé à échanger ce scope
  google.protobuf.Timestamp expires_at = 5;
  // Exigés pour un compte qui en crée un par session (ADR-0240) ; ignorés pour tout autre.
  string operator_id = 6;          // à qui est la session
  google.protobuf.Timestamp session_ends_at = 7; // quand elle finit : le compte créé ne lui survit pas
}

message AuthorizeScopeResponse {
  string scope_token = 1;
  google.protobuf.Timestamp expires_at = 2;
}

// Un refus d'AuthorizeScope porte un code stable (ADR-0042) — en HTTP/JSON, le corps
// {"code": …, "error": …} : "no_pinned_host_key" (409, SSH/ADR-0039), "no_pinned_tls_pin"
// (409, VNC/RDP/ADR-0071), "creator_never_given" ou "session_ended" (409, ADR-0240), ou "refused" (403). Le code est le
// contrat ; le texte ne l'est pas, et ne va jamais jusqu'à un client.
//
// Pour un compte qui en crée un par session (ADR-0240), FetchCredential crée ce compte avant de répondre : target_user
// et credential_material sont les siens, jamais ceux du créateur. Ses refus (409) portent aussi un code :
// "session_account_failed" (rien n'est ouvert ; le journal du Vault dit pourquoi), "session_accounts_pending" (dix
// comptes de ce créateur attendent leur suppression), "session_accounts_limit" (la session a déjà ouvert 50 connexions) et
// "session_ended". client_user est le nom qu'un client natif donne, le profil : target_user, tiré au sort, ne peut pas être connu d'avance.
// La fin de la session arrive par
// /vault/v1/rotate-after-use (`sessionId`), qui la note avant de répondre : le Broker la redit jusqu'au 200.

message FetchCredentialRequest {
  string scope_token = 1;          // émis par AuthorizeScope, à usage unique
  string calling_proxy_id = 2;     // dérivé du certificat mTLS, vérifié contre le scope ; en HTTP/JSON facultatif, et une discordance avec le certificat est un 403 (ADR-0010)
  string ssh_public_key = 3;       // clé publique Ed25519 de la session, à signer pour un compte "certificate" ; ignorée sinon (ADR-0226)
}

message FetchCredentialResponse {
  bytes credential_material = 1;   // en mémoire uniquement côté appelant ; jamais journalisé
  string credential_type = 2;      // "password", ou "ssh-certificate" : un certificat pour ssh_public_key (ADR-0226)
  google.protobuf.Timestamp valid_until = 3;
  string target_host = 4;          // cible liée au secret (ADR-0039)
  string host_key = 5;             // clé SSH épinglée, utilisée seulement par le moteur SSH (ADR-0039)
  string target_user = 6;          // nom du compte cible pour RDP/VNC (ADR-0071)
  string tls_certificate_sha256 = 7; // empreinte SHA-256 du certificat feuille épinglé
  string target_domain = 8;        // nom DNS/IP vérifié dans le certificat TLS
  string kerberos_realm = 9;       // royaume du compte RDP (ADR-0100) : posé, Kerberos seul, sans repli NTLM ; vide : NTLMv2
  repeated string kerberos_kdcs = 10; // ses KDC, hôte:port, un à quatre ; le ticket nomme TERMSRV/<target_domain>
  string windows_logon_domain = 11; // domaine NetBIOS Windows, distinct du realm DNS
  string database_name = 12;       // la base qu'un compte postgresql, mysql, mongodb ou sqlserver ouvre, ou son numéro pour redis (ADR-0237)
  string database_mode = 13;       // "read_only" ou "read_write"
  KubernetesTarget kubernetes = 14; // compte "kubernetes" seulement (ADR-0238)
  string client_user = 15;         // nom qu'un client natif donne quand target_user a été créé pour sa session (ADR-0240) ; vide : target_user
}

// La seule chose qu'une session d'un compte "kubernetes" ouvre, et comment son cluster se prouve (ADR-0238).
message KubernetesTarget {
  string certificate_authority = 1; // PEM de l'autorité du cluster, la seule acceptée
  string server_name = 2;           // nom ou adresse IP exacts du certificat de l'API server
  string namespace = 3;
  string pod = 4;                   // nom exact ; ou pod_selector, jamais les deux
  string container = 5;
  repeated string command = 6;      // le shell et ses arguments
  bool node_access_allowed = 7;     // faux : un conteneur qui atteint son nœud est refusé
  string pod_selector = 8;          // "app=web,tier=front" : l'opérateur choisit parmi ces pods
}

message OnboardAccountRequest {
  openbastion.common.v1.RequestContext context = 1;
  string id = 2;
  string name = 3;
  string username = 4;
  string target_host = 5;
  string protocol = 6;             // "ssh" | "vnc" | "rdp" (ADR-0071)
  string rotation_policy = 7;      // "manual" | "post_use" | "scheduled"
  bytes initial_secret = 8;        // vide = généré automatiquement (même règle que RotateSecretRequest.new_secret)
  string host_key = 9;             // obligatoire pour SSH ; vide pour VNC/RDP, où SetTLSPin est requis (ADR-0071)
  string reconciliation_account_id = 10; // ADR-0037 ; obligatoire pour "scheduled"
  int32 rotation_interval_days = 11;     // 1..365 pour "scheduled", 0 sinon (ADR-0040)
  string ssh_authentication = 12;        // "password" (défaut) | "certificate" : aucun secret stocké (ADR-0226)
  string owner = 15;                     // qui répond du compte ; affiché seulement, 128 caractères au plus (ADR-0127)
}

message GetAccountRequest {
  openbastion.common.v1.RequestContext context = 1;
  string id = 2;
}

// PrivilegedAccount ne porte jamais de secret, même chiffré — c'est la
// même séparation qu'ADR-0003 impose ailleurs, ici entre métadonnées de
// compte et matériel de credential plutôt qu'entre scope et secret.
message PrivilegedAccount {
  string id = 1;
  string name = 2;
  string username = 3;
  string target_host = 4;
  string protocol = 5;
  string rotation_policy = 6;
  google.protobuf.Timestamp last_rotated_at = 7;
  google.protobuf.Timestamp created_at = 8;
  string host_key = 9;             // clé d'hôte épinglée de la cible, vide si aucune : ni session ni rotation (ADR-0039)
  string host_key_fingerprint = 10; // son empreinte SHA256
  int32 rotation_interval_days = 11;     // compte "scheduled" (ADR-0040)
  google.protobuf.Timestamp next_rotation_at = 12;  // compte "scheduled" : son échéance
  int32 rotation_failures = 13;          // rotations planifiées échouées d'affilée (ADR-0041)
  string tls_certificate_sha256 = 14; // empreinte SHA-256 du certificat TLS feuille (vide avant pinning)
  string target_domain = 15;          // nom DNS/IP attendu dans le certificat TLS (vide avant pinning)
  google.protobuf.Timestamp rotation_unconfirmed_since = 21; // résultat de la dernière rotation inconnu depuis (ADR-0127)
  string owner = 22;                  // qui répond du compte (ADR-0127)
}

message SetHostKeyRequest {
  openbastion.common.v1.RequestContext context = 1;
  string account_id = 2;
  string host_key = 3;             // "ssh-ed25519 AAAA…", ou une ligne known_hosts ; normalisée
}

message SetHostKeyResponse {
  string host_key_fingerprint = 1;
}

message SetTLSPinRequest {
  openbastion.common.v1.RequestContext context = 1;
  string account_id = 2;
  string tls_certificate_sha256 = 3;
  string target_domain = 4;
}

message SetTLSPinResponse {
  string tls_certificate_sha256 = 1;
  string target_domain = 2;
}

message RotateSecretRequest {
  openbastion.common.v1.RequestContext context = 1;
  string account_id = 2;
  bytes new_secret = 3;            // vide = généré automatiquement
}

message RotateSecretResponse {
  google.protobuf.Timestamp rotated_at = 1;
}
```

## 6. Proxy → Session Recorder — `SessionRecording`

```protobuf
// proto/recording/v1/recording.proto
syntax = "proto3";
package openbastion.recording.v1;

import "google/protobuf/timestamp.proto";

option go_package = "github.com/openbastion/openbastion/proto/recording/v1;recordingv1";

service SessionRecording {
  rpc StreamCommandEntries(stream CommandEntry) returns (StreamAck);
  // Ancienne signature conservée pour compatibilité, non servie. L'ingestion
  // vidéo acquittée utilise VideoRecording.StreamVideoSegments.
  rpc StreamVideoFrames(stream VideoFrame) returns (StreamAck);
}

message CommandEntry {
  string session_id = 1;
  google.protobuf.Timestamp ts = 2;
  string command = 3;              // une ligne de shell, ou le texte exact d'une requête ; vide pour une issue
  string kind = 4;                 // vide : un shell ; "statement" ou "outcome" : une session de base (ADR-0237), Database Proxy seulement
  int64 statement = 5;             // numéro de la requête dans la session, à partir de 1
  StatementOutcome outcome = 6;    // kind "outcome" seulement
}

// Issue d'une requête. Jamais le message du moteur : il peut citer des données.
message StatementOutcome {
  string state = 1;                // "ok" | "error" | "cancelled" | "refused" | "unknown"
  int64 duration_ms = 2;
  int64 rows = 3;
  string code = 4;                 // code d'erreur du moteur
}

message VideoFrame {
  string session_id = 1;
  google.protobuf.Timestamp ts = 2;
  bytes frame_data = 3;
  string codec = 4;
}

message StreamAck {
  int64 entries_received = 1;
  map<string, int64> last_sequences = 2; // dernier rang écrit, par session du lot (ADR-0228 (c))
}

// Lecture de l'enregistrement texte d'une session, par un auditeur — le
// pendant « lecture » de StreamCommandEntries. Appelé par l'API Gateway, qui
// transmet l'utilisateur et les rôles vérifiés du jeton (jamais ceux fournis
// par le client). L'accès est décidé par le Command Recorder lui-même via
// Authorization : action recording:session:read sur la ressource
// recording:session:{id}. Chaque page servie est un événement d'audit
// recording.read au nom de actor_user_id, écrit avant d'être servie ; sans
// cet événement, la page n'est pas servie (ADR-0022).
service SessionRecordingQuery {
  rpc GetCommandRecording(GetCommandRecordingRequest) returns (GetCommandRecordingResponse);
}

message GetCommandRecordingRequest {
  string session_id = 1;
  repeated string actor_roles = 2;
  int32 page = 3;       // < 1 est ramené à 1
  int32 page_size = 4;  // < 1 → 20 ; > 100 → 100 (comme les listes de docs/api/rest/openapi.yaml)
  string actor_user_id = 5;  // l'utilisateur vérifié par le Gateway ; vide ⇒ refusé (ADR-0022)
}

message GetCommandRecordingResponse {
  string session_id = 1;
  repeated CommandEntry entries = 2;  // dans l'ordre d'enregistrement (ts, puis insertion)
  int32 page = 3;                     // la page réellement servie, pas la demandée
  int32 page_size = 4;
  int64 total_entries = 5;
}
```

**Ce que `StreamCommandEntries` transporte réellement.** Ce que le proxy envoie est la commande telle que l'opérateur l'a *saisie* (édition de ligne appliquée : retour arrière, Ctrl-C/U/W), pas telle que le shell de la cible l'a exécutée — historique et complétion ne sont pas reconstitués ; une ligne validée après une touche que le proxy ne suit pas porte alors la marque `[keys the proxy cannot follow were used: the command run may differ]`, seule si rien n'a été tapé (ADR-0008, complément du 25 décembre 2026). Une ligne saisie à un prompt de secret (sudo, su, ssh…) est remplacée côté proxy par le marqueur `[redacted: input at a secret prompt]` avant tout envoi ; un marqueur plutôt qu'un silence, pour qu'un faux prompt affiché par un initié reste visible dans le replay. **Enregistrer ou refuser (ADR-0008).** Par défaut (`RECORDING_POLICY=required`), l'enregistrement est une condition de la session, pas un canal parallèle :

- *Admission* — à `EstablishSession` (avant d'émettre le ticket) puis à nouveau à la connexion du client, avant de récupérer le credential, le proxy sonde la disponibilité du recorder (`GET /readyz` dans l'implémentation HTTP/JSON actuelle : le recorder répond `200` seulement s'il pourrait écrire, c'est-à-dire base joignable **et** inscriptible — un réplica en lecture seule est « non prêt »). Non prêt ⇒ `EstablishSession` est refusé (`UNAVAILABLE` ; `503 recording unavailable` en HTTP) et `session.recording_unavailable` est audité.
- *Acquittement* — le proxy n'envoie une ligne de commande à la cible qu'**après** que le recorder a accepté le lot (tout ou rien). Un échec d'enregistrement ⇒ la commande n'est pas exécutée, la session est terminée, l'opérateur est prévenu, `session.recording_lost` est audité.
- *Nouvelles tentatives* — deux au plus, uniquement sur erreur de connexion ou `500`/`503`. Un `503` peut suivre l'écriture : les entrées sont en base, l'Audit Service ne les a pas confirmées.
- *Un lot renvoyé ne s'écrit qu'une fois (ADR-0245).* `POST /recorder/v1/command-entries` accepte, à côté de `entries`, un `request_id` facultatif : 32 chiffres hexadécimaux minuscules, tirés au hasard par le proxy et gardés d'un essai à l'autre. Pour une session et un identifiant déjà connus, le recorder n'écrit rien, redemande la confirmation du même point de contrôle et rend le même rang. Le même identifiant avec d'autres entrées répond `409` ; un identifiant mal formé, `400`. Sans identifiant, chaque envoi s'écrit. Le recorder annonce qu'il les connaît par l'en-tête `Openbastion-Request-Ids: 1` de `/readyz`, y compris quand il répond `503`. Pour une ligne tapée dans un shell, une requête de base de données ou son issue, ou un transfert de fichiers SSH (ADR-0246), les proxys s'appuient sur cette annonce pour renvoyer le lot pendant 30 secondes au plus, à 0,1 s puis jusqu'à 1 s d'intervalle, réponse perdue comprise ; jamais après un `4xx`. Sans elle, deux essais. Le contrat Protobuf n'a pas ce champ : il décrit une entrée, pas un lot.

**Break-glass (ADR-0009).** Une session que le Broker a autorisée à déroger (`break_glass` à l'établissement) est admise même si le recorder n'est pas prêt — et seulement alors : un recorder prêt garde à la session son enregistrement acquitté. La dérogation est auditée (`session.breakglass`) **avant** la récupération du credential, et si cet événement ne peut pas être écrit la session est refusée. Ses commandes partent ensuite vers le recorder sans qu'on les attende (comme en mode au mieux) : elles ne bloquent jamais l'opérateur, et une panne du recorder ne coupe plus la session.

Le mode asynchrone — par lots, sans acquittement, où un recorder lent ou injoignable ne bloque pas la session au prix d'entrées perdues (comptées et journalisées) — n'existe plus que sous `RECORDING_POLICY=best-effort`, qui doit être demandé explicitement et dont le proxy avertit au démarrage. Il est réservé au développement.

## 7. Tout service → Audit Service — `AuditIngestion`

```protobuf
// proto/audit/v1/audit.proto
syntax = "proto3";
package openbastion.audit.v1;

import "common/v1/common.proto";
import "google/protobuf/timestamp.proto";

option go_package = "github.com/openbastion/openbastion/proto/audit/v1;auditv1";

service AuditIngestion {
  // Le chaînage prev_hash → hash (docs/architecture/data-architecture.md §4) est calculé côté Audit Service :
  // un appelant ne connaît jamais le dernier hash de la chaîne.
  rpc EmitEvent(EmitEventRequest) returns (EmitEventResponse);
}

// Bornes (ADR-0025) : action 1 à 64 octets [a-z0-9_.] ; resource_type 1 à 64
// octets [a-z0-9_] ; resource_id 1 à 256 octets, l'auteur (actor_user_id du
// contexte) 0 à 256 octets, UTF-8 sans caractère de contrôle ; corps HTTP
// d'au plus 16 Kio. Hors bornes : INVALID_ARGUMENT (400 ; 413 pour le corps),
// rien n'est ajouté à la chaîne, et la réponse ne répète pas la valeur.
message EmitEventRequest {
  openbastion.common.v1.RequestContext context = 1;
  string action = 2;              // ex. "session.connect", "vault.rotate"
  string resource_type = 3;
  string resource_id = 4;
  bool success = 5;
  bytes signature = 6;            // signée par la clé de service de l'émetteur
  // 16 clés max; clés a-z/0-9/_. (1-64 octets), valeurs UTF-8 sans contrôle
  // (1-256 octets); protégées par le hash v4 (ADR-0068).
  map<string, string> details = 7;
  // Facultatif : 32 chiffres hexadécimaux minuscules, tirés au hasard par l'émetteur et gardés
  // d'un essai à l'autre. Un même émetteur et un même identifiant n'écrivent qu'un événement ;
  // avec un autre contenu : ALREADY_EXISTS (409). Compte pour un des 16 détails (ADR-0247).
  string request_id = 8;
}

message EmitEventResponse {
  string event_id = 1;
  google.protobuf.Timestamp ts = 2;
}
```

Les détails sont des métadonnées bornées (clé `a-z`, chiffres, `_` et `.` ; valeur UTF-8 sans contrôle, 256 octets au plus ; 16 entrées). Ils sont persistés et archivés avec l'événement. Leur première émission fait passer la chaîne au hash v4 ; les événements suivants restent en v4, tandis que les anciens hashes v1 à v3 restent vérifiables. Pour ADR-0067, le Broker y place la référence `ticket`, jamais un secret.

**Un événement renvoyé ne s'écrit qu'une fois (ADR-0247).** `POST /audit/v1/emit-event` accepte un `request_id` facultatif : 32 chiffres hexadécimaux minuscules, tirés au hasard par l'émetteur et gardés d'un essai à l'autre. Pour un émetteur (celui du certificat) et un identifiant déjà connus, l'Audit Service n'écrit rien et rend l'`event_id` déjà écrit, après avoir vérifié la signature de l'événement et son contenu ; aucune alerte ne part une deuxième fois. Le même identifiant avec un autre contenu, ou un événement absent de la base ou altéré, répond `409`, à ne pas réessayer ; un identifiant mal formé, `400`. L'identifiant est signé avec l'événement, dans le détail `request_id` : il compte pour un des 16 détails, et un émetteur ne peut pas fournir lui-même un détail de ce nom à côté. Sans identifiant, chaque envoi s'écrit. L'Audit Service annonce qu'il les connaît par l'en-tête `Openbastion-Request-Ids: 1` de `/healthz`, ouvert à tous les services. Le SSH Proxy s'en sert pour les transferts de l'explorateur de fichiers du portail ; les autres émetteurs n'en envoient pas.

**Alertes poussées (ADR-0045).** Le contrat d'`EmitEvent` ne change pas. Après l'écriture, un événement dont le couple (action, émetteur du certificat) est une alerte déclarée — aujourd'hui `vault.rotation_overdue` et `vault.database_account_stuck` écrits par `password-vault`, `session.reevaluation_unavailable` écrit par `session-broker`, `auth.directory_resync_failed`, `auth.scim_token_expiring` et `auth.scim_departures_held`, `auth.scim_provider_silent`, `auth.scim_provider_heard` écrits par `authentication`, `agent.site_down` et `agent.site_up` écrits par `agent-control`, et `audit.export_failing` et `audit.chain_unverified` écrits par l'Audit Service lui-même — est poussé par l'Audit Service vers `ALERT_NOTIFY_URL`, hors de la requête : la réponse n'attend pas le canal et n'en dit rien. Le même événement écrit par un autre émetteur est enregistré et n'est pas poussé. Le message sortant est décrit dans `docs/administration/notifications.md` ; ce n'est pas un contrat gRPC.

## 8. Broker/Gateway/Workflow Service → Authorization Service — `Authorization`

```protobuf
// proto/authz/v1/authorization.proto
syntax = "proto3";
package openbastion.authz.v1;

import "common/v1/common.proto";

option go_package = "github.com/openbastion/openbastion/proto/authz/v1;authzv1";

service Authorization {
  rpc CheckAccess(CheckAccessRequest) returns (CheckAccessResponse);
}

message CheckAccessRequest {
  openbastion.common.v1.RequestContext context = 1;
  string resource = 2;            // ex. "vault:account:prod-db-01"
  string action = 3;              // ex. "session:create" ; obligatoire, évaluée avec resource (ADR-0114)
}

message CheckAccessResponse {
  bool allowed = 1;
  bool requires_approval = 2;     // réservé, toujours false ; ADR-0138 résout N+1 dans Workflow Service
  string decision_reason = 3;       // va à l'utilisateur refusé : ne nomme jamais une politique (ADR-0225)
}

// ADR-0131 : les capacités de l'Admin UI, demandées par la Gateway pour les rôles du jeton
// qu'elle a vérifié. ADR-0161 : le Password Vault pose les mêmes questions exactes, par lots,
// pour le catalogue d'un opérateur (session:create sur vault:account:{id}) ; aucun autre appelant.
// Transport actuel : POST /authz/v1/capabilities, HTTP/JSON sous mTLS.
message CapabilityQuery {
  string resource = 1;            // ressource exacte, ou préfixe quand prefix = true
  string action = 2;
  bool prefix = 3;                // l'action est-elle permise sur au moins une ressource du préfixe ?
}

message CapabilitiesRequest {
  repeated string actor_roles = 1;          // de 1 à 100 questions ; corps ≤ 64 Kio
  repeated CapabilityQuery queries = 2;
}

message CapabilitiesResponse {
  repeated bool allowed = 1;      // une réponse par question, dans l'ordre ; jamais de raison
}
```

`Capabilities` n'accorde rien : c'est une image des politiques qui façonne l'interface. Une question exacte suit `CheckAccess` ; une question par préfixe est un majorant (`AllowsSomeUnder` : un `deny` qui couvre tout le préfixe l'emporte). Liste vide ou au-delà de 32, champ inconnu, ressource ou action vide ou de plus de 256 octets : `400` ; magasin des politiques en panne : `503` sans détail.

Depuis ADR-0138, le certificat mTLS `workflow-service` est également autorisé à appeler `CheckAccess` pour vérifier le candidat N+1 : `resource=session-approve:account:{account_id}`, `action=session:approve`, `context.actor_user_id` égal à l'approbateur candidat. Cette vérification est indépendante de la relation hiérarchique ; le service refuse si la politique n'autorise pas explicitement l'action.

Depuis ADR-0225, trois routes de plus, HTTP/JSON sous mTLS, pour le certificat `api-gateway` **seul** : `POST /authz/v1/policies/list`, `/authz/v1/policies/explain` et `/authz/v1/policies/simulate`. Pas de RPC Protobuf. Leurs corps sont ceux des routes publiques (`docs/api/rest/openapi.yaml`), en camelCase, avec deux champs que seule la Gateway remplit, depuis le jeton vérifié : `actorId` et `actorRoles`. Pour `explain`, elle envoie aussi `userId` **et** les rôles actuels du compte, lus dans Authentication (jusqu'à 1 024, ou aucun) ; sans `userId`, 1 à 32 rôles. Authorization vérifie elle-même `authz:policy:read` et écrit l'audit avant de répondre. Champ inconnu ou valeur hors bornes : `400` ; droit absent : `403` ; politiques ou audit muets : `503`.

Depuis ADR-0231, `POST /authz/v1/policies/{policy_id}/withdraw`, `api-gateway` **seul** aussi : `{actorId, actorRoles, reason, proof}`. `200` avec la politique retirée ; `428` avec `{challenge, expiresIn, factors, webauthn}` pour un `deny` ; refus en un mot, que la Gateway relaie. `simulate` prend `policy` **ou** `withdraw`. **Authorization appelle alors Authentication** (`AUTHENTICATION_URL`, certificat `authorization`) : `POST /auth/v1/internal/policy-proof`, § 27. **Depuis ADR-0232**, la création d'un `allow` (`POST /authz/v1/policies`, champ `proof`) fait de même et répond `428`, `403` et `429` dans les mêmes termes ; un `403 second_factor_unavailable`, que seule Authentication peut dire, la laisse passer et s'écrit à l'audit (`second_factor` : `none`).

**Depuis ADR-0236**, ces routes HTTP/JSON prennent les faits de la requête et rendent ce qui manque. **Sans `context` dans la question, la réponse est celle d'avant** : la Gateway et le Workflow Service refusent un champ qu'ils ne connaissent pas. Un `context` vide suffit pour recevoir les nouveaux champs :

| Route | Question | Réponse, en plus |
|---|---|---|
| `check-access` | `context: {source_address, second_factor}` | `outcome` (`allowed`, `denied_by_policy`, `no_policy`, `conditions_not_met`), `unmet` (`time`, `network`, `second_factor`, `unknown`), `conditional` (une politique à conditions a compté), `allowed_until` (RFC 3339, fin de l'horaire) |
| `capabilities` | le même `context` | `unmet`, une liste par question, absent si aucune n'en a |
| `policies/explain`, `policies/simulate` | `context: {at, sourceAddress, secondFactor}`, supposé | voir `docs/api/rest/openapi.yaml` |

- **L'heure est celle d'Authorization**, jamais celle de l'appelant. Un fait absent ou illisible ne remplit aucune condition, et `allowed` suffit à un appelant qui n'envoie rien.
- **`POST /authz/v1/policies/conditional`**, `api-gateway` seul : le corps de `POST /authz/v1/policies` avec `conditions`. Une route à part, parce qu'une Authorization d'avant ignorerait le champ et créerait la politique sans ses conditions ; là, elle répond `404`.
- **`capabilities` refuse un champ inconnu** : une Authorization d'avant répond `400` à un Vault à jour. L'ordre de mise à jour est dans `docs/deployment/upgrades.md`.
- **L'en-tête `X-Openbastion-Access-Context`** porte ces faits, en JSON (`{"source_address":"…","second_factor":true}`, 256 octets au plus), de la Gateway au Session Broker (création et `connect` ; l'approbation et le balayage relisent les faits gardés avec la session) et au Vault (`usable-accounts`). La Gateway l'écrit elle-même et remplace celui d'un client ; Broker et Vault ne reçoivent que des appels mTLS de services nommés. `source_address` n'y est que si `TRUSTED_PROXY_CIDRS` est réglée.
- **Refus du Broker** : `403` `{"code":"access_conditions_not_met","message":"…","unmet":[…]}`, relayé tel quel.

## 9. Flux MVP annoté au niveau RPC

```mermaid
sequenceDiagram
    participant GW as API Gateway
    participant BRK as Session Broker
    participant AUTHZ as Authorization Service
    participant VAULT as Vault (Authorization)
    participant PXY as SSH Proxy
    participant CRED as Vault (Credential Issuance)
    participant REC as Session Recorder
    participant AUD as Audit Service
    participant TGT as Serveur cible

    GW->>BRK: CreateSession(context, account, protocol=SSH)
    BRK->>AUTHZ: CheckAccess(resource, action)
    AUTHZ-->>BRK: allowed=true, requires_approval=false
    BRK->>VAULT: AuthorizeScope(session_id, account_id, proxy_service_id)
    VAULT-->>BRK: scope_token
    BRK->>PXY: EstablishSession(session_id, target_host, target_user, scope_token)
    PXY->>REC: Ready ? (GET /readyz)
    alt recorder non prêt, sans dérogation (ADR-0008)
        REC-->>PXY: indisponible
        PXY->>AUD: EmitEvent(action="session.recording_unavailable", success=false)
        PXY-->>BRK: UNAVAILABLE — session refusée, scope non consommé
    else recorder non prêt, break_glass autorisé par le Broker ET activé sur ce proxy (ADR-0009)
        PXY->>AUD: EmitEvent(action="session.breakglass", success=true)
        Note over PXY,REC: la session s'exécute ; ses commandes vont au recorder sans acquittement
    else recorder prêt
        REC-->>PXY: prêt
    end
    PXY->>CRED: FetchCredential(scope_token, calling_proxy_id)
    CRED-->>PXY: credential_material, target_host, host_key (ADR-0039)
    alt adresse de la cible refusée après résolution (ADR-0222)
        PXY->>AUD: EmitEvent(action="session.target_refused", success=false)
        Note over PXY,TGT: aucune connexion ; l'opérateur lit target_unreachable
    end
    PXY->>TGT: Connexion SSH native — la clé d'hôte présentée doit être host_key
    alt clé d'hôte différente, ou target_host autre que celui du Broker
        PXY->>AUD: EmitEvent(action="session.host_key_mismatch", success=false)
        Note over PXY,TGT: aucun octet du secret n'est envoyé ; la session se termine
    end
    PXY->>REC: StreamCommandEntries(session_id, ts, command)
    REC-->>PXY: acquittement — seulement alors la commande part vers TGT
    PXY->>AUD: EmitEvent(action="session.connect", success=true)
    Note over PXY,CRED: credential_material purgé après usage
```

## 10. Récapitulatif des contrats

| Service gRPC | Appelant(s) | Appelé | Transporte un secret ? |
|---|---|---|---|
| `SessionOrchestration` | API Gateway | Session Broker | Non |
| `CommandReviews` | SSH Proxy | Session Broker | Non, et jamais la ligne de commande (§28) |
| `ProxyControl` | Session Broker | Proxy protocolaire | Non (scope token uniquement) |
| `VaultAuthorization` | Session Broker | Vault | Non (scope token uniquement) |
| `VaultCredentialIssuance` | Proxy protocolaire | Vault | **Oui — seul RPC concerné** |
| `VaultAccountAdmin` | Administration UI/API Gateway | Vault | Non |
| `AgentControl` | Proxy protocolaire, Vault | Agent Control | Non (§13) |
| `HostEvents` | Security Agent | Host Telemetry | Non, et aucun secret dans l'autre sens (§14) |
| `SessionRecording` | Proxy protocolaire | Command Recorder | Non (mais le texte d'une commande saisie peut en contenir un — voir §6) |
| `SessionRecordingQuery` | API Gateway | Command Recorder | Non (idem : le replay est une donnée sensible) |
| `VideoRecording` | Proxy RDP, API Gateway | Video Recorder | Non (les images enregistrées peuvent contenir des secrets visibles) |
| `AuditIngestion` | Tout service | Audit Service | Non |
| `Authorization` | Session Broker, API Gateway | Authorization Service | Non |

## 11. Le seul RPC qui transporte un credential de cible en clair

`VaultCredentialIssuance.FetchCredential` est le seul RPC qui transporte le credential de la cible en clair. Les images du Video Recorder restent des données sensibles chiffrées au repos et ne transitent pas par ce RPC.

## 12. Proxy RDP/VNC / Gateway → Video Recorder — `VideoRecording`

Le service gRPC est défini dans `proto/recording/v1/recording.proto`. `StreamVideoSegments` accepte un flux bidirectionnel de segments ordonnés ; chaque acquittement est émis après chiffrement de l'objet, écriture S3-compatible et commit des métadonnées PostgreSQL. Une entrée a l'un de trois codecs. `png` est une image clé : `frame_data` est le PNG entier. `png-delta-v1` est une image partielle (ADR-0092) : `frame_data` est le message `FRAME_DELTA` du flux écran, tel que l'opérateur l'a reçu, de la séquence et de l'horodatage de cette image. `clipboard-text-v1` est un texte passé par le presse-papiers (ADR-0096 §4) : `frame_data` est le message `CLIPBOARD` du flux écran (type 5 : le sens, puis le texte en UTF-8, sans NUL, de 32 763 unités UTF-16 au plus), de la séquence et de l'horodatage de cette entrée ; il n'est pas une image, et une image partielle qui le suit s'applique à l'écran de l'image clé d'avant. Une image partielle sans image clé de même taille avant elle est refusée. Un segment qui contient un texte du presse-papiers est scellé au format 3 ; sinon, un segment qui contient une image partielle est scellé au format 2, et un segment d'images clés reste au format 1. Un segment ne s'ouvre que sous le format que ses entrées demandent. Seule l'identité mTLS `rdp-vnc-proxy` peut ingérer ou sonder `CheckReadiness` ; elle enregistre les sessions VNC, et RDP sauf si `RDP_ENABLED=false` (allumé par défaut depuis le 13 novembre 2026).

`GetVideoSegment` est réservé à l'identité mTLS `api-gateway`. La Gateway ne transmet au Recorder que l'utilisateur et les rôles tirés du jeton vérifié. Le Recorder consulte Authorization (`recording:session:read`) et écrit `recording.read` à l'Audit Service avant de déchiffrer ou de servir ; toute panne ou tout refus ferme la lecture. Une lecture sert, à partir de `first_sequence`, la suite de segments stockés sans trou, jusqu'à 600 images ou 4 Mio de données d'images, en une réponse de `first_sequence` à `last_sequence` (ADR-0093). Avec son enveloppe protobuf, cette réponse dépasse 4 Mio, la limite de réception par défaut de gRPC : un lecteur doit en accepter davantage (la Gateway reçoit jusqu'à 5 Mio). Chaque lecture écrit un seul événement d'audit, avec la plage dans ses détails, et vérifie chaque segment (un défaut refuse toute la réponse). La route publique est `GET /sessions/{sessionId}/recording/video/segments/{firstSequence}` (voir `docs/api/rest/openapi.yaml`) ; le stockage objet et ses identifiants ne sont jamais exposés au navigateur.

`RecordVideoEvent` est réservé à l'identité mTLS `rdp-vnc-proxy`. Il accepte deux sortes de marqueurs, sur les protocoles `vnc`/`rdp` : `secret_injection_started` avec `source=vault` (un secret du Vault, sans empreinte), et, depuis ADR-0133, `secret_paste_started` avec `source=operator` (un mot de passe de l'opérateur : `paste_bytes` de 1 à 512, `paste_salt` 32 hexadécimaux, `paste_sha256` = SHA-256(sel ‖ texte) en 64 hexadécimaux, jamais le texte). Une contrainte de la table refuse tout autre mélange (`003_video_paste_events.sql`). `event_id` est une clé d'idempotence ; `occurred_at` est attribué par le Video Recorder. L'acquittement n'est renvoyé qu'après insertion PostgreSQL. Le marqueur ne contient aucun contenu, longueur, empreinte ou extrait du secret et ne consomme aucune séquence image. `video_recording_events` est append-only et ne porte volontairement pas de clé étrangère vers `video_recordings` : un marqueur peut être persisté avant la première image ou l’ouverture du flux vidéo.

`GetVideoEvents` est réservé à l'identité mTLS `api-gateway`. La Gateway transmet l'utilisateur et les rôles du jeton vérifié ; le Recorder vérifie `recording:session:read` sur `recording:session:{id}` puis écrit `recording.read` avant chaque page, même vide. Les pages sont triées par `(occurred_at, event_id)` et utilisent un curseur opaque lié à la session, avec une limite maximale de 100. Route publique : `GET /sessions/{sessionId}/recording/video/events`. Le marqueur prouve une tentative, pas le succès de l'injection ; l'audit `session.secret_injected`/`session.secret_injection_failed` reste l'autorité pour le résultat. `markers_only` laisse de côté les entrées `screen_input` (route publique : `?kind=markers`) ; la lecture est alors auditée avec `recording_kind=video_markers`.

`GetVideoInputAuthors` (ADR-0206) est réservé à `api-gateway`, avec les mêmes contrôles et le même audit préalable (`recording_kind=video_input_authors`). Il rend les plages d'entrées consécutives d'un même auteur, sans jamais réunir deux auteurs, deux prises en main ou deux modes. Limites : 100 plages et 100 000 entrées lues par page ; une plage coupée reprend à la page suivante. Route publique : `GET /sessions/{sessionId}/recording/video/authors`.


## 13. Agent Control et les agents des sites isolés (ADR-0250)

Trois interfaces, aucune en gRPC. Le contrat est `proto/agent/v1/control.proto`, le code partagé `pkg/agentlink`.

**Proxy ou Vault → Agent Control : ouvrir un tunnel.** `POST /agents/v1/tunnels` sous mTLS, avec `Connection: Upgrade` et `Upgrade: openbastion-tunnel`, appelable par `ssh-proxy`, `rdp-vnc-proxy`, `database-proxy`, `kubernetes-proxy` et `password-vault`. Corps : `{site, address, session_id, actor_id, account_id, purpose}`. `purpose` vaut `rotation` ou `database_account` : obligatoire pour `password-vault`, refusé aux proxies (`400`). `101` : la connexion devient celle de la cible, octet pour octet. Sinon, `{code, category}`, et rien n'a atteint la cible :

| Code | Statut | Sens |
|---|---|---|
| `invalid_request` | 400 | Corps ou adresse illisible |
| `target_refused` | 403 | L'agent refuse l'adresse ; `category` est sa raison |
| `unknown_site` | 404 | Site non déclaré |
| `target_unreachable` | 502 | L'agent n'a pas pu joindre la cible |
| `site_unreachable` | 503 | Aucun agent disponible en 10 s |
| `unavailable` | 503 | Registre ou audit muet |

**Gateway → Agent Control : administrer.** Mêmes chemins et mêmes réponses que l'API publique sous `/agents/v1/sites…`, appelables par `api-gateway` seule, qui ajoute `actorId` et `actorRoles` depuis le jeton. `GET /agents/v1/sites/{site}` répond `204` ou `404` : la Gateway l'appelle avant de créer un compte. Agent Control demande chaque droit à Authorization.

**Agent → Agent Control : la liaison.** Port public, TLS 1.3, ouvert par l'agent, qui choisit par l'ALPN : `openbastion-agent/1` pour une liaison, `openbastion-agent-enroll/1` pour s'enrôler. Chaque message est une longueur sur deux octets, puis du JSON strict, 4 Kio au plus :

| Message | Sens | Contenu |
|---|---|---|
| `enroll`, `enrolled` | agent, puis réponse | jeton à usage unique ; site et nom |
| `hello`, `welcome` | agent, puis réponse | version, architecture, tirage du processus ; instance, nombre d'instances |
| `ping`, `pong` | Agent Control, puis réponse | nombre d'instances |
| `open` | Agent Control | numéro sans signification, hôte, port. Ni session, ni compte, ni personne |
| `opened`, `refused`, `failed` | agent | après `opened`, la connexion est le tunnel |

`enrollment.proto` et `agent_common.proto` viennent de la proposition ADR-0104 et ne servent pas. `telemetry.proto` était une proposition ; ADR-0251 ne la reprend pas (§14).

## 14. Host Telemetry et les Security Agents (ADR-0251)

Deux interfaces, aucune en gRPC. Le contrat est `proto/agent/v1/host_events.proto`, le code partagé `pkg/agentlink/hostevents`.

**Agent → Host Telemetry.** Port public, TLS 1.3, HTTP/1.1. L'agent choisit par l'ALPN : `openbastion-security-agent-enroll/1` pour s'enrôler, `openbastion-security-agent/1` ensuite. Un champ inconnu refuse le corps entier.

| Route | Corps | Réponse |
|---|---|---|
| `POST /v1/enroll` | `{token, version, arch}` | `200 {host}` ; `403` jeton inconnu, servi ou expiré |
| `POST /v1/batches` | `{first, version, arch, behind_seconds, events}`, 256 Kio et 500 événements au plus, 2 Kio chacun | `200` gardé ; `409 {last, sha256, last_at}` ce n'est pas la suite ; `429` avec `Retry-After` ; `403` révoqué ; `400` illisible |

`first` est le numéro du premier événement. Un lot renvoyé à l'identique est acquitté sans doublon. Sans événement, c'est un signe de vie. **Aucune réponse ne demande quoi que ce soit à l'agent.** Un genre d'événement inconnu refuse aussi le lot : Host Telemetry se met à jour avant les agents.

**Gateway → Host Telemetry.** Appelable par `api-gateway` seule, qui ajoute `actorId` et `actorRoles` depuis le jeton : `GET` et `POST /host-telemetry/v1/hosts`, `POST /host-telemetry/v1/hosts/{host}/enrollment` et `/revocation`, mêmes réponses que l'API publique ; `POST /host-telemetry/v1/events/search`, dont le corps porte les filtres de `GET /host-events`. Host Telemetry demande chaque droit à Authorization.

**Host Telemetry → Session Broker.** `POST /internal/v1/recognise-login`, appelable par `host-telemetry` seul, et seule route du Broker qui lui réponde. Messages `RecogniseLoginRequest` et `RecogniseLoginResponse` de `proto/access/v1/session_orchestration.proto`.

| Corps | Réponse |
|---|---|
| `{session_id, site, addresses, account, at}` : ce que dit le certificat, l'hôte d'après son registre, le compte et l'heure d'après l'agent | `200 {recognised, reason}` ; `400` champ manquant ou inconnu ; `503` le Vault ou la base ne répond pas : l'appelant redemandera |

`reason` vaut `unknown_session` (ou ligne altérée, ou pas du SSH), `not_open` (à 2 minutes près), `account_gone`, `other_host` ou `other_account`. Rien d'autre n'est rendu de la session, et rien n'est changé.

## 14. Authentication ↔ Session Broker — `MFAActionStepUp` (ADR-0097)

Contrat Protobuf source : `proto/authentication/v1/action_step_up.proto`. Transport : HTTP/JSON sous mTLS (ADR-0050), avec les champs JSON `snake_case` de ces messages. Ces routes sont internes : aucune route Gateway/public ne les relaie.

| Route interne | Appelant mTLS | Corps | Réponse |
|---|---|---|---|
| `POST /auth/v1/internal/action-step-up/start` | `session-broker` seulement | `context.actor_user_id` (identité humaine vérifiée par Gateway et transmise par Broker), `session_id`, `account_id`, `protocol`, `action` | `challenge`, `expires_in` (120 s), `factors`, options WebAuthn si disponible |
| `POST /auth/v1/internal/action-step-up/verify` | `session-broker` seulement | même contexte complet + `challenge`, `factor`, puis `totp_code` ou `webauthn_response` | `grant`, `expires_in` (30 s) |
| `POST /auth/v1/internal/action-step-up/consume` | `session-broker` seulement | même contexte complet + `grant` | `{"consumed": true}` si la consommation atomique réussit ; sinon refus |

Les trois appels vérifient le même tuple utilisateur/session/compte/protocole/action. Le défi est aléatoire, conservé par SHA-256, valable 2 minutes et détruit après 5 échecs ou sa consommation. Le facteur autorisé dépend des facteurs enrôlés et des rôles stricts : TOTP est refusé pour un rôle strict, WebAuthn reste obligatoire. La réponse de vérification est un grant opaque à usage unique, non un JWT de connexion ; seule son empreinte est stockée et son usage doit être consommé atomiquement par le Broker. Les réponses portent `Cache-Control: no-store`.

Le même défi prouve aussi un geste d'administration des comptes (§27, ADR-0229 §9) : il est alors lié à l'administrateur, au geste, au compte visé et au SHA-256 de tout ce qui est demandé, jamais à une session. Il ne passe pas par ces routes, et aucun grant n'est émis pour lui.

**Frontière de confiance :** l'identité humaine du contexte provient du jeton vérifié par la Gateway ; le certificat mTLS prouve que l'appelant est le Session Broker. Le Gateway, le proxy et le navigateur ne peuvent pas appeler directement ces routes. Le client mTLS Broker → Authentication et l'orchestration Broker sont branchés. Les routes publiques passent exclusivement par les deux endpoints Gateway décrits au §16 ; le Broker dérive compte/protocole/action de la session persistée et ne retourne jamais le grant.

## 15. Session Broker → Proxy — injection d'un secret Vault (ADR-0097)

Contrat Protobuf : `proto/proxy/v1/proxy_control.proto`, RPC `ProxyControl.InjectVaultSecret`. Implémentation actuelle : HTTP/JSON `POST /internal/v1/inject-vault-secret`, sous mTLS ; seul le certificat `session-broker` est autorisé. Le corps contient `session_id`, `account_id` et `vault_scope_token` (capacité à usage unique), jamais le credential ni le texte du secret. Le proxy échange ce scope directement avec Vault sous son identité mTLS propriétaire : `ssh-proxy` pour SSH, `rdp-vnc-proxy` pour VNC/RDP.

Le SSH Proxy refuse si aucun shell interactif n'est enregistré, si plusieurs shells rendent la destination ambiguë, si le contexte de relay est annulé, si le credential n'est pas un mot de passe ou si le `TargetHost`/`TargetUser` du Vault ne correspond pas au shell. Il exécute audit préalable → marqueur Command Recorder acquitté → frappe directe dans le flux SSH → purge mémoire.

Le proxy VNC/RDP applique la même séquence sur une session écran vivante, avec un `SecretTyper` qui partage le verrou d'entrée avec les frappes opérateur : keysyms Unicode RFB pour VNC et `TS_UNICODE_KEYBOARD_EVENT` UTF-16 pour RDP. Il vérifie la cible et l'utilisateur issus du Vault, écrit le marqueur Video Recorder `secret_injection_started` (source `vault`) et attend son accusé durable avant la frappe. Aucun presse-papiers n'est utilisé. Les deux routes internes sont réservées au seul certificat mTLS `session-broker` et n'acceptent que session, compte et scope à usage unique.

Le pool utilise l'affinité déterministe amendée dans ADR-0046 : le même session ID et le même nom d'instance désignent le même proxy depuis toutes les répliques Broker. Pas de fallback si ce proxy est indisponible. Cette route interne est appelée par le Broker après le parcours step-up ; elle n'est jamais exposée directement par la Gateway. Les deux routes publiques de déclenchement et de preuve MFA sont décrites au §16. L'Admin UI est raccordée au parcours A pour les sessions actives SSH, VNC et RDP (ADR-0097 §12) ; elle déclenche le step-up et réalise TOTP ou la cérémonie WebAuthn, sans recevoir le credential, le grant ou le scope. Le client Video Recorder est raccordé à la transaction d’injection VNC/RDP ; le marqueur vidéo est acquitté avant la frappe.


## 15 bis. Session Broker → Proxy écran — autorisation d'une saisie de l'opérateur (ADR-0133)

Contrat Protobuf : `proto/proxy/v1/proxy_control.proto`, RPC `ProxyControl.AuthorizePaste`. Implémentation actuelle : HTTP/JSON `POST /internal/v1/authorize-paste`, sous mTLS ; seul le certificat `session-broker` est autorisé. Le corps contient `session_id`, `account_id`, `paste_token` (32 octets en hexadécimal, à usage unique) et `ttl_seconds` (1 à 60), jamais le texte : un champ de plus est refusé. Le proxy garde le jeton pour la session écran vivante (`404` sinon) ; un jeton déjà connu, mal formé ou une durée hors bornes est refusé (`400`) ; sans auditeur, la route répond `503`.

Le Broker n'appelle cette route qu'au bout du parcours public `POST /sessions/{id}/secret-paste-step-up` puis `POST /sessions/{id}/secret-paste` (le second facteur, la session et le droit `secret:paste` relus, le grant consommé), et il rend le même jeton au navigateur après l'audit `session.secret_paste_authorized`.

Le mot de passe arrive ensuite par le flux d'écran, chiffré pour le proxy (message client `InputPaste`) : clé ECDH P-256 éphémère de la session publiée dans le `HELLO` (drapeau `HelloPaste`), clé éphémère du navigateur, HKDF-SHA-256 salé par le jeton et lié aux deux clés publiques, AES-256-GCM avec session, jeton et protocole comme données associées. Le proxy prend le jeton **avant** de déchiffrer (un chiffré qui ne s'ouvre pas le brûle), puis suit le chemin commun d'ADR-0097 : bornes (128 caractères, une ligne, sans caractère de contrôle), audit `session.secret_paste_started`, marqueur vidéo `secret_paste_started` avec l'empreinte salée, frappe, audit du résultat. Un refus (pas de jeton, chiffré qui ne s'ouvre pas, texte hors bornes) est audité `session.secret_paste_refused`, et la session continue ; un `InputPaste` mal formé, ou envoyé à une session qui n'en prend pas, rompt le contrat et la termine.

## 16. API Gateway → Session Broker — parcours public d'injection Vault (ADR-0097)

La Gateway expose deux routes bearer-authentifiées, avec réponses `Cache-Control: no-store` et le même seau de débit que les autres actions de session (ADR-0016). Elles ne relaient jamais les routes Authentication internes et ne transportent aucun secret cible.

| Route publique | Requête | Réponse |
|---|---|---|
| `POST /sessions/{sessionId}/secret-injection-step-up` | Corps vide ; acteur et rôles dérivés du bearer token | Challenge opaque, expiration 120 s, facteurs admissibles et options WebAuthn ; aucun grant ni scope |
| `POST /sessions/{sessionId}/secret-injection` | `challenge`, `factor` et preuve `totp_code` ou `webauthn_response` ; champs inconnus refusés | `204 No Content` après confirmation du proxy ; aucun identifiant de compte, credential, grant ou scope |

La Gateway reconstruit `callerId` et `actorRoles` à partir du jeton vérifié ; les champs fournis par le navigateur ne sont jamais utilisés comme identité. Le Broker vérifie le propriétaire, l'état actif, l'expiration, l'autorisation exacte et le protocole de la session ; il récupère compte/protocole depuis son stockage et fixe l'action à `secret:inject`. Le challenge MFA et le grant sont liés à ce tuple complet.

**Limites de disponibilité fonctionnelle :** le flux A est câblé pour SSH, VNC et RDP, et l'Admin UI le consomme depuis le détail d'une session active. Pour SSH, la validation de bout en bout existe depuis ADR-0134 : OpenSSH réel, Admin UI dans Chrome avec l'authentificateur WebAuthn virtuel, processus réels (`TestADR0134_OpenSSHAndAWebAuthnStepUpInARealBrowser`) ; le parcours VNC a été éprouvé contre TigerVNC réel, tandis que la réception Unicode RDP reste à confirmer sur les cibles Windows en CI. Le parcours B (le mot de passe de l'opérateur, chiffré dans le navigateur pour le proxy écran) est le contrat d'ADR-0133 : `ProxyControl.AuthorizePaste` ci-dessus, et le message `InputPaste` du flux d'écran. Voir `docs/api/rest/openapi.yaml`, `docs/security/secret-injection-step-up-contract.md` et ADR-0134 pour le parcours SSH depuis un client standard.


## Lectures internes des alertes de session

Les routes HTTP/JSON sous mTLS sont documentées dans `docs/api/internal/audit-service.md` ; aucun RPC Protobuf n’est ajouté (ADR-0050, ADR-0117/0122).

## 17. API Gateway / Session Broker → Workflow Service — `ApprovalWorkflow` (ADR-0138)

Contrat Protobuf : `proto/workflow/v1/approval_workflow.proto`. **Le transport reste HTTP/JSON sous mTLS**, conformément à ADR-0050 ; les méthodes Protobuf nomment et typent les messages, elles ne créent pas un serveur gRPC.

| Route HTTP/JSON | Appelant mTLS | Méthode de contrat | Permission / identité |
|---|---|---|---|
| `GET /internal/v1/approval-hierarchy` | `api-gateway` | `ListHierarchy` | `approval-hierarchy:read` sur `approval-hierarchy:all` |
| `GET /internal/v1/approval-hierarchy/users/{user_id}/manager` | `api-gateway` | `GetManager` | Lecture autorisée en façade Gateway |
| `GET /internal/v1/approval-hierarchy/users/{manager_user_id}/reports` | `api-gateway` | `ListDirectReports` | `approval-hierarchy:read` contrôlé en façade |
| `PUT /internal/v1/approval-hierarchy/users/{user_id}/manager` | `api-gateway` | `SetManager` | `approval-hierarchy:manage`, révision attendue |
| `DELETE /internal/v1/approval-hierarchy/users/{user_id}/manager` | `api-gateway` | `DeleteManager` | `approval-hierarchy:manage`, révision attendue |
| `POST /internal/v1/approval-requests` | `session-broker` | `CreateApprovalRequest` | Worker système ; demandeur recopié depuis la session Broker durable, idempotence par session ; `initiator_user_id` si un administrateur a ouvert la session pour le demandeur (ADR-0207) : ni l'un ni l'autre ne décide |
| `GET /internal/v1/approvers/{user_id}` | `session-broker` | `ResolveApprover` | Le supérieur qui déciderait une demande de cette personne, `404` sans supérieur (ADR-0207) ; ne promet rien, la création le relit |
| `GET /internal/v1/approval-requests/{request_id}` | `session-broker` | `GetApprovalRequest` | Lecture de la demande référencée par la session |
| `GET /internal/v1/approval-requests?actor_user_id=&actor_roles=&page=&page_size=` | `session-broker` | `ListPendingApprovals` | Acteur transmis dans le contexte HTTP ; rôles relus par Workflow dans Authentication |
| `POST /internal/v1/approval-requests/{request_id}/approve` | `session-broker` | `ApproveRequest` | Approver snapshot + Authorization + audit préalable |
| `POST /internal/v1/approval-requests/{request_id}/reject` | `session-broker` | `RejectRequest` | Même séparation des tâches et autorité que l'approbation |
| `POST /internal/v1/approval-requests/{request_id}/cancel` | `session-broker` | `CancelRequest` | Compensation/annulation explicitement attribuée au Broker |
| `POST /internal/v1/approval-requests/{request_id}/consume` | `session-broker` | `ConsumeRequest` | Utilise l'approbation d'une ligne de commande, une seule fois, avant son échéance ; `409` ensuite (ADR-0228 (c)) |

**Revue d'une ligne de commande (ADR-0228 (c)).** Une demande `resource_type: "command"` porte `session_id`, `rule`, `program`, `first_sequence` et `last_sequence`, sans ticket ni approbateur désigné : la décide toute personne active qui tient `command:review` sur `command-review:account:{id}`, sauf le titulaire et qui a ouvert la session pour lui. La liste la rend avec `resource_type=command` (défaut : `session`), et `GET …/{request_id}?actor_user_id=` seulement à qui peut la décider. Six minutes au plus, une seule en attente par session.

Les champs internes sont `snake_case`. `RequestContext` est reconstruit par le service récepteur depuis l'identité mTLS et les informations d'acteur authentifiées ; le `calling_service_id` n'est jamais cru depuis le JSON. La hiérarchie ne référence pas directement la base Authentication : le Workflow Service valide les utilisateurs actifs par son interface mTLS. Le Session Broker persiste la session et `session_workflow_outbox` dans une seule transaction, après l'audit préalable et le plafond partagé ADR-0013/0067 ; le worker livre l'outbox au moins une fois. Les décisions sont des CAS sur `status=pending` et `revision`; une répétition identique du même acteur est idempotente, une décision opposée est un conflit. L'approbateur est résolu une seule fois à la création et accompagné de `hierarchy_revision` ; il n'est jamais recalculé pour une demande existante.

Les listes sont bornées à 100 éléments et ne renvoient que les demandes que l'acteur peut décider maintenant. Une erreur Authentication, Authorization, Audit ou PostgreSQL produit une erreur globale, jamais une page partielle. Les routes internes sont enregistrées dans `CallerRules()` avec refus par défaut ; les tests couvrent les appelants autorisés, les appelants interdits et les routes inconnues.


## 18. Workflow Service → Authentication Service — `UserDirectory` (ADR-0138)

Contrat Protobuf : `proto/authentication/v1/user_directory.proto`. Transport HTTP/JSON sous mTLS (ADR-0050), route `GET /auth/v1/internal/users/{user_id}/authorization-context`, appelable par les seuls certificats `workflow-service` et `session-broker` (ADR-0223). La réponse porte `user_id`, `exists`, `active` et les rôles actuels. Elle ne contient aucun nom, profil, attribut d'annuaire ou secret. `active` est dérivé de `disabled_at IS NULL` ; les rôles sont transmis à Authorization dans le `RequestContext` du candidat. Le Workflow Service relit cet état à la création, à la liste et à la décision afin qu'un JWT ancien ou une relation hiérarchique ne suffise jamais à autoriser une action.

**État de livraison** : la migration Authentication 010 et `domain.User` exposent `disabled_at` ; la route `UserDirectory` retourne uniquement l'existence, l'état actif et les rôles actuels. Le certificat `workflow-service` est explicitement autorisé par `CallerRules()` d'Authentication, et les tests couvrent l'identité autorisée, les refus et les réponses bornées. Aucun accès SQL inter-service.

## 19. API Gateway → Password Vault — catalogue d'un opérateur (ADR-0161)

Transport HTTP/JSON sous mTLS, sans message Protobuf. Route : `GET /vault/v1/usable-accounts?actorRoles=…`, appelable par le seul certificat `api-gateway`.

- **Paramètres** : `actorRoles` seul (les rôles du jeton que la Gateway a vérifié, séparés par des virgules). Tout autre paramètre, ou `actorRoles` répété, donne `400`.
- **Ce que fait le Vault** :
  - il lit au plus 5 000 comptes actifs (`ActiveSummaries`, quatre colonnes) ;
  - il demande à l'Authorization Service, par lots de 100 (`POST /authz/v1/capabilities`, § 8), la décision exacte `session:create` sur `vault:account:{id}` ;
  - il garde les comptes accordés, dans l'ordre des identifiants, 500 au plus.
- **Réponse `200`** : `{"accounts":[{"id","name","protocol","approvalRequired"}],"truncated":bool}`, `Cache-Control: no-store`. Le type `domain.AccountSummary` ne porte rien d'autre : ni cible, ni identifiant de connexion, ni épinglage.
- **Comptes fermés par leurs conditions (ADR-0236)** : gardés dans la liste, avec `unmet`. Le Vault lit les faits de la requête dans `X-Openbastion-Access-Context`.
- **`422 too_many_accounts`** : plus de 5 000 comptes actifs.
- **`503`** : l'Authorization Service a échoué ou n'a pas rendu une décision par question. Aucune liste partielle.
- **Mesure** (PostgreSQL 16 local, Authorization Service réel, 4 992 comptes actifs) : un rôle qui n'a droit qu'à 10 comptes, pour qui chaque compte est demandé (50 lots), attend de 181 à 298 ms, et 1,42 s au premier appel. Un rôle qui a droit à tous s'arrête à 500 comptes, en moins de 125 ms.

## 20. API Gateway → Authentication Service — profil d'un utilisateur (ADR-0163)

Transport HTTP/JSON sous mTLS, sans message Protobuf. Route : `GET /auth/v1/internal/users/{user_id}/profile`, appelable par le seul certificat `api-gateway`, qui y met le `sub` du jeton vérifié. Aucun paramètre de requête n'est accepté (`400`).

- **Compte actif** : `user_id`, `exists: true`, `active: true`, `username`, `display_name`, `identity_source` (`local`, `oidc`, `saml`, `ldap`), `roles` (liste, même vide), et `mfa` :
  - `totp` : un secret TOTP est enregistré ou non ;
  - `security_keys` : pour chaque clé, `created_at` et, si elle a déjà signé une connexion, `last_used_at`, de la plus ancienne à la plus récente.
- **Compte inconnu ou désactivé** : `user_id`, `exists`, `active`, et rien d'autre. La Gateway répond alors `401`.
- **Jamais** : hash de mot de passe, secret TOTP, sujet ou fournisseur externe, identifiant ou clé publique d'une clé de sécurité.
- **Base indisponible** (utilisateurs, TOTP ou clés) : `503`, jamais un profil partiel. `Cache-Control: no-store` sur chaque réponse.

La Gateway relit la réponse strictement (champs inconnus refusés, `user_id` égal au `sub`, chaînes de 1 Kio et 256 rôles au plus, 16 clés au plus) ; tout écart donne `503`. Elle sert `GET /me/profile` (`openapi.yaml`, `getMyProfile`).

## 21. API Gateway → Authentication Service — moyens de connexion d'un utilisateur (ADR-0175)

Transport HTTP/JSON sous mTLS, sans message Protobuf. Deux routes, appelables par le seul certificat `api-gateway`, qui y met le `sub` du jeton vérifié. Aucun paramètre de requête n'est accepté (`400`). `Cache-Control: no-store` sur chaque réponse.

- **`GET /auth/v1/internal/users/{user_id}/devices`** :
  - compte actif : `user_id`, `exists: true`, `active: true`, `devices` (liste, même vide), de la plus ancienne à la plus récente ; chaque entrée : `id` (opaque : `k_` et 22 caractères base64url, empreinte SHA-256 de l'identifiant de la clé), `kind` (`security-key` ou `passkey`, ADR-0176), `backup_eligible` et `backed_up` (les drapeaux BE et BS de la clé, toujours présents), `name` (64 caractères au plus, `""` s'il n'a pas été donné), `created_at` et, si la clé a déjà signé une connexion, `last_used_at` ;
  - compte inconnu ou désactivé : `user_id`, `exists`, `active`, et rien d'autre ; la Gateway répond alors `401` ;
  - `recovery_codes` (ADR-0177) : `{remaining, created_at}`, présent seulement quand `MFA_RECOVERY_CODES=on` et que le compte a déjà généré des codes ; jamais un code ni une empreinte ;
  - jamais : identifiant ni clé publique d'une clé, compteur de signatures ;
  - base indisponible : `503`, jamais une liste partielle.
- **`PATCH /auth/v1/internal/users/{user_id}/devices/{device_id}`** `{"name": "…"}` (seul champ, 4 Kio au plus) : `204` ; `400` nom hors bornes (après NFC et retrait des espaces des deux bouts : 1 à 64 caractères, ni `Cc`, ni `Cf`, ni `Zl`, ni `Zp`) ; `404` clé inconnue, d'un autre compte, ou compte inconnu ou désactivé ; `503` audit indisponible (`auth.device_renamed` est écrit avant le renommage) ou base indisponible.

La Gateway relit la réponse du `GET` strictement (champs inconnus refusés, `user_id` égal au `sub`, `kind` connu, `backup_eligible` et `backed_up` présents, `backed_up` jamais vrai sans `backup_eligible`, identifiant de la bonne forme et unique, nom de 64 caractères au plus, 32 entrées au plus, `recovery_codes.remaining` de 0 à 10 et `created_at` présent) ; tout écart donne `503`. Elle sert `GET /auth/me/devices` et `PATCH /auth/me/devices/{deviceId}` (`openapi.yaml`).

## 22. API Gateway → Authentication Service — orientation d'un identifiant par son domaine (ADR-0180)

Transport HTTP/JSON sous mTLS, sans message Protobuf. **`POST /auth/v1/discover`**, appelable par le seul certificat `api-gateway`.

- Requête : `{"identifier": "…", "application": "admin-ui" | "user-portal"}` (`application` facultatif, `admin-ui` par défaut ; 4 Kio au plus). La Gateway reconstruit ce corps avec ces deux champs seulement.
- Réponse `200`, `Cache-Control: no-store` : `{"method": "oidc", "provider": "<id>"}` (le champ `provider` est présent, même `""` pour le fournisseur des variables `OIDC_*`) ou `{"method": "password"}` (sans `provider`).
- `400` : identifiant de plus de 256 octets, application inconnue, corps illisible.
- Aucune base n'est lue (la méthode ne prend pas de contexte), rien n'est écrit au journal ni à l'audit.

La Gateway relit la réponse strictement (champs inconnus refusés ; `password` sans fournisseur ; `oidc` avec un fournisseur de 0 à 32 caractères `[a-z0-9-]`) ; tout écart donne `503`. Elle sert `POST /auth/discover` (`openapi.yaml`). `POST /auth/v1/oidc/start` prend en plus `loginHint` (256 octets au plus, sans caractère de contrôle ; `400` sinon), transmis au fournisseur comme `login_hint`, et `browserChallenge` (empreinte SHA-256 en base64url, `400` sinon) ; `POST /auth/v1/oidc/callback` prend alors `browserSecret` (ADR-0243).

## 23. API Gateway → Authentication Service — codes de récupération (ADR-0177)

Transport HTTP/JSON sous mTLS, sans message Protobuf. Deux routes internes, appelables par le seul certificat `api-gateway`, qui y met le `sub` du jeton vérifié ; une route de connexion, appelable comme les autres étapes du second facteur. Aucun paramètre de requête n'est accepté (`400`). `Cache-Control: no-store` sur chaque réponse.

- **`POST /auth/v1/internal/users/{user_id}/recovery-codes/start`** (aucun corps lu) : `200` `{challenge, expires_in, factors, webauthn}` — `factors` ne contient que `totp` ou `webauthn`, ceux que le compte détient ; `webauthn` (les options de `navigator.credentials.get`) seulement s'il a une clé. Le défi est de type `recovery_codes`, lié au compte, 5 minutes et 5 essais. `404` fonction désactivée ; `409` rôle strict ou aucun facteur ; `401` compte inconnu ou désactivé ; `503` base indisponible.
- **`POST /auth/v1/internal/users/{user_id}/recovery-codes`** `{challenge, code}` ou `{challenge, credential}` (champs inconnus refusés, 64 Kio au plus) : `200` `{codes}` — dix codes, chacun `XXXX-XXXX-XXXX-XXXX` en base32 de Crockford. `401` preuve refusée (défi inconnu, expiré, épuisé, d'un autre compte — celui-ci sans compter d'essai —, code ou signature faux) ; `429` compte verrouillé (ADR-0181, espace `recovery-proof`) ; `404`, `409` comme ci-dessus ; `503` audit (`auth.recovery_codes_generated`, écrit avant le remplacement) ou base indisponible.
- **`POST /auth/v1/mfa/recovery/verify`** `{challenge, code}` : le défi d'une connexion (`required`) ; `200` le jeton ; `401` code faux ou déjà utilisé, rôle strict ; `404` fonction désactivée ; `429` identifiant verrouillé ; `503` audit (`auth.login_recovery_code`, avec `recovery_codes_remaining`) ou base indisponible.

La Gateway relit les réponses strictement (champs inconnus refusés ; preuve : défi de 1 à 128 octets, `expires_in` de 1 à 600, un ou deux facteurs distincts parmi `totp` et `webauthn`, `webauthn` objet ; codes : exactement dix, distincts, de la bonne forme) ; tout écart donne `503`. Elle traduit un `401` des deux routes internes en `403` : le jeton était bon, et la page ne doit pas le prendre pour une connexion à refaire. Elle sert `POST /auth/me/recovery-codes/start`, `POST /auth/me/recovery-codes` et `POST /auth/mfa/recovery/verify` (`openapi.yaml`).

## 24. API Gateway → Authentication Service — connexion par passkey (ADR-0176)

Transport HTTP/JSON sous mTLS, sans message Protobuf. Deux routes, appelables par le seul certificat `api-gateway`, dans le budget de connexion par adresse de la Gateway. Les deux refusent un champ inconnu (`400`) et 16 Kio au-delà. `404` quand `WEBAUTHN_PASSKEY_LOGIN` n'est pas `on`.

- **`POST /auth/v1/passkey/start`** `{}` : `200` `{challenge, expiresIn, webauthn}`, `Cache-Control: no-store` — `webauthn` sont les options de `navigator.credentials.get`, sans `allowCredentials`, avec `userVerification: required`. Le défi (seule son empreinte SHA-256 est gardée, table `passkey_challenges`) n'est lié à aucun compte, vaut 5 minutes et sert une fois. `503` `Retry-After: 60` quand 10 000 connexions sont déjà en cours.
- **`POST /auth/v1/passkey/verify`** `{challenge, credential}` : `200` le jeton (`{accessToken, expiresIn}`, comme les autres étapes de connexion) ; `401` tout refus, toujours le même corps (`the passkey was refused`) : défi inconnu, expiré ou déjà pris, assertion qui ne vérifie pas (origine, `rpId`, signature, compteur), drapeaux UP ou UV absents, clé inconnue ou de genre `security-key`, `userHandle` d'un autre compte, clone, compte désactivé, compte OIDC, compte d'annuaire absent, désactivé ou sans groupe qui donne un rôle ; `503` audit indisponible (`auth.login_passkey` est écrit avant le jeton), base ou annuaire indisponible.

La Gateway reconstruit les corps : rien pour `start`, `challenge` (chaîne) et `credential` (objet JSON) pour `verify` ; elle relaie la réponse telle quelle. Elle sert `POST /auth/passkey/start` et `POST /auth/passkey/verify` (`openapi.yaml`). Les deux étapes de l'enrôlement (`/auth/v1/mfa/enroll`, `/auth/v1/mfa/webauthn/keys/add`) lisent en plus `kind` (`security-key` par défaut, ou `passkey`), relayé par la Gateway.

## 25. Authorization, Authentication, Password Vault → Session Broker — changement d'accès (ADR-0223 §4)

Transport HTTP/JSON sous mTLS, sans message Protobuf. L'appel dit qu'un droit a peut-être disparu ; il ne porte aucune décision.

- **`POST /internal/v1/reevaluate-sessions`** `{kind, subject, causeEventId}`, champ inconnu refusé, 4 Kio au plus :

  | `kind` | Seul certificat admis | `subject` | Sessions concernées |
  |---|---|---|---|
  | `policy` | `authorization` | la politique `deny` ajoutée | toutes les actives |
  | `user` | `authentication` | l'utilisateur dont les rôles ont changé | les siennes |
  | `account` | `password-vault` | le compte désactivé | celles de ce compte |

- `202` sans corps : enregistré, ou déjà connu (idempotent par `kind` et `causeEventId`). `400` corps invalide ; `403` `kind` d'un autre émetteur ; `503` base indisponible. L'émetteur représente tout ce qui n'est pas un `202`, toutes les 5 secondes pendant une heure.

## 26. CLI d'administration → Authentication Service — comptes des utilisateurs (ADR-0229)

HTTP/JSON sous mTLS, `POST`, certificat `admin-cli` seulement. Le compte est nommé par son nom (`alice`, `ldap:<id>`, `oidc:<sub>`). `reason` : 10 caractères à 256 octets, sans caractère de contrôle.

| Route | Corps | Réponse |
|---|---|---|
| `/auth/v1/users/disable` | `{username, reason}` | `204`, y compris si le compte l'était déjà : tout est coupé de nouveau |
| `/auth/v1/users/enable` | `{username, reason}` | `200` `{"enabled": bool}` ; `false` : il n'était pas désactivé, rien n'est fait ni écrit |
| `/auth/v1/users/roles` | `{username, roles, reason}` ; `roles` obligatoire, liste complète, vide admise | `200` `{"added": [], "removed": []}` ; les deux vides : rien n'a changé |
| `/auth/v1/users/activation-code` | `{username, reason}` | `200` `{"activation_code", "activation_code_expires_at"}`, montré une fois ; `409` compte non local ou désactivé |

Refus communs : `400` motif, rôle ou corps invalide ; `404` compte inconnu ; `409` rôles venus d'un fournisseur, ou compte changé entre-temps ; `503` audit ou base muets, rien n'est fait. `disable`, et `roles` quand il ne fait que retirer, ne dépendent pas de l'audit. `POST /auth/v1/users` (création) répond aussi `503` sans audit.

**`POST /auth/v1/verify`** (Gateway) relit le compte à chaque appel : `200` avec les rôles du jeton **encore** portés par le compte ; `401` jeton invalide, compte absent ou désactivé, jeton d'avant la dernière désactivation ; `503` si le compte ne peut pas être lu. `secondFactor` (ADR-0236) dit si un second facteur a été donné à la connexion de ce jeton : faux pour un jeton d'avant, un appareil de confiance, un code de récupération et une connexion OIDC. La Gateway ne prend que `401` pour un refus du jeton ; toute autre réponse que `200` donne `503` à son client.

## 27. API Gateway → Authentication Service — administration des comptes par l'API publique (ADR-0229)

HTTP/JSON sous mTLS, certificat `api-gateway` seulement. La Gateway a vérifié le jeton, le droit du geste et celui de chaque rôle, contre le compte à la révision qu'elle envoie ; Authentication refuse l'acteur sur son propre compte, relit la révision, et demande le second facteur.

| Route | Corps | Réponse `200` |
|---|---|---|
| `POST /auth/v1/internal/accounts/search` | `{text, state, page}` | `{page, page_size, total, accounts}` |
| `GET /auth/v1/internal/accounts/{user_id}` | — | le compte ; avec `?scim=true`, et si son fournisseur déclare SCIM, `scim` : `state` (`active`, `inactive`, `removed`, `not_announced`) et `changed_at` (ADR-0244) |
| `POST /auth/v1/internal/accounts` | `{actor_user_id, username, display_name, roles, reason, proof}` | `{account, activation_code, activation_code_expires_at}` |
| `POST /auth/v1/internal/accounts/{user_id}/roles` | `{actor_user_id, revision, reason, roles, proof}` | le compte |
| `POST /auth/v1/internal/accounts/{user_id}/disable`, `…/enable` | `{actor_user_id, revision, reason, proof}` | le compte |
| `POST /auth/v1/internal/accounts/{user_id}/activation-code` | `{actor_user_id, revision, reason, proof}` | `{activation_code, activation_code_expires_at}` |

- **Compte** : `{id, username, display_name, identity_source, identity_provider, roles, state, disabled_at, revision}`, jamais une empreinte de mot de passe.
- **`428`** : un second facteur est demandé ; corps `{challenge, expires_in, factors, webauthn}`. L'appelant renvoie le même corps avec `proof` : `{challenge, factor, code}` ou `{challenge, factor, webauthn}`.
- **Refus** : un mot en texte brut, le même que celui de l'API publique (`docs/api/rest/openapi.yaml`). La Gateway ne relaie que les mots qu'elle connaît, sous leur statut ; toute autre réponse, un `401` d'abord, devient `503`.
- **`POST /auth/v1/internal/policy-proof`** (ADR-0231, ADR-0232), certificat **`authorization` seulement** : `{actor_user_id, policy_id, reason, proof}`. `204` : prouvé, une fois, pour cet auteur, cette politique et ce motif. Pour une création : `{actor_user_id, creates: {name, role, resource_pattern, action_pattern, effect}, proof}`, les cinq champs remplis et liés à la preuve ; `policy_id` et `creates` ensemble : `400`. Pour une politique à conditions (ADR-0236), `creates_conditional` à la place de `creates` : les mêmes champs et `conditions`, leur forme canonique ; une version d'avant répond `400`, et rien n'est créé. `428`, `403` (`second_factor_*`) et `429` comme ci-dessus. La Gateway est refusée : elle ne peut ni répondre à la place d'Authentication, ni se passer de la preuve.
- `POST /auth/v1/activate` `{username, code, password}` : relayée de `POST /auth/activate`, sans jeton. `204`, ou `400`, `401`, `429`, `503`.

## 28. SSH Proxy, Kubernetes Proxy → Session Broker — `CommandReviews` (ADR-0228 (c))

Contrat Protobuf : `proto/access/v1/session_orchestration.proto`. Transport HTTP/JSON sous mTLS (ADR-0050), `ssh-proxy` et `kubernetes-proxy` seuls, chacun pour ses sessions (`404` pour une autre). Aucun message ne porte la ligne de commande, ni rien à exécuter.

| Route HTTP/JSON | Méthode | Réponse |
|---|---|---|
| `POST /internal/v1/command-reviews` | `RequestCommandReview` | `202` `{status, decision_expires_at}` ; `409` si une ligne attend déjà ou si la session n'est pas une session active de ce proxy |
| `POST /internal/v1/command-reviews/{review_id}/claim` | `ClaimCommandReview` | `200` `{status}` ; `granted` une seule fois |
| `POST /internal/v1/command-reviews/{review_id}/cancel` | `CancelCommandReview` | `204` |

Les décisions passent par `/command-reviews` (`api-gateway` seul). Règles et pannes : `docs/architecture/command-review-contracts.md`. **État** : le SSH Proxy et la Gateway les appellent depuis (c2).

## 29. Target Discovery → Password Vault — cibles déclarées (ADR-0242)

Transport HTTP/JSON sous mTLS, sans message Protobuf. Route : `PUT /vault/v1/declared-targets`, pour le seul certificat `target-discovery`, qui n'a droit à aucune autre route du Vault. Il remet chaque espace toutes les 30 s.

- **Corps** : `{"namespace", "declarations": [{"name", "spec"}]}`, l'état **complet** d'un espace, ou `{"namespace", "problem"}` s'il n'a pas pu être lu (`unreadable`, `too_many`, `bad_names`). L'un des deux, jamais les deux ; une liste absente n'est pas une liste vide. Un champ inconnu est refusé.
- **`spec`** : `protocol`, `username`, `database`, `description`, et l'un de `address`, `service` (`name`, `port` : un service de cet espace, ouvert par l'exploitant) ou `pods` (`labels`, `container`, `command`). Le Vault relit chaque champ ; un champ de plus (secret, clé, certificat, autre espace) refuse la déclaration.
- **Réponses** : `204` ; `400` corps illisible ; `403` espace non autorisé ; `422` instantané refusé en entier (plus de 200 déclarations, noms invalides ou en double), gardé et montré à l'administrateur ; `503` audit ou base indisponible, rien de plus n'est pris.
- **Audit d'abord** : `vault.target_proposed`, `vault.target_changed`, `vault.target_withdrawn`, sans acteur. Une déclaration inchangée n'écrit rien : la même remise peut être refaite sans effet.

Les décisions passent par la Gateway : `GET /vault/v1/target-declarations`, puis `POST …/{namespace}/{name}/adoption` et `…/dismissal` (`api-gateway` seul). Elle y met `actorId` et `actorRoles`, pris du jeton. Depuis ADR-0242, elle les joint aussi à la création (`actorId` dans le corps) et au retrait d'un compte (`actorId` dans la requête), que le Vault écrit à l'audit avant d'agir.

## Connexion SAML : quatre routes de l'Authentication Service (ADR-0243)

HTTP/JSON sous mTLS, certificat `api-gateway` seulement. Elles portent les routes publiques de `openapi.yaml`.

| Route | Corps | Réponse |
|---|---|---|
| `GET /auth/v1/saml` | — | `{"enabled", "providers": [{"id", "label", "applications"}]}` |
| `POST /auth/v1/saml/start` | `provider`, `application`, `browserChallenge` | `{"authorizationUrl"}` |
| `POST /auth/v1/saml/response` | `provider`, `response` (le `SAMLResponse` reçu, tel quel) | `200` toujours, sauf fournisseur inconnu (`404`) : `{"application", "code"}` ou `{"application", "error"}`, avec `error` parmi `refused`, `no_role`, `unavailable` |
| `POST /auth/v1/saml/finish` | `code`, `application`, `browserSecret` | le jeton, comme `/auth/v1/login` |

La Gateway ne renvoie le navigateur que vers une page à elle : une `application`, un `code` ou une `error` d'une autre forme donne `503`.

## SCIM : les routes de l'Authentication Service (ADR-0244)

HTTP/JSON sous mTLS. `/auth/v1/scim/v2/…`, certificat `api-gateway` seulement : les routes publiques de `openapi.yaml`, mêmes chemins, mêmes corps (`application/scim+json`). La Gateway transmet la méthode, le corps (64 Kio au plus), `Authorization` et les paramètres `filter`, `startIndex`, `count` et `excludedAttributes`, rien d'autre ; c'est l'Authentication Service qui dit de quel fournisseur est le secret. Une réponse qui n'est pas du SCIM devient `503`.

`GET /auth/v1/internal/scim-status`, certificat `api-gateway` seulement : `{"providers": […]}`, un par fournisseur qui déclare `scim`, avec `id`, `label`, `source` (`oidc`, `saml`), `require_provisioned`, `last_request_at` (dernière requête au secret valable, écrite une fois par minute au plus), `active_persons`, `inactive_persons`, `groups`, `secret_expires_at` (le plus tardif en vigueur), `held_since`, `confirmed_until`. Une date absente est `null`. Avec `?silence=true`, et pour un fournisseur dont le silence a été dit, aussi `silent_reason` (`no_request`, `secret_refused`, `no_secret`) et `silent_since` (ADR-0252) ; sans ce paramètre ils sont tus, parce qu'une Gateway plus ancienne refuse un champ inconnu. Aucune personne n'est nommée.

Les secrets et la garde de masse, certificat `admin-cli` seulement :

| Route | Corps | Réponse |
|---|---|---|
| `POST /auth/v1/scim-tokens` | `provider`, `days` (1 à 365) | `200` : `id`, `provider`, `created_at`, `expires_at`, `revoked_at` nul, et `secret`, cette fois seulement ; `400` durée ; `404` ce fournisseur ne porte pas `scim` ; `409` déjà deux en vigueur ; `503` base ou audit |
| `GET /auth/v1/scim-tokens` | — | `{"tokens": […]}`, sans `secret` ni empreinte |
| `POST /auth/v1/scim-tokens/revoke` | `id` | `204` ; `404` inconnu, fini ou déjà révoqué |
| `POST /auth/v1/scim-departures/confirm` | `provider`, `hours` (0 à 24, obligatoire) | `200` : `provider`, `until` ; les départs de ce fournisseur passent tous jusque-là, et `0` garde la garde en repartant de zéro ; `400` durée ; `404` ce fournisseur ne porte pas `scim` ; `503` base ou audit, rien n'est fait |

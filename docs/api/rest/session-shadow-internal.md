# Contrats internes — Session Shadow (ADR-0205)

**Statut :** contrat initial partiellement implémenté : politique Vault, domaine/persistance Broker, orchestration MFA/Authorization/audit et routes HTTP Broker de demande/décision sont livrés sur la PR #514. La façade Gateway pour le step-up, la demande, la lecture de l'état courant et la décision est également livrée. La lecture d’état et la façade de demande/décision sont livrées. Le worker durable d’audit Shadow est livré pour les événements post-transition ; l’attachement proxy, le callback de fermeture et la notification sur le flux existant restent à intégrer. Transport HTTP/JSON sous mTLS (ADR-0050). Les DTO internes Broker utilisent le camelCase du contrat REST ; les réponses runtime du Vault conservent le snake_case explicite de leur contrat.

## Identités et principes

- Toutes les routes du Session Broker ci-dessous sont appelables uniquement par `api-gateway`, identité issue du SAN SPIFFE mTLS. Le Gateway reconstruit `actor_user_id` et `actor_roles` depuis le jeton vérifié ; le client ne peut jamais fournir ces champs.
- Les appels Broker → Authorization, Authentication, Password Vault, proxy et Audit utilisent des clients mTLS épinglés (`mtls.Peer`). Aucun secret cible, scope Vault, grant MFA ou capacité proxy ne revient au Gateway ou au navigateur.
- La session cible est relue depuis le Broker, attestée (ADR-0116), active et d'un protocole `rdp` ou `vnc`. Son `requested_by`, compte, protocole et échéance sont la seule source d'autorité ; aucune donnée de cible n'est acceptée du client.
- Action Authorization : `session:observe`, ressource exacte `session-observe:account:{privileged_account_id}`. Terminer sa propre observation ou révoquer son propre consentement suit les règles d’acteur ; un tiers exige l’action distincte `session:observe:revoke` sur cette ressource. Aucun droit `session:create`, `session:read`, `session:terminate`, `vault:*` ou rôle administrateur ne se substitue à ces droits.
- Un seul observateur actif par session cible. L'observateur est distinct du demandeur. Toutes les transitions sont transactionnelles/CAS et fail-closed.

## Gateway → Session Broker

Préfixe du Broker : `/sessions/{session_id}`. Les routes ne sont pas publiques et n'acceptent aucun champ d'identité du client.

| Méthode / chemin | Corps JSON interne | Réponse | Rôle |
|---|---|---|---|
| `POST /sessions/{session_id}/shadow-step-up` | `{ callerId, actorRoles }` | `200 ShadowStepUpStart` | Relit la session, vérifie protocole/état/attestation, interdit l'auto-observation, vérifie Authorization, puis démarre MFA lié à `{actor_user_id, session_id, account_id, protocol, action=session:observe}`. |
| `POST /sessions/{session_id}/shadow-requests` | `{ justification, ticketReference, durationMinutes, mfaProof }` | `201 ShadowRequest` | Revalide toutes les autorités, vérifie puis consomme le challenge MFA, lit la politique Vault, crée la demande et écrit l'audit avant toute capacité. |
| `GET /sessions/{session_id}/shadow-requests` | `RequestContext` via Gateway | `200 GetCurrentShadowRequestResponse` (`found=false` si aucune demande) | Sert uniquement à l'observateur concerné ou au demandeur de la session ; réponse filtrée, sans capacité ni données internes. |
| `POST /sessions/{session_id}/shadow-requests/{request_id}/decision` | `{ callerId, decision }` (`approve` ou `reject`) | `200 { changed }` | Seul le demandeur de la session peut décider ; CAS depuis `pending_consent`, audit acquitté avant la transition. |
| `POST /sessions/{session_id}/shadow-attach-ticket` | `{ callerId, actorRoles }` | `200 { proxy_ticket, expires_at }` | Gateway uniquement ; demande approuvée, budget réservé, Proxy RDP/VNC armé et audit `session.shadow_started` acquitté avant le retour de la capacité. Le ticket reste strictement serveur-à-serveur. |
| `POST /sessions/{session_id}/shadow-attach-ticket` | `{ "context": {…}, "request_id": "…" }` | `201 IssueShadowAttachTicketResponse` | Revalide la demande autorisée, la durée et le budget ; le Broker demande au proxy une capacité opaque one-shot et la remet au Gateway sous mTLS. Réservé au Gateway. |

| `POST /sessions/{session_id}/shadow-ended` | `{ "context": {…}, "request_id": "…", "reason_code": "…" }` | `200 ReportShadowEndedResponse` | Callback du proxy graphique après fermeture effective ; le SAN mTLS du proxy est l'identité appelante, `actor_user_id` reste vide. Idempotent par request_id. |
| `POST /sessions/{session_id}/shadow-requests/{request_id}/end` | `{ "context": {…}, "reason_code": "…" }` | `200 RevokeShadowObservationResponse` | L'observateur termine sa propre observation ; le demandeur révoque son consentement ; un tiers exige `session:observe:revoke`. La fermeture proxy est confirmée avant le succès. |

Le Gateway injecte `callerId` et `actorRoles` dans le corps interne après validation du bearer token ; ces champs ne sont jamais acceptés du client public. Le corps effectivement traité par le Broker :

```json
{
  "callerId": "user-123",
  "actorRoles": ["operator"],
  "justification": "Diagnostic de l'incident INC-1234",
  "ticketReference": "INC-1234",
  "durationMinutes": 30,
  "mfaProof": {
    "challenge": "opaque-mfa-challenge",
    "factor": "totp",
    "totp_code": "123456"
  }
}
```

La réponse de création est une projection JSON camelCase (`id`, `sessionId`, `observerUserId`, `requesterUserId`, `accountId`, `protocol`, `status`, `consentMode`, `justification`, `ticketReference`, `durationMinutes`, `requestedAt`, `expiresAt`). La décision accepte `{ "decision": "approve" }` ou `{ "decision": "reject" }` et répond `{ "changed": true|false }`. La route de démarrage MFA retourne `ShadowStepUpStart`. `factor` est `totp` ou `webauthn`; exactement la preuve correspondante est fournie. `challenge` et la preuve ne sont jamais journalisés. `justification` (10–1024 octets UTF-8, sans caractère de contrôle) et `ticket_reference` (1–128 octets, format non secret, sans caractère de contrôle) sont obligatoires. `duration_minutes` est borné par la politique de compte et par le budget restant. L'identité et les rôles sont injectés par le Gateway, pas copiés du JSON client.

`ShadowStepUpStart` :

```json
{
  "challenge": "opaque",
  "expires_in": 120,
  "factors": ["totp", "webauthn"],
  "webauthn": {}
}
```

`ShadowRequest` (projection, champs sensibles internes omis) :

```json
{
  "id": "shd_…",
  "session_id": "…",
  "observer_user_id": "…",
  "requester_user_id": "…",
  "account_id": "…",
  "protocol": "rdp",
  "status": "pending_consent",
  "consent_mode": "explicit",
  "justification": "Diagnostic de l'incident INC-1234",
  "ticket_reference": "INC-1234",
  "duration_minutes": 30,
  "requested_at": "…",
  "expires_at": "…",
  "observation_expires_at": null,
  "decided_at": null,
  "consumed_seconds": 0,
  "overrun_seconds": 0,
  "end_reason_code": null,
  "budget_consumed_seconds": 0
}
```

Statuts autorisés : `pending_consent`, `approved`, `rejected`, `notification_required`, `active`, `ended`, `expired`, `revoked`. Une politique `notification_only` passe par `notification_required`, puis `approved` après acquittement technique de la livraison de la notification au flux du demandeur ; aucun consentement explicite n'est demandé, mais la bannière reste visible pendant toute l’observation.

`IssueShadowAttachTicketResponse` est strictement interne :

```json
{
  "proxy_attachment_ticket": "opaque-random-one-shot",
  "expires_at": "…"
}
```

La capacité proxy (champ `proxy_attachment_ticket` du contrat interne) est uniquement transmise au Gateway par mTLS, conservée côté serveur et présentée au proxy par le relais privé. Le ticket applicatif public reste distinct et opaque. Il ne figure jamais dans une réponse HTTP publique, un cookie lisible JavaScript, une URL, un log ou une trace.

## Session Broker → dépendances

### Authorization Service

`POST /authz/v1/check-access` avec `actor_roles`, `resource = session-observe:account:{account_id}`, `action = session:observe`. Le Broker vérifie explicitement le résultat `allowed`; erreur ou réponse mal formée = `503`. Une décision positive n'est pas réutilisable pour une autre session, un autre compte ou une autre action.

### Authentication Service

Réutiliser le contrat action-step-up existant (`/auth/v1/internal/action-step-up/start`, `/verify`, `/consume`) avec action exacte `session:observe`. Binding complet : acteur, session, compte, protocole. Le grant est conservé exclusivement en mémoire du Broker le temps de l'opération, consommé une fois, jamais persisté ni transmis au proxy.

### Password Vault

`GET /vault/v1/shadow-policy/{account_id}` — lecture runtime, appelant mTLS `session-broker` uniquement — réponse :

```json
{
  "account_id": "…",
  "enabled": false,
  "consent_required": true,
  "default_duration_minutes": 30,
  "max_duration_minutes": 60,
  "takeover_max_minutes": 15
}
```

Le Vault possède la politique de compte. L'administrateur la lit et la modifie via `GET/PUT /vault/v1/accounts/{account_id}/shadow-policy` via Gateway, sous `vault:account-admin:{account_id}` et l’action `vault:account:shadow-policy` ; GET est Gateway-only et le Vault émet `vault.shadow_policy_set` avant persistance lors d’un PUT. Le Broker reste l'autorité sur le droit d'observer et le cycle de vie. Politique absente = valeurs strictes (`enabled=false`, `consent_required=true`, `default_duration_minutes=30`, plafond 60). Toute durée invalide ou supérieure à 60 est une erreur de dépendance et bloque la demande. `takeover_max_minutes` (1 à 15, ADR-0206) borne une prise en main ; absent, il bloque toute prise en main sans gêner l'observation.

### RDP/VNC Proxy

- `POST /internal/v1/shadow/capabilities` (Broker → proxy, mTLS / `CreateShadowAttachment`) : enregistre une capacité aléatoire one-shot liée à `session_id`, `request_id`, `observer_user_id`, `protocol` et `expires_at`. Aucun `EstablishSession`, aucun scope Vault, aucune résolution de cible.
- `POST /internal/v1/shadow/notice` (`NotifyShadowRequester`, Broker → proxy, mTLS) : publie demande, début, refus, fin ou révocation sur le flux écran déjà ouvert par le demandeur ; aucun nouveau canal réseau ou d’entrée n’est créé.
- `POST /sessions/{session_id}/shadow-ended` (`ReportShadowEnded`, proxy → Broker, HTTP/JSON sous mTLS) : callback idempotent après fermeture effective, portant uniquement `request_id` et un `reason_code` borné. La réponse renvoie les secondes consommées et le dépassement calculés par le Broker ; une répétition retourne les mêmes valeurs sans double comptabilisation. Le Broker calcule le temps consommé depuis `active_since` avec son horloge locale ; aucune durée déclarée par le proxy n'est acceptée. Seul le SAN SPIFFE du proxy graphique est admis ; `actor_user_id` doit rester vide.
- `GET /internal/v1/shadow` (Gateway → proxy, WebSocket HTTP sous mTLS, sous-protocole `openbastion.shadow.v1`) : consomme atomiquement la capacité. Le proxy confirme `attached` puis émet `HELLO` assaini, dernière keyframe acquittée et deltas suivants.
- Toute trame client autre qu'un contrôle de fermeture est refusée et ferme le seul rattachement. Aucun octet n'est remis à `ScreenSession.Input`. Le proxy n'accepte ni clavier, souris, clipboard, paste, resize, commandes, ni transfert de fichier.
- Les messages d'écran proviennent du hub du flux RDP/VNC actif, après acquittement Video Recorder. Chaque abonné possède une file bornée indépendante ; dépassement, lenteur ou erreur coupe l'observateur seul.
- Le proxy acquitte `session.shadow_started` à l'Audit Service avant `attached`, HELLO ou toute image. Audit ou recorder indisponible : aucune image, capacité consommée/révoquée et observation terminée. À la fin, le proxy confirme la fermeture au Broker ; celui-ci calcule la durée depuis `active_since`, écrit `session.shadow_ended` avec l'éventuel dépassement, puis finalise le budget. Si l'audit est indisponible, l'observation est déjà fermée et le Broker conserve une dette durable de livraison, sans toucher à la session cible.

### Audit Service

Événements signés : `session.shadow_requested`, `session.shadow_decision`, `session.shadow_started`, `session.shadow_ended`, `session.shadow_refused`. L'acteur est l'observateur pour demande/début/fin et le demandeur pour consentement/refus. Détails bornés : `session_id`, `request_id`, `observer_user_id`, `requester_user_id`, `protocol`, `decision`/`reason_code`, `duration_seconds`, `overrun_seconds`, `ticket_reference` et `justification_sha256` (empreinte SHA-256, pas le texte complet). La justification et la référence de ticket ne doivent jamais contenir de secret ; le contenu d'écran, les preuves MFA, la capacité et les données de cible sont interdits dans l'audit. Le début est acquitté par le proxy avant toute image ; la fin est émise par le Broker après fermeture effective, avec durée mesurée par son horloge serveur. Les demandes/décisions sont auditées avant la transition qui les rend effectives.

## Codes d'erreur internes et publics

| Condition | HTTP | Comportement |
|---|---:|---|
| Corps ou preuve invalide | 400 | Aucune mutation ; challenge non consommé sauf tentative MFA explicitement vérifiée par Authentication. |
| Identité absente / MFA invalide | 401 | Pas de capacité ; réponse générique. |
| Droit `session:observe` absent, auto-observation, mauvais décideur | 403 | Refus audité selon budget ; ne révèle pas l'existence d'une session à un tiers. |
| Session/demande introuvable | 404 | Ne révèle pas l'existence à un appelant non autorisé. |
| Session inactive, demande déjà décidée, observation concurrente, budget épuisé | 409 | Pas de capacité émise. |
| Budget d'actions ou limite de débit dépassé | 429 | `Retry-After`, aucun traitement aval. |
| Authorization, MFA, Vault, proxy, recorder, audit ou stockage indisponible | 503 | Fail-closed, aucun ticket/capacité/image ; cause uniquement dans le journal interne. |

## Contrats de transport et sécurité

- WebSocket public même origine uniquement, bearer token exigé pour créer le ticket d'attachement, cookie `ob_shadow_attach` HttpOnly, Secure en TLS, SameSite=Strict, Path limité à `/sessions/{session_id}/shadow`, TTL ≤ 30 s. Le ticket proxy reste en mémoire côté Gateway ; ni query string ni sous-protocole ni corps public.
- Le cookie et l'attachement sont liés à l'utilisateur authentifié, à la session, à la demande, au protocole et à un identifiant d'attachement ; consommation atomique et one-shot.
- Le Gateway ne relaie que les frames proxy → navigateur. Les messages navigateur → proxy sont rejetés par défaut ; seul un contrôle de fermeture est toléré. Le sous-protocole Shadow n'est pas le protocole interactif `openbastion.screen.v1`.
- La Gateway applique la même politique d'origine que le flux écran et ne permet jamais un accès réseau direct au proxy depuis le navigateur.
- Pas de cache : `Cache-Control: no-store`; tickets, cookies, challenges, grants et preuves exclus des logs, métriques à labels et traces.

## Interfaces Go (ports applicatifs, proposition)

Les interfaces vivent dans les couches `application` du Session Broker ; les adaptateurs HTTP/mTLS sont dans `infrastructure`. Les types de domaine ne dépendent ni de `net/http`, ni de PostgreSQL, ni des clients.

```go
type ShadowEndResult struct { ConsumedSeconds int; OverrunSeconds int }
type ShadowLeaseRef struct { SessionID, RequestID string }

type ShadowRepository interface {
    CreateShadowRequest(ctx context.Context, request *ShadowRequest) error
    GetShadowRequest(ctx context.Context, sessionID, requestID string) (*ShadowRequest, *ShadowBudget, error)
    CurrentShadowRequest(ctx context.Context, sessionID string) (*ShadowRequest, *ShadowBudget, error)
    DecideShadowRequest(ctx context.Context, sessionID, requestID, requesterID, decision string, at time.Time) (bool, error)
    MarkShadowNotificationDelivered(ctx context.Context, sessionID, requestID string, at time.Time) (bool, error)
    ReserveShadowBudget(ctx context.Context, sessionID, requestID string, seconds int, at time.Time) (*ShadowBudget, error)
    StartShadowObservation(ctx context.Context, sessionID, requestID, leaseID string, observationDeadline, at time.Time) (bool, error)
    ListActiveShadowLeases(ctx context.Context, afterSessionID, afterRequestID string, limit int) ([]ShadowLeaseRef, error)
    EndShadowObservation(ctx context.Context, sessionID, requestID, terminalStatus, reasonCode string, at time.Time) (ShadowEndResult, bool, error)
    ReleaseShadowReservation(ctx context.Context, sessionID, requestID string) (bool, error)
}

type ShadowAuthorization interface {
    CheckObserve(ctx context.Context, actorID string, roles []string, accountID string) (bool, error)
}
type ShadowStepUp interface {
    Start(ctx context.Context, binding ShadowMFABinding) (ShadowMFAChallenge, error)
    Verify(ctx context.Context, binding ShadowMFABinding, proof ShadowMFAProof) (ShadowMFAGrant, error)
    Consume(ctx context.Context, binding ShadowMFABinding, grant string) error
}
type ShadowPolicyReader interface {
    GetShadowPolicy(ctx context.Context, accountID string) (ShadowPolicy, error)
}
type ShadowProxy interface {
    IssueShadowCapability(ctx context.Context, grant ShadowProxyGrant) (ShadowProxyCapability, error)
    RevokeShadowCapability(ctx context.Context, sessionID, requestID string) error
    NotifyRequester(ctx context.Context, notice ShadowNotice) error
}
type ShadowAuditor interface {
    EmitShadowEvent(ctx context.Context, event ShadowAuditEvent) error
}
```

`ReserveShadowBudget`, `StartShadowObservation`, `EndShadowObservation` et `ReleaseShadowReservation` doivent être atomiques côté PostgreSQL et sérialisés par `session_id`, y compris entre réplicas. Chaque mutation recalcule le digest canonique de la demande courante et du budget, met à jour `sessions.shadow_request_id` / `sessions.shadow_state_digest` dans la même transaction, signe la nouvelle révision via l'extension optionnelle ADR-0116, puis atteste la tête auprès de l'Audit Service. Chaque lecture utilisée pour une décision recalcule et compare le digest à la ligne `sessions` vérifiée ; aucune projection Shadow seule ne peut autoriser une observation. `CreateShadowRequest` doit refuser une deuxième demande active/pending pour la même session. Le proxy est l'autorité de fermeture effective du flux ; le Broker conserve l'état métier et le budget, mesure la durée depuis son horloge locale et réconcilie les callbacks via événements durables.

## Configuration Vault et autorité

- Lecture runtime Broker : `GET /vault/v1/shadow-policy/{account_id}` via le service `VaultShadowPolicy`, appelant mTLS `session-broker` uniquement.
- Administration : `GET/PUT /vault/accounts/{accountId}/shadow-policy` via Gateway et `VaultAccountAdmin.GetShadowPolicy` / `SetShadowPolicy`, permission `vault:account-admin:{accountId}` + action `vault:account:shadow-policy`. Le Vault écrit `vault.shadow_policy_set` avant la mise à jour.
- `enabled=false` par défaut. `consent_required=true` par défaut. `default_duration_minutes` est configurable entre 1 et 60 (défaut 30) ; `max_duration_minutes=60` est constant, non modifiable.

## Séquence normative

1. L'observateur demande le step-up ; Broker relit et atteste la session, vérifie protocole et propriétaire, puis Authorization et MFA binding.
2. L'observateur soumet MFA + justification + ticket + durée ; Broker vérifie/consomme le grant, lit la politique Vault, réserve le budget et écrit `shadow_requested` avant de créer l'état en attente/autorisé.
3. En mode consentement, le proxy publie une demande non masquable sur le canal de la session existante ; le demandeur approuve/refuse depuis le portail. En mode notification seule, la bannière est publiée avant l'attachement.
4. À l'approbation, la transaction qui change l'état doit `shadow_decision` au journal (`session_shadow_audit_outbox`) : de deux réponses simultanées, une seule compte et une seule est écrite. Avant toute capacité, le Broker fait écrire tout ce qui est dû pour la session, ou refuse (`503`). Le Gateway demande une capacité one-shot au Broker et la garde côté serveur.
5. Le Gateway ouvre le WebSocket privé vers le proxy. Le proxy consomme la capacité, réserve le slot d'observation, acquitte `shadow_started`, puis seulement envoie HELLO et les frames déjà acquittées par le Recorder.
6. Expiration, révocation, fin de session, perte du flux/recorder ou fermeture de socket terminent l'observation. Le proxy ferme l'abonné avant d'écrire/mettre en dette `shadow_ended`; la session du demandeur reste active sauf sa propre fin ou perte du pipeline d'enregistrement normal.

## Points de validation avant implémentation

- La notification/bannière du demandeur doit être visible aussi avec un client RDP/VNC natif. Un client natif ne comprend pas le sous-protocole WebSocket Shadow : le proxy doit prouver l'overlay dans le flux protocolaire existant ou utiliser un canal de notification déjà authentifié, sans créer de voie d'entrée. Ce point est un critère bloquant des tests réels RDP/VNC.
- La durée consommée doit être calculée côté serveur et conservée après redémarrage/reconnexion ; le plafond de 3 600 secondes est commun à toutes les demandes et à tous les observateurs d'une session cible.
- Le budget est réservé atomiquement avant émission de capacité ; une capacité non consommée libère sa réservation sans créditer de temps consommé.
- La fermeture du proxy et la fin d'audit doivent être réconciliables après crash sans maintenir une observation active non attestée.
- Le format de capacité interne doit être un token aléatoire opaque (hash persisté), jamais un JWT autonome contenant les autorisations.

## Proxy RDP/VNC — capability et flux observateur

Ces routes sont internes et protégées par mTLS. Le ticket Proxy est une capacité serveur-à-serveur : il est retourné uniquement au Session Broker puis consommé par la Gateway lors du relais WebSocket. Il ne doit jamais être renvoyé au navigateur.

| Route interne | Appelant mTLS | Contrat | Effet |
|---|---|---|---|
| `POST /internal/v1/establish-shadow` | Session Broker (mTLS) | `{ session_id, request_id, ttl_seconds, lease_id, lease_ttl_seconds, observation_expires_at }` → `{ proxy_ticket, expires_at }` | Arme le flux existant et son lease local ; `lease_id` est opaque, `ttl_seconds` et `lease_ttl_seconds` sont bornés par le Broker à 15 s pour l'attachement initial (`lease_ttl_seconds` accepté par le Proxy entre 1 et 60 s) et l'échéance métier est absolue ; aucun codec ni target connection n'est créé. |
| `POST /internal/v1/renew-shadow` | Session Broker (mTLS) | `{ session_id, request_id, lease_id, lease_ttl_seconds, observation_expires_at }` → `{ lease_expires_at }` | Renouvelle uniquement le lease actif exact ; un lease expiré/révoqué/inconnu retourne 409 et ne peut pas être recréé. |
| `POST /internal/v1/revoke-shadow` | Session Broker (mTLS) | `{ session_id, request_id }` → `{ revoked_count }` | Révoque les tickets non consommés, retire le lease et ferme les abonnés de cette demande sans fermer la session principale. |
| `GET /internal/v1/shadow-screen` | API Gateway | `Authorization: Bearer <proxy_ticket>` + sous-protocole `openbastion.shadow.v1` | Consomme une fois le ticket et reçoit uniquement HELLO/frames/END depuis le hub de la session existante. |

Le hub est alimenté par le sink de la session principale après l'acquittement durable du Video Recorder. Il ne crée aucune connexion cible et ne lit aucun secret. Il ne diffuse que HELLO, keyframes, deltas et END ; les messages clipboard, paste et input sont exclus. Le HELLO observateur retire `PasteKey`, désactive les capacités clipboard et resize. Toute trame entrante du WebSocket Shadow entraîne une fermeture `PolicyViolation` ; aucun `ReceiveInput` n'est raccordé à ce flux.

Le hub ne conserve un keyframe et au plus 32 deltas (4 MiB de deltas) que lorsqu'une demande Shadow est armée. Un abonné lent est resynchronisé au prochain keyframe ; sa file est bornée et n'exerce aucune backpressure sur le demandeur ou le flux cible. Une seule connexion observateur est admise par demande. Le proxy émet END lors d'une révocation ou de la fin de la session.

Le Session Broker appelle maintenant `establish-shadow` sur le propriétaire Proxy déterministe de la session, acquitte `session.shadow_started`, active le budget et retourne la capacité proxy uniquement à la Gateway. La Gateway doit encore convertir cette capacité en ticket applicatif one-shot et implémenter son relais WebSocket vers `shadow-screen`.


## Gateway publique — ticket applicatif et relais

- `POST /sessions/{session_id}/shadow-attach-ticket` est authentifié par JWT. La Gateway appelle le Broker en mTLS, conserve `proxy_ticket` et `proxy_endpoint` côté serveur, puis retourne uniquement un ticket applicatif one-shot et pose le cookie `ob_shadow_attach` (`HttpOnly`, `Secure`, `SameSite=Strict`, chemin limité à `/sessions/{session_id}/shadow`).
- `GET /sessions/{session_id}/shadow` accepte le cookie et exige un premier message WebSocket texte `{ "ticket": "<app-ticket>" }`. Le ticket applicatif est consommé une seule fois ; il n'est jamais placé dans l'URL.
- La Gateway ouvre elle-même le WebSocket mTLS vers Proxy et relaie uniquement HELLO, keyframes, deltas et END. Elle refuse tout message navigateur après le ticket initial et valide une seconde fois le protocole, le session ID et l'absence de capacité clipboard/paste/resize dans HELLO.
- Le navigateur ne reçoit jamais `proxy_ticket` ni `proxy_endpoint`.

**Limitation opérationnelle actuelle :** le registre de tickets Gateway est process-local, comme le registre d'attachement écran existant. `WEB_SHADOW_ATTACH_STORE` est désactivé par défaut ; `memory` est accepté uniquement en test/développement. Le mode `redis` échoue explicitement tant que le store partagé Shadow n'est pas livré. Ne pas activer Shadow en production multi-réplique avant cette étape HA.


## Stockage HA des tickets applicatifs Gateway

Le mode `WEB_SHADOW_ATTACH_STORE=redis` est le seul mode autorisé pour un déploiement multi-réplique. Le registre Redis Shadow est isolé du registre SSH : ACL `openbastion-shadow`, namespace `openbastion:gateway:shadow-attach`, mot de passe et clé AES-256-GCM dédiés (`SHADOW_ATTACH_REDIS_*`). Les données Redis ne contiennent que les SHA-256 du cookie et du ticket applicatifs ainsi que la capacité Proxy chiffrée par AES-256-GCM ; les clés sont hachées par session et les opérations multi-réplicas sont atomiques via Lua. Les tickets sont à usage unique, l'exclusion d'un second observateur actif est atomique et la limite d'upgrade WebSocket est partagée entre réplicas.

La connexion Redis exige TLS 1.3, validation du nom serveur, CA de confiance, certificat client, ACL dédiée et pré-vol Lua. Une panne Redis, un refus ACL ou une incompatibilité de version empêche l'émission ou la consommation du ticket ; aucun repli mémoire n'est permis en production. `memory` reste réservé aux tests et au développement. Le profil Docker Compose mono-hôte n'est pas une haute disponibilité Redis : un déploiement HA doit fournir un endpoint Redis hautement disponible avec persistance/continuité conformes à sa politique opérationnelle et les mêmes contrôles TLS, ACL et namespace.


## Fermeture Proxy → Session Broker et réconciliation de deadline

- `POST /internal/v1/shadow-ended` — route privée du Session Broker, mTLS réservé à `rdp-vnc-proxy` ; corps strict `{session_id, request_id, reason_code}` ; réponse `{changed, consumedSeconds, overrunSeconds}`.

Après consommation du ticket Proxy et à la fermeture du WebSocket Shadow, le RDP/VNC Proxy appelle `POST /internal/v1/shadow-ended` sur le Session Broker en mTLS. L'appelant autorisé est exclusivement `rdp-vnc-proxy`. Le corps strict contient `session_id`, `request_id` et `reason_code=observer_closed` ; aucun acteur, timestamp ou champ de durée n'est accepté. Le Proxy réessaie les erreurs transitoires avec un backoff borné. Le Broker calcule la durée avec son horloge, ferme la demande et écrit `session.shadow_ended` dans `session_shadow_audit_outbox` dans la même transaction.

Le callback n'est pas l'unique mécanisme de terminaison : un réconciliateur du Broker recherche toutes les deux secondes les observations encore `active` dont `observation_expires_at` est dépassé. Il les termine avec `reason_code=observation_deadline` et crée la même obligation d'audit durable. Ce chemin couvre les tickets jamais consommés, les callbacks perdus lors d'un redémarrage Proxy et les pannes réseau prolongées. La transition est idempotente et protégée par l'attestation HMAC de la session ; plusieurs réplicas Broker peuvent réconcilier simultanément sans double comptabilisation.


## Mode notification-only

Quand la politique du compte autorise explicitement `consent_required=false`, la demande reste `notification_required`. Le User Portal lit la demande courante via GET `/sessions/{session_id}/shadow-requests` et affiche une bannière persistante non dismissible au demandeur. Après rendu, le portail appelle POST `/sessions/{session_id}/shadow-requests/{request_id}/notification-ack` ; la Gateway injecte le callerId depuis le JWT vérifié, et le Broker vérifie que l'appelant est le demandeur, que la politique autorise toujours ce mode et que la demande est encore `notification_required`. La transition signée vers `approved` doit l'événement `session.shadow_notification_acknowledged` au journal, dans la même transaction ; une bannière déjà confirmée rend `changed: false`, sans second événement. Cette confirmation prouve le rendu de la bannière, elle ne constitue pas un consentement explicite. Le démarrage de l'observation reste impossible avant cet accusé, et tant que l'Audit ne l'a pas écrit.

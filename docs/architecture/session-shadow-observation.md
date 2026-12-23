# Session Shadow — architecture d'implémentation (ADR-0205)

**Statut :** contrat d'implémentation initial, aligné sur l'ADR-0205 accepté le 15 décembre 2026.

## Périmètre du premier incrément

- Protocoles : RDP et VNC uniquement. SSH est explicitement reporté à un incrément ultérieur.
- Un observateur supplémentaire, en lecture seule, sur une session graphique active et déjà enregistrée.
- Aucun second `EstablishSession`, aucun nouveau scope Vault et aucune nouvelle connexion à la cible.
- Le demandeur conserve son canal interactif normal. L'observateur ne reçoit ni entrée clavier/souris, ni presse-papiers, ni clé de collage de secret, ni droit de redimensionnement.
- La fonctionnalité reste désactivée par défaut. Aucune action UI n'est affichée tant que le serveur ne confirme pas la disponibilité effective.

## Autorités et responsabilités

| Composant | Responsabilité | Données interdites |
| --- | --- | --- |
| API Gateway | Identité vérifiée, routes publiques, cookies HttpOnly à usage unique, relais WebSocket même origine | Ticket proxy, scope Vault, secret cible |
| Session Broker | Vérification de session active et attestée, refus de l'auto-observation, Authorization, step-up MFA, justification/ticket, politique de consentement, durée et budget global | Credential cible, contenu des images |
| Password Vault | Politique Shadow par compte : désactivée par défaut, consentement requis, durée par défaut 30 min ; plafond dur 60 min non configurable | Décision d'autorisation de session |
| RDP/VNC Proxy | Hub de frames de la session existante, abonnement borné, refus de toute entrée observateur, audit avant première image et à la fin | Nouveau credential ou scope Vault pour l'observateur |
| Video Recorder | Source durable des frames déjà acquittées ; le flux Shadow ne contourne jamais l'enregistrement | Canal d'entrée observateur |
| Audit Service | Événements signés et corrélés : demande, refus/consentement, début et fin | Justification ou ticket contenant un secret |
| Admin UI / User Portal | Demande, consentement, bannière persistante et visualiseur read-only | Autorité d'accès ou horloge de durée |

## Contrôles d'autorisation

1. Le Broker relit la session depuis son stockage et vérifie son MAC, son attestation, son état `active`, son échéance et son protocole (`rdp` ou `vnc`).
2. L'observateur doit être différent de `RequestedBy`.
3. Authorization vérifie l'action dédiée `session:observe` sur la ressource `session-observe:account:{accountId}`. Les droits d'administration du compte ou de connexion ne valent pas droit d'observation.
4. Le step-up MFA est lié à `{actorUserId, sessionId, accountId, protocol, action=session:observe}`. Le grant MFA reste exclusivement dans le Broker et n'est jamais transmis au proxy ni au navigateur.
5. La justification et la référence de ticket sont obligatoires, bornées, et ne doivent contenir aucun secret.
6. Le Vault fournit la politique de compte. Le mode par défaut exige le consentement explicite du demandeur. Le mode notification seule doit être explicitement activé par un administrateur autorisé ; la bannière reste obligatoire et non masquable.
7. Les décisions et changements de statut sont atomiques. Une requête expirée, refusée, déjà consommée ou associée à une session terminée ne peut pas produire de ticket d'observation.

## Durée et budget anti-contournement

- Durée par défaut : 30 minutes. Durée de politique : 1 à 60 minutes.
- Plafond absolu : 60 minutes cumulées par session cible, tous observateurs, demandes, reconnexions et prolongations confondus.
- Le budget est conservé côté serveur et persisté ; une reconnexion ne le remet jamais à zéro.
- La durée réellement consommée est calculée par horloge serveur monotone/UTC contrôlée côté service, jamais par le navigateur.
- Une prolongation exige une nouvelle demande, un nouveau step-up MFA, une nouvelle vérification Authorization et la politique de consentement applicable. Elle ne peut excéder le budget restant.
- Une seule observation active par session cible dans le premier incrément. Cette règle évite les courses de budget et les ambiguïtés de consentement.

## Flux de données

```mermaid
sequenceDiagram
    participant A as Admin UI
    participant G as API Gateway
    participant B as Session Broker
    participant Z as Authorization
    participant M as Authentication / MFA
    participant V as Password Vault
    participant P as RDP/VNC Proxy
    participant U as User Portal
    participant R as Video Recorder
    participant AU as Audit Service

    A->>G: demande Shadow (motif, ticket, durée)
    G->>B: identité vérifiée + rôles + demande
    B->>B: relire session attestée/active, interdire auto-observation
    B->>Z: session:observe sur compte
    Z-->>B: décision
    B->>M: démarrer/vérifier step-up lié à la session
    M-->>B: grant MFA interne
    B->>V: lire politique Shadow du compte
    V-->>B: consentement requis par défaut / durée
    B->>P: notifier le demandeur sur le flux existant
    P-->>U: demande de consentement ou notification visible
    U->>G: décision explicite (si consentement requis)
    G->>B: décision avec identité vérifiée du demandeur
    B->>AU: audit de la décision (fail-closed)
    B->>P: émettre capacité observateur à usage unique
    A->>G: attachement WebSocket Shadow
    G->>P: attachement proxy privé sous mTLS
    P->>AU: session.shadow_started (avant HELLO/première image)
    P->>A: HELLO read-only + keyframe déjà acquittée
    P->>A: frames acquittées suivantes
    P->>R: enregistrement normal inchangé
    P->>B: ReportShadowEnded (fermeture confirmée, sans durée déclarée)
    B->>AU: session.shadow_ended (durée calculée depuis active_since par l'horloge du Broker)
```

## Hub de frames côté proxy

- Le flux principal reste la seule session de protocole ouverte vers la cible.
- Le proxy publie vers le hub uniquement les messages de session déjà admis par le pipeline d'enregistrement : HELLO, keyframe, deltas, END. Les frames ne sont jamais montrées à l'observateur avant l'acquittement durable du Video Recorder.
- Le hub conserve un snapshot borné : dernière keyframe et deltas suivants, afin qu'un observateur puisse initialiser son écran sans ouvrir une seconde connexion cible.
- Chaque abonné a sa propre file bornée. Une file pleine, un abonné lent ou une erreur d'écriture coupe uniquement cet observateur ; aucune écriture observateur ne bloque le demandeur, le codec ou l'enregistrement.
- Un nouvel abonné reçoit un HELLO assaini : aucun `PasteKey`, aucun droit clipboard, aucune capacité de resize. Il reçoit ensuite une keyframe valide et les deltas dans l'ordre. Le HELLO est tenu hors de la file : une keyframe, une révocation ou une fin vident la file avant la première écriture sans l'emporter, et la Gateway refuse un flux qui ne commence pas par lui.
- Le canal observateur est un sous-protocole distinct. Toute trame client autre qu'un contrôle de fermeture est refusée et ferme l'attachement. Aucun octet n'est transmis à `ScreenSession.Input`.
- La perte de l'audit, de l'enregistrement ou du flux principal ferme tous les abonnements Shadow, mais ne provoque pas de fermeture artificielle de la session du demandeur au seul motif qu'un observateur est lent.

## Contrats interservices à ajouter

### Gateway → Session Broker

- `POST /sessions/{sessionId}/shadow-step-up` : démarre le challenge MFA, sans champ contrôlé par le client.
- `POST /sessions/{sessionId}/shadow-requests` : vérifie la preuve MFA, la justification, la référence de ticket et la durée ; crée une demande en attente ou un statut de notification selon la politique.
- `GET /sessions/{sessionId}/shadow-requests` : lecture bornée de la demande courante par le demandeur ou l'observateur concerné (`request: null` si absente).
- `GET /sessions/{sessionId}/shadow-availability` : projection `available` calculée par le Broker après vérification de la session attestée/active, du protocole, de la politique, de l'autorisation `session:observe` et du budget restant. La Gateway injecte l'identité et les rôles ; une erreur de dépendance ne doit jamais être convertie en disponibilité. L'Admin UI masque l'action tant que `available` n'est pas explicitement `true`.
- `POST /sessions/{sessionId}/shadow-requests/{requestId}/decision` : consentement/refus du seul demandeur, vérifié par le Gateway.
- `POST /sessions/{sessionId}/shadow-requests/{requestId}/end` : fin par l'observateur ou révocation par le demandeur ; une autorité tierce doit avoir le droit dédié `session:observe:revoke`. L'identité et les rôles viennent du JWT vérifié ; le motif de fin est déterminé côté Broker, jamais fourni par le navigateur.
- `POST /sessions/{sessionId}/shadow-attach-ticket` : émet une capacité proxy éphémère après autorisation finale ; la Gateway la conserve côté serveur et ne retourne qu'un ticket applicatif one-shot lié à un cookie HttpOnly.

### Session Broker → Authorization / Authentication / Vault / Proxy

- Authorization : `CheckAccess(actorRoles, "session-observe:account:" + accountId, "session:observe")`.
- Authentication : `Start`, `Verify`, puis `Consume` d'un grant MFA lié à `session:observe` et à la session précise.
- Vault : lecture de la politique Shadow par compte (`enabled=false`, consentement requis, durée par défaut 30 minutes) ; l'administration la configure via `PUT /vault/accounts/{accountId}/shadow-policy`, audit `vault.shadow_policy_set`. Le plafond cumulé de 60 minutes est dur et non configurable.
- Proxy : création d'une capacité observer one-shot et notification du demandeur sur le flux principal ; aucune invocation de `EstablishSession` et aucun scope Vault.

### Proxy → Audit Service

- `session.shadow_started` est acquitté avant HELLO et avant la première image.
- Le proxy confirme la fermeture au Broker ; celui-ci calcule la durée avec son horloge serveur, persiste le résultat par demande pour rendre le callback idempotent, et émet `session.shadow_ended` à la fermeture, à l'expiration, à la révocation ou à la perte d'une dépendance requise.
- Les détails bornés corrèlent `sessionId`, `observerUserId`, `requesterUserId`, `requestId`, `protocol`, `reason` et `ticketReference`. Aucun contenu d'écran, secret ou contenu de presse-papiers n'est ajouté aux événements.

## Modèle de persistance à implémenter

- Politique compte : `shadow_enabled BOOLEAN NOT NULL DEFAULT FALSE`, `shadow_consent_required BOOLEAN NOT NULL DEFAULT TRUE`, `shadow_duration_minutes SMALLINT NOT NULL DEFAULT 30`, contrainte `1 <= duration <= 60`.
- Demande Shadow : identifiant opaque, session, observateur, demandeur, compte, protocole, mode de consentement, motif, référence de ticket, durée demandée, statut, dates de demande/expiration/décision/fin et révision.
- Budget par session : secondes consommées, réservation de capacité, début actif éventuel, demande courante et verrou/version pour garantir une seule observation et un plafond atomique de 3 600 secondes.
- Les transitions de demande et de budget doivent être transactionnelles ; les événements d'audit précèdent toute capacité d'accès ou toute image.

## Découpage d'implémentation

1. **Contrats et persistance** : modèle de domaine, migration Vault + Broker, OpenAPI, ports application, tests des règles de budget et des transitions atomiques.
2. **Autorisation et consentement** : action Authorization dédiée, step-up MFA, politique Vault, API demande/décision et audit fail-closed.
3. **Proxy** : hub de frames borné, capacité one-shot, sous-protocole Shadow distinct, audit avant la première image et refus absolu des entrées.
4. **Gateway et interfaces** : cookies/relay, panneau d'observation intégré à la page Admin UI de détail de session (sans route de navigation parallèle), viewer read-only, consentement et bannière non masquable User Portal, FR/EN.
5. **Preuves de bout en bout** : RDP et VNC réels, consentement et notification, MFA, audit indisponible, enregistrement indisponible, expiration, révocation, slow consumer, reconnect budget, fuzz et `-race`.

## Critères de sécurité bloquants

- Aucune nouvelle connexion cible et aucun nouveau scope Vault.
- Aucune entrée observateur ne peut atteindre `ScreenSession.Input`, même si le client forge une trame clavier, souris, clipboard, paste ou resize.
- Aucune image n'est envoyée avant l'acquittement de `session.shadow_started`.
- Aucune image n'est envoyée avant l'acquittement durable du Video Recorder.
- L'observateur ne reçoit pas la clé de collage, les capacités clipboard ou resize.
- L'échec d'audit refuse le démarrage ou termine uniquement l'observation ; l'échec du flux d'enregistrement met fin à l'observation.
- Le demandeur conserve son contrôle ; un observateur lent ne bloque jamais sa session.
- Consentement par défaut, notification seule uniquement sur politique explicite, bannière non masquable dans les deux cas.
- Plafond de 60 minutes non contournable par reconnexion ou demandes successives.


### RDP/VNC Proxy routing

The Session Broker's protocol router maps both `rdp` and `vnc` to the same configured `RDP_VNC_PROXY_URLS` pool. The protocol remains explicit in session policy and audit metadata; the shared fleet is a transport implementation detail. SSH remains on its independent pool.

## Preuves d'intégration ADR-0205

Les parcours de bout en bout sont maintenus dans `test/integration/screen_rdp_shadow_flow_test.go` :

- `TestScreenFlow_RDPShadowObservationIsReadOnlyAndDoesNotOwnTheTarget` : parcours RDP avec cible FreeRDP réelle, Video Recorder PostgreSQL, identités distinctes, step-up MFA, consentement, ticket/cookie à usage unique, refus des entrées observateur et callback de fermeture.
- `TestScreenFlow_VNCShadowObservationIsReadOnlyAndDoesNotOwnTheTarget` : parcours VNC avec services réels, cible RFB de test et Video Recorder PostgreSQL ; vérifie qu'une seule connexion cible est ouverte, qu'une entrée clavier forgée par l'observateur est rejetée, que l'entrée du demandeur continue de fonctionner et que la fermeture termine la demande Shadow.

Le parcours VNC est exécuté par la suite d'intégration PostgreSQL (`go test ./test/integration/...`). Le test ciblé VNC a été exécuté localement avec PostgreSQL et `-race`.

## Lease Proxy renouvelable — contrat de résilience

Le ticket one-shot d'attachement ne constitue pas un mécanisme de durée de vie : une fois consommé, son expiration ne ferme pas un WebSocket observateur déjà établi. Le Proxy doit donc appliquer un lease indépendant à chaque observation active.

### Paramètres et autorité

- Durée nominale du lease Proxy : **15 secondes** ; renouvellement Broker toutes les **5 secondes**. Ces valeurs sont des constantes de protocole initiales, pas des limites métier.
- L'échéance absolue reste `ObservationExpiresAt`, persistée par le Broker. Un renouvellement ne peut jamais la dépasser ni augmenter le budget cumulé.
- Le Proxy utilise son horloge monotone pour mesurer le délai local. Le Broker utilise son horloge serveur pour décider si une observation est encore active et renouvelable.
- L'absence de renouvellement valide pendant 15 secondes ferme le WebSocket Shadow, retire l'abonné du hub et déclenche `ReportShadowEnded(reason=lease_expired)`. Elle ne ferme jamais le flux principal du demandeur.
- La perte de connectivité Broker/Proxy doit donc borner la persistance d'un observateur isolé à la durée du lease, sans dépendre du callback de fermeture.

### Identité et transitions

- Chaque attachement reçoit un `lease_id` aléatoire, opaque et distinct du ticket navigateur et du ticket proxy one-shot. Le Broker le persiste avec la demande active ; il n'est jamais fourni par le navigateur.
- Le renouvellement mTLS identifie exactement `{session_id, request_id, lease_id}` et demande une nouvelle échéance locale, plafonnée à `min(now_proxy + 15s, ObservationExpiresAt)`.
- Un renouvellement est idempotent pour le même lease. Un lease inconnu, expiré, révoqué ou associé à une autre demande est refusé ; un renouvellement ne peut jamais recréer un lease supprimé.
- La révocation installe un état terminal/tombstone pour ce `lease_id` avant de répondre au Broker. Tout renouvellement concurrent ou retardé est rejeté. Une nouvelle observation exige une nouvelle demande et un nouveau `lease_id`.
- Le Proxy ferme l'observateur à l'expiration locale même si le Broker est arrêté, partitionné ou incapable de recevoir le callback. Le callback améliore l'audit et la comptabilisation, mais ne conditionne pas la fermeture physique.

### Renouvellement distribué et échecs

- Chaque Broker peut découvrir les observations actives persistées et tenter leur renouvellement auprès du propriétaire Proxy déterministe. Les renouvellements sont idempotents ; ils ne changent ni le statut métier ni le budget.
- Seul le propriétaire Proxy de la session peut renouveler le lease. Aucun fallback vers un autre Proxy et aucune reconnexion à la cible ne sont permis.
- Une réponse Proxy négative ou une échéance métier atteinte met fin au renouvellement. Une erreur réseau n'est jamais interprétée comme un renouvellement réussi : le Proxy expire de lui-même au plus tard à la fin du lease courant.
- La révocation et le renouvellement doivent être sérialisés par le Proxy pour empêcher qu'un heartbeat retardé ne réactive une observation révoquée. Les callbacks et transitions Broker restent idempotents.

### Implémentation du lease (incrément technique)

Le contrat est raccordé au chemin d'exécution RDP/VNC :

- Le Broker génère un identifiant opaque `lease_` + 256 bits aléatoires et le persiste dans `session_shadow_requests.lease_id` avec la projection Shadow signée liée à la session. Le digest historique reste inchangé pour les lignes sans lease afin de permettre le déploiement progressif.
- `POST /internal/v1/establish-shadow` reçoit l'identité du lease, le TTL local et l'échéance métier ; le Proxy arme son `ShadowObserverHub` avec un timer local. Le ticket one-shot et le lease initial ont tous deux un TTL de 15 secondes : une capacité d'attachement ne survit pas au lease qui la protège.
- `POST /internal/v1/renew-shadow` est réservé à l'identité mTLS `session-broker`. Il ne renouvelle que le triplet exact session/demande/lease, uniquement après l'attachement effectif d'un WebSocket observateur, et retourne une échéance locale plafonnée par la deadline métier immuable enregistrée au premier armement. Un ticket non consommé expire donc sans être maintenu artificiellement en vie.
- Le Broker découvre les observations actives persistées avec pagination keyset `(session_id, request_id)`, relit chaque projection via `GetShadowRequest` (vérification du digest signé), puis renouvelle auprès du propriétaire Proxy déterministe toutes les 5 secondes avec une concurrence bornée à 32 appels. Le parcours n'est pas limité à 500 observations ; un échec réseau n'est jamais compté comme un renouvellement.
- À l'expiration locale, le Proxy ferme les abonnés et envoie `ReportShadowEnded(reason=lease_expired)`. La révocation retire l'identité du lease avant de répondre ; un heartbeat retardé ne peut donc pas réactiver l'observation.

La migration `016_shadow_proxy_leases.sql` ajoute le stockage de l'identifiant opaque et son index unique. Les lignes actives historiques sans lease sont révoquées explicitement par le nouveau worker sur leur propriétaire Proxy déterministe, puis clôturées avec un événement d’audit `lease_migration` lorsque l’outbox est disponible.
Le protocole Broker/Proxy est volontairement fail-closed et non rétrocompatible pendant le déploiement : une ancienne version Broker ne fournit pas les champs de lease et une ancienne version Proxy ne sait pas les appliquer. La mise à niveau doit donc être coordonnée avec l'observation Shadow désactivée pendant la fenêtre de versions mixtes ; réactiver les demandes uniquement lorsque tous les Brokers et tous les RDP/VNC Proxies exposent les routes de lease.

### Couverture HA et courses ajoutée

Les tests automatisés couvrent désormais les propriétés suivantes :

- renouvellement et révocation concurrents sur le même hub ; après révocation, tout heartbeat est rejeté et le callback d'expiration ne se déclenche pas ;
- heartbeat retardé après redémarrage du Proxy : un hub neuf ne recrée jamais l'état du lease à partir de son identifiant ;
- deux instances Broker utilisant des configurations de pool ordonnées différemment renouvellent et révoquent auprès du même propriétaire Proxy déterministe ; une partition du propriétaire ne déclenche aucun fallback vers un autre Proxy ;
- un second Broker peut relire le lease persistant et renouveler le même identifiant sans créer une nouvelle attache ;
- le test PostgreSQL relit la projection active et son lease via un nouvel adaptateur Store, simulant le redémarrage du Broker.

Le parcours TigerVNC multi-réplicas ajoute également une preuve E2E dédiée : après avoir vérifié un renouvellement réel au-delà de 15 secondes, le test suspend les deux processus Broker, attend le `END shadow_lease_expired` du Proxy, vérifie que l'entrée du propriétaire atteint toujours X11, puis reprend les Brokers et réconcilie la révocation. Ce test requiert PostgreSQL 16 et le serveur TigerVNC du job CI ; il est compilé localement mais son exécution locale reste conditionnée à ces dépendances.

Ces tests unitaires et d'adaptateurs ne remplacent pas encore tous les scénarios de partition distribuée Audit/Recorder/Redis avec processus réels ; ces derniers restent des critères CI/E2E avant de sortir la PR du statut Draft.

### Preuves de sécurité obligatoires

- Un WebSocket observateur connecté est effectivement fermé après une partition Broker/Proxy et l'expiration du lease, sans callback requis.
- Un heartbeat valide prolonge le lease sans dépasser l'échéance métier ; un heartbeat absent ou en erreur ne le prolonge pas.
- Un heartbeat retardé après révocation ne réactive jamais le lease, y compris sous concurrence et après redémarrage du Broker.
- La révocation pendant une partition reste `pending` côté Broker jusqu'à confirmation ou constat d'expiration ; aucune réussite n'est annoncée prématurément.
- Le flux, les entrées et la connexion cible du demandeur restent inchangés pendant l'expiration ou la révocation du lease observateur.
- Les tests couvrent plusieurs réplicas Broker, le propriétaire Proxy déterministe, les courses renew/revoke, les horloges, les redémarrages et `-race`.

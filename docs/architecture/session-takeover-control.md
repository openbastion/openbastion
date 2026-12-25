# Prise en main de session — contrat inter-services ADR-0206

Ce document définit le contrat d'exécution entre le Session Broker, la Gateway, le proxy RDP/VNC,
le Video Recorder et le portail du demandeur. Il complète ADR-0206 et ADR-0205. La fonction est
désactivée par défaut ; §7 dit ce qui est prouvé.

## 1. Invariants de sécurité

1. Le Broker est l'autorité de décision. Le navigateur ne choisit jamais l'acteur, le propriétaire
   de session, le protocole, le mode effectif, le délai ou l'état actif.
2. Le proxy n'accepte les commandes de contrôle qu'en mTLS interne, liées à une session déjà
   établie et à son propriétaire déterministe. Aucun chemin de prise en main ne crée de connexion
   cible, de ticket de connexion ordinaire ou de portée Vault.
3. Le ticket de prise en main est opaque, à usage unique, lié à `session_id`, `request_id`,
   `admin_user_id`, `protocol`, `mode`, `lease_id` et à une échéance UTC. Il ne va jamais au
   navigateur ; la Gateway l'échange contre un ticket WebSocket de courte durée.
4. L'admission RDP/VNC porte le `requester_user_id` et `account_id` résolus par le Broker dans le
   ticket proxy à usage unique. Toute entrée est attribuée côté proxy à partir de cette identité
   pour le canal initial, ou du ticket d'attachement administrateur consommé pour le canal takeover.
   Les champs `actor_id` reçus du navigateur sont ignorés et refusés s'ils sont présents.
5. En mode `shared`, les entrées du demandeur et de l'administrateur sont admises et sérialisées
   par le proxy. En mode `exclusive`, les entrées du demandeur sont consommées mais jamais transmises
   à la cible. Les entrées administrateur sont limitées au clavier et au pointeur ; clipboard, paste,
   resize et autres canaux sont refusés. Chaque refus est audité (« Entrées refusées », section 4).
6. Seuls les événements clavier et pointeur pris en charge par l'adaptateur RDP/VNC sont admis.
   Les canaux secondaires (clipboard, audio, microphone, périphériques, impression, stockage,
   redirection de ports et canaux dynamiques non explicitement autorisés) ne sont jamais ouverts
   par la prise en main. Les politiques de session existantes restent applicables.
7. L'audit `session.takeover_started` est acquitté avant l'activation du lease proxy et avant la
   première entrée administrateur. Chaque événement d'entrée est durablement enregistré avec
   `actor_kind`, `actor_user_id`, `request_id` et un numéro de séquence monotone avant émission vers
   la cible. En cas d'indisponibilité d'Audit ou de Recorder, aucune entrée n'est délivrée.
8. La fin est une opération distribuée : le proxy coupe d'abord le canal administrateur et confirme
   la révocation ; le Broker clôt ensuite la projection signée et doit l'événement terminal dans la
   même transaction (§5, « Fin au journal »). Si
   l'accusé du proxy est absent, l'état n'est jamais présenté comme restitué ; le lease expire au
   plus tard à son échéance et la réconciliation réessaie la révocation.
9. Le plafond de 15 minutes est calculé par le Broker à partir de son horloge UTC et borné par la
   fin de la session. La politique du compte (`takeoverMaxMinutes`, 1 à 15) peut l'abaisser, jamais
   le relever : une demande plus longue est refusée avant de consommer la preuve MFA, et la politique
   est relue à l'ouverture, où le plus court des deux l'emporte. Sans ce maximum dans la réponse du
   Vault, aucune prise en main ne s'ouvre. L'abaisser n'écourte pas une prise en main déjà ouverte. Aucun renouvellement ne peut dépasser cette échéance. Une reprise multi-réplica
   relit la projection PostgreSQL signée avant toute action.
10. La bannière persistante du demandeur est alimentée par l'état confirmé du Broker. Elle n'est
    pas supprimable, masquable ou neutralisable par le client ; une fermeture de panneau ou une
    perte de WebSocket n'est pas une restitution.

## 2. Séquence de cycle de vie

```mermaid
sequenceDiagram
    autonumber
    actor Admin as Administrateur
    participant GW as Gateway
    participant Broker as Session Broker
    actor User as Demandeur
    participant Proxy as Proxy RDP/VNC
    participant Audit as Audit Service
    participant Recorder as Video Recorder

    Admin->>GW: demande + step-up MFA
    GW->>Broker: identité vérifiée, session, mode, motif, ticket
    Broker->>Audit: session.takeover_requested (ack)
    Broker->>Broker: persister la demande signée
    Broker-->>User: état pending_consent
    User->>GW: consentement explicite
    GW->>Broker: décision liée à l'identité du demandeur
    Broker->>Audit: session.takeover_started (ack préalable)
    Broker->>Proxy: armer lease et mode
    Proxy->>Recorder: événement d'état / segment attribué (ack)
    Proxy-->>Broker: lease confirmé
    Broker-->>GW: ticket admin à usage unique
    GW-->>Admin: WebSocket admin authentifié
    Admin->>Proxy: entrées clavier/pointeur
    Proxy->>Recorder: entrée + acteur (ack durable)
    Proxy->>Proxy: appliquer l'entrée à la cible
    Broker->>Proxy: révoquer à restitution / expiration / incident
    Proxy-->>Broker: canal admin coupé, demandeur rétabli
    Broker->>Broker: clore la projection et devoir session.takeover_ended (une transaction)
    Broker-->>User: état terminal confirmé
    Broker->>Audit: session.takeover_ended (passe suivante, jusqu'à l'ack)
```

Une politique `notification_only` remplace la décision de consentement par un accusé de livraison
serveur de la notification persistante. Elle ne permet jamais de supprimer la bannière.

## 3. Contrats Session Broker — Gateway

Les routes publiques restent sous `/api/v1/sessions/{sessionId}` et utilisent l'identité issue du
Bearer vérifié par la Gateway. Les champs `callerId` et `actorRoles` du corps ne sont pas une
source d'identité ; la Gateway les dérive du principal validé ou les retire avant appel interne.

| Opération | Route | Résultat contractuel |
|---|---|---|
| Step-up | `POST /takeover-step-up` | Défi MFA lié à `session:takeover`, session et compte |
| Demande | `POST /takeover-requests` | Demande persistée en `pending_consent` ou `notification_required` |
| État | `GET /takeover-requests` | Projection signée visible uniquement au demandeur et à l'administrateur concernés |
| Consentement | `POST /takeover-requests/{requestId}/decision` | `approve` ou `reject`, identité du demandeur vérifiée |
| Démarrage | `POST /takeover-requests/{requestId}/start` | Ticket d'attachement éphémère remis à la Gateway uniquement après confirmation proxy |
| Restitution | `POST /takeover-requests/{requestId}/restore` | Révocation proxy confirmée avant réponse `restored: true` |
| Événement proxy | `POST /internal/v1/takeover-ended` | Callback mTLS signé/logique, lié au lease et à la session |

Toutes les réponses sensibles portent `Cache-Control: no-store`. Les opérations de mutation sont
idempotentes par `request_id` + révision et refusent les transitions concurrentes obsolètes.

## 4. Contrat Session Broker — proxy RDP/VNC (mTLS)

| Opération interne | Contrat | Garantie |
|---|---|---|
| `POST /internal/v1/prepare-takeover` | session, request, protocole, admin, demandeur, mode, lease, deadline, TTL du ticket | Prépare un ticket opaque à usage unique ; aucun input n'est admis avant activation |
| `POST /internal/v1/activate-takeover` | session, request, lease | Active le mode après audit Broker ; le proxy borne le lease à la deadline reçue |
| `POST /internal/v1/revoke-takeover` | session, request, lease | Coupe l'attachement admin, injecte un `release-all` enregistré et attend son acquittement ; sinon révoque la session graphique entière |
| `GET /internal/v1/takeover-screen` | WebSocket, ticket opaque `Authorization: Bearer` | Attachement Gateway mTLS ; ticket consommé une fois ; le proxy relaie les images de la session existante |
| `POST /internal/v1/takeover-ended` (Broker) | session, request, lease, raison | Callback mTLS proxy ; le Broker vérifie le lease avant de clôturer sa projection |
| `POST /sessions/{session}/takeover-requests/{request}/attach` (Gateway) | identité issue du Bearer courant ; corps vide | Le Gateway démarre le lease auprès du Broker, conserve le ticket proxy chiffré dans un Redis dédié et renvoie un ticket navigateur distinct + cookie HttpOnly |
| `GET /sessions/{session}/takeover` (Gateway WebSocket) | cookie HttpOnly + premier message texte `{ticket}` | Consomme le ticket navigateur, ouvre le proxy par mTLS et ne relaie que clavier/pointeur/release-all |

Le proxy vérifie le certificat client et le rôle de service, la correspondance avec le propriétaire de
session et l'existence du flux graphique principal. Les commandes de contrôle sont bornées en taille,
fréquence, dimensions et séquence. Le proxy refuse toute commande si le Recorder ou l'audit ne peut
pas acquitter l'événement correspondant.

### Canal d'entrée

Le canal utilise les messages binaires `screenstream.InputEvent` existants (taille fixe et décodage
borné par le framebuffer courant), pas une enveloppe JSON fournie par le navigateur. Le proxy ajoute
l'identité issue du ticket d'attachement après décodage : `actor_kind`, `actor_user_id`,
`takeover_request_id` et `takeover_mode`. Les champs d'identité du payload sont inexistants et ne
peuvent pas être choisis par le client. Chaque entrée admise est auditée puis enregistrée par
empreinte à clé et acquittée avant `session.Input`; aucun octet clavier/pointeur brut n'est conservé.

Le `release-all` de restitution est une action synthétique du proxy, attribuée à
`system:rdp-vnc-proxy`, auditée et enregistrée comme telle. Si Audit ou Recorder ne confirme pas,
le proxy ne transmet pas l'entrée et coupe la session si la restitution ne peut pas être confirmée.

L'acteur n'est pas fourni par cette enveloppe. Il provient du ticket consommé et du contexte mTLS /
WebSocket établi par la Gateway. Le proxy ajoute les métadonnées suivantes à l'enregistrement :

```json
{
  "session_id": "...",
  "request_id": "tak_...",
  "sequence": 42,
  "actor_kind": "requester|administrator",
  "actor_user_id": "...",
  "protocol": "rdp|vnc",
  "mode": "shared|exclusive",
  "event_kind": "key|pointer",
  "recorded_at": "RFC3339Nano UTC",
  "payload_sha256": "..."
}
```

`payload_sha256` est un HMAC-SHA-256 du numéro d'ordre et de l'entrée, sous une clé tirée pour la
session, gardée en mémoire par le proxy et jamais écrite. Un SHA-256 nu se renverse : une frappe n'a
que quelques milliers de valeurs possibles, et l'audit rendrait les mots de passe tapés. Personne ne
peut donc rejouer le calcul après la session ; l'intégrité vient de la chaîne d'audit, pas de ce champ.

Le contenu brut n'est pas ajouté à l'audit métier. Les marqueurs `screen_input` du Video Recorder
conservent uniquement le type d'entrée, son numéro de séquence, l'acteur, le mode, la demande et
cette empreinte à clé ; le contenu clavier/pointeur brut n'est jamais persisté. Le proxy
attend l'acquittement durable du marqueur avant de transmettre l'entrée au moteur RDP/VNC. Une
indisponibilité ou un conflit du Recorder interrompt le relay et ferme la session (fail-closed).
Les images vidéo restent chiffrées et suivent les mêmes contrôles de rétention que la session.

### Entrées refusées

Un refus écrit `session.takeover_input_refused` (`success=false`) sous l'identité vérifiée de
l'auteur : ticket d'attachement pour l'administrateur, ticket de session pour le demandeur.

| Où | `reason` | Suite |
|---|---|---|
| Gateway, avant le proxy | `not_binary`, `message_too_large`, `malformed`, `forbidden_type` | Canal administrateur fermé, contrôle restitué |
| Proxy, canal administrateur | les mêmes, `takeover_inactive`, `queue_full` | Canal administrateur fermé, contrôle restitué |
| Proxy, demandeur en mode exclusif | `exclusive_mode` | Entrée jetée, prise en main maintenue |
| Relais d'écran, les deux auteurs | `invalid_for_session`, `input_budget_exceeded` | Session fermée |

- Détails : `protocol`, `actor_kind`, `takeover_request_id`, `reason` ; le proxy ajoute `takeover_mode`
  et `input_kind`, que la Gateway ne connaît pas. **Rien de l'entrée n'est écrit, pas même une
  empreinte** : un collage refusé peut être un mot de passe.
- En mode exclusif, chaque mouvement de souris du demandeur est un refus. Chaque type d'entrée d'une
  prise en main est donc écrit une fois, puis une fois par minute au plus (`pkg/refusalbudget`). Le
  nombre d'entrées jetées n'est pas écrit.
- L'écriture ne retarde pas le refus : l'entrée est déjà jetée. Si le proxy ne peut pas l'écrire, il
  termine la prise en main avec la cause `audit_unavailable`. À la Gateway, le canal est déjà fermé.

### Auteurs à la relecture et dans l'export

- Le Video Recorder réduit les marqueurs `screen_input` en plages d'entrées consécutives d'un même
  auteur (`GetVideoInputAuthors`, `GET /sessions/{id}/recording/video/authors`). Deux plages ne sont
  réunies que si l'identité, la qualité, la demande et le mode sont tous les quatre identiques.
- La Gateway refuse (`502`) une attribution impossible : administrateur sans prise en main, mode sans
  demande, plages qui se recouvrent, plus d'entrées que la plage n'en contient.
- L'Admin UI affiche l'auteur de la dernière saisie avant l'image. Au-delà des plages lues, elle dit
  qu'elle ne le sait pas. L'export CSV porte les identifiants, pas les noms d'annuaire ; il est
  complet ou n'est pas créé.
- Les heures des entrées viennent de la base, celles des images du proxy : un écart d'horloge décale
  l'auteur affiché. Les numéros d'entrée, eux, sont exacts.

## 5. Contrat de restitution et causes terminales

Les causes terminales sont une liste fermée : `requester_restore`, `admin_restore`, `lease_expired`,
`session_ended`, `session_revoked`, `audit_unavailable`, `recording_unavailable`, `proxy_lost`,
`admin_disconnected`, `policy_revoked`.

Le proxy renvoie `admin_channel_closed`, `requester_input_restored`, `lease_id` et `ended_at` ; le
Broker vérifie que les valeurs correspondent à la projection signée avant de répondre au client.
Une réponse HTTP 200 ne peut être envoyée qu'après cette confirmation. Une indisponibilité du proxy
renvoie 503 et conserve un état non confirmé, avec réconciliation asynchrone ; la Gateway ne doit
jamais afficher « contrôle restitué » dans ce cas.

- **`proxy_lost`** : à l'échéance, le Broker demande la fin au proxy à chaque passe. S'il n'obtient rien
  30 secondes après (`TakeoverProxyLostGrace`), il conclut lui-même : état `revoked`, acteur
  `system:session-broker`, `proxy_confirmed=false`. Le proxy termine seul le lease à l'échéance ou
  coupe la session : passé ce délai, un proxy muet ne tient plus rien.
- **Fin au journal** : la transaction qui termine la prise en main inscrit `session.takeover_ended` dans
  `session_shadow_audit_outbox` (identifiant `takeover-ended:<demande>`). De plusieurs Brokers, un seul
  la termine, donc un seul événement est dû ; il porte la cause écrite dans la ligne. Le premier Broker
  venu l'écrit dans les 2 secondes, ou dès que l'Audit répond de nouveau (essais espacés de 256 secondes
  au plus). Un Broker qui meurt entre l'écriture et son acquittement la fait répéter, avec le même
  `outbox_event_id`.
- **Réponse au journal** : la transaction qui enregistre l'accord, le refus ou la bannière affichée doit
  de même `session.takeover_decided` ou `session.takeover_notification_acknowledged`
  (`takeover-answered:<demande>`). Avant de préparer le proxy, l'ouverture fait écrire tout ce qui est dû
  pour la session, même ce qu'un autre Broker est en train d'écrire (5 secondes au plus), ou refuse en
  `503` : l'accord précède toujours le début au journal. L'observation suit la même règle.
- **Lecture pendant une transition** : la demande et la session qui la signe sont lues dans un même
  instantané, puis comparées à la tête d'audit ; une session changée entre-temps est relue, au lieu de
  passer pour altérée (ADR-0116). Une demande remplacée par une autre est introuvable (`404`).
- **Une dépendance figée** : ouverture et restitution durent 10 secondes au plus. Une ouverture
  interrompue rend son lease, même si l'appelant est parti ; si `takeover_started` était écrit, le
  journal reçoit `session.takeover_start_failed`.
- **Perte de l'Audit ou du Recorder pendant le flux** : toute la session se termine (`session_ended`),
  pas la prise en main seule. Sans registre, le demandeur ne peut pas saisir non plus.

## 6. Matrice de tests exigée avant activation

- Unitaires : transitions concurrentes, mode partagé/exclusif, séquence, acteurs falsifiés, canaux
  interdits, échéance absolue, replay de ticket, idempotence et restauration.
- Intégration PostgreSQL : deux Brokers, même session, conflit de révision, projection ADR-0116,
  expiration et reprise après redémarrage.
- Proxy réel : RDP Windows et VNC réel ; clavier/pointeur de chaque acteur ; attaque par injection
  d'identité, rejeu, débordement, rafale et canal interdit.
- Enregistrement : chaque entrée visible au replay avec l'acteur exact ; aucune entrée délivrée si
  l'acquittement Recorder échoue.
- Pannes : Audit indisponible avant start et pendant le flux ; Recorder indisponible avant start et
  pendant le flux ; perte proxy, révocation, expiration et reconnexion multi-réplica.
- Navigateur : consentement, bannière non masquable sur toutes les vues du portail, changement
  d'état uniquement après réponse serveur, restitution confirmée et états d'erreur non ambigus.

Aucun flag d'activation ne doit être activé par défaut. La disponibilité produit requiert le passage
complet de cette matrice sur les processus RDP/VNC réels en CI.

## 7. État de livraison

**24 décembre 2026, incrément (e)** : la matrice ci-dessus tourne sur de vrais processus — deux
Gateways, deux Brokers, deux proxies, Audit Service, Video Recorder, PostgreSQL, mTLS.

| Preuve | Test | Où |
|---|---|---|
| Deux Brokers, conflit, redémarrage, ligne falsifiée | `takeover_store_test.go` | CI et local |
| Fin simultanée sur deux Brokers : un événement ; Broker ou Audit arrêté : aucune fin perdue | `takeover_end_race_test.go` | CI et local |
| Deux réponses simultanées : un événement ; rien ne s'ouvre avant qu'il soit écrit | `consent_race_test.go` | CI et local |
| Lecture pendant une transition : jamais prise pour une altération ; une vraie altération reste refusée | `read_during_transition_test.go` | CI et local |
| VNC : modes, auteurs, rejeu, canal interdit, rafale, concurrence | `TestTakeoverFlow_VNC_AcrossTwoReplicas` | TigerVNC réel, et cible simulée |
| Pannes d'Audit, du Recorder, d'un Broker, du proxy | `TestTakeoverFlow_VNC_OutagesEndIt` | TigerVNC réel, et cible simulée |
| Consentement, bannière, restitution, refus | `TestTakeoverFlow_VNCInTwoBrowsers` | Chromium et TigerVNC réels |
| RDP : modes, auteurs, perte de l'administrateur | `TestTakeoverFlow_RDP` | FreeRDP réel |
| RDP Windows : texte exact reçu par le Bloc-notes | `TestTakeoverFlow_RDPWindows` | Windows Server 2022 réel, en CI (102,6 s) |

**24 décembre 2026, incrément (f)** : mise en service sur Docker Compose, toujours désactivée par
défaut. Un réglage, `SESSION_TAKEOVER_ENABLED`, allume le Broker, le proxy et les deux interfaces ;
`WEB_TAKEOVER_ATTACH_STORE=redis` allume le registre de la Gateway, sous une identité Redis séparée.
`TestCompose_AVNCSessionOnTheRealStackWithItsProfiles` joue une prise en main sur les vraies images,
et `TestCompose_TheTakeoverIsOffUnlessAsked` vérifie que rien n'est allumé sans le demander.
Mode d'emploi : [`docs/administration/session-takeover.md`](../administration/session-takeover.md).

Les paragraphes suivants datent d'avant l'incrément (e).

**Corrigé le 24 décembre 2026** : Authentication ne connaissait pas l'action `session:takeover`. Même
flags allumés, `takeover-step-up` répondait `503` et aucune prise en main ne pouvait être demandée.
Le parcours est prouvé sur vrais processus et PostgreSQL jusqu'à `pending_consent`
(`test/integration/takeover_step_up_test.go`) ; les autres preuves ci-dessous restent à exécuter.

Le chemin proxy (ticket one-shot, modes partagé/exclusif, canal WebSocket administrateur, fan-out
vidéo, filtrage des canaux secondaires, barrière `release-all`, échéance locale et attribution
Audit/Recorder) est implémenté et couvert par tests unitaires/contractuels. Le Gateway dispose du
rattachement WebSocket admin, d'un ticket navigateur distinct et d'un registre Redis isolé. L'Admin UI
propose le step-up, la demande, le démarrage, le viewer live et la restitution ; le User Portal affiche
une bannière non masquable, gère le consentement explicite ou l'accusé de notification et permet au
demandeur de restituer le contrôle. Ces surfaces restent derrière
`SESSION_TAKEOVER_ENABLED=false`, `VITE_SESSION_TAKEOVER_ENABLED=false` et `WEB_TAKEOVER_ATTACH_STORE=disabled` par défaut. Le Gateway
ne remet jamais le ticket proxy au navigateur : il conserve ce secret dans le registre Redis dédié
et n'expose qu'un ticket applicatif à usage unique, lié à un cookie HttpOnly/SameSite Strict.

Le service Session Broker et sa boucle d'expiration sont raccordés derrière
`SESSION_TAKEOVER_ENABLED=false` par défaut ; dans cette configuration, les routes répondent 503
fail-closed. Le proxy reste derrière `RDPVNC_TAKEOVER_ENABLED=false`, et les preuves avec PostgreSQL, vrais
processus RDP/VNC, attaques d'entrée, panne Audit/Recorder et reprise multi-réplica restent à
exécuter. L'audit des entrées refusées et l'auteur à la relecture et dans
l'export, ainsi que la durée maximale par compte, sont livrés depuis le 24 décembre 2026. Ces prérequis sont
remplis depuis l'incrément (e).

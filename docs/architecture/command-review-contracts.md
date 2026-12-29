# Contrats de la revue d'une commande — ADR-0228, incrément (c)

> Depuis ADR-0238 (c), 29 décembre 2026, le Kubernetes Proxy demande une revue par les mêmes routes et les mêmes règles. Partout où ce document dit « SSH Proxy », lire « le proxy de la session » : le Broker ne laisse chacun agir que sur ses propres sessions.

**Statut** : validés par le propriétaire le 25 décembre 2026 (option A, § 1). (c1) est livré : Workflow Service, Command Recorder et Session Broker. (c2) l'est aussi : SSH Proxy, Gateway, notification, et le Vault accepte `review`. Les écrans (c3) aussi : User Portal, page « Approbations », et Admin UI, onglet « Commandes à approuver » des sessions (§ 10).

Une ligne dont l'issue est `review` attend la décision d'une autre personne avant que l'Entrée parte vers la cible. Ce document fixe qui décide, ce que chaque service dit aux autres, et ce qui se passe quand l'un d'eux manque. Les principes sont ceux d'ADR-0228 § 8 et § 9.

## 1. Qui approuve : toute personne habilitée (décidé)

ADR-0228 § 8 demande « un droit donné par une politique, et jamais le demandeur ». Depuis ADR-0138, l'approbation d'une session exige en plus que ce soit le supérieur direct (N+1). Les deux lectures ne donnent pas le même produit ; le propriétaire a retenu A (« Toute personne habilitée »).

| | A. Toute personne qui a le droit sur ce compte (**retenu**) | B. Le seul supérieur direct, s'il a le droit |
|---|---|---|
| En 5 minutes | une équipe d'astreinte peut répondre | une seule personne ; absente, la ligne est refusée |
| Séparation des tâches | jamais le titulaire de la session ni celui qui l'a ouverte pour lui (ADR-0207) | la même |
| Configuration | une politique d'accès | une politique et une hiérarchie tenue à jour |
| Workflow Service | une demande sans approbateur désigné : le schéma change (§ 5) | le schéma presque inchangé |

Le reste du document suit A.

## 2. Deux écarts avec le texte de l'ADR

1. **Le proxy SSH gagne un interlocuteur.** L'ADR dit le contraire, à tort : le proxy SSH n'appelle aujourd'hui que le Vault, l'Audit Service et le Command Recorder. Il lui faut une route vers le Session Broker, comme le proxy RDP/VNC en a une. Il n'appelle toujours pas le Workflow Service.
2. **L'approbateur doit lire la ligne**, et une ligne peut contenir un secret. Elle n'est donc copiée ni dans le Broker, ni dans le Workflow Service, ni dans une notification. Le Command Recorder l'a déjà acquittée et la garde chiffrée : la demande n'en porte que la **référence** (session, premier et dernier rang), et l'approbateur la lit là.

## 3. Parcours

```mermaid
sequenceDiagram
    participant O as Opérateur
    participant P as SSH Proxy
    participant R as Command Recorder
    participant B as Session Broker
    participant W as Workflow Service
    participant G as Gateway (approbateur)
    O->>P: ligne + Entrée
    P->>R: ligne enregistrée
    R-->>P: acquittée, rang n
    P->>B: demande de revue (règle, rangs)
    B->>W: demande, 5 minutes au plus
    P-->>O: « en attente d'une autre personne, Ctrl-C pour abandonner »
    G->>B: demandes que je peux décider
    G->>R: lire les rangs de cette demande
    G->>B: approuver ou refuser
    B->>W: décision
    P->>B: où en est la demande ? (chaque seconde)
    B->>W: approuvée : la consommer
    B-->>P: transmettre, une seule fois
    P->>O: Entrée transmise, ou ligne effacée
```

La ligne reste dans la mémoire du proxy et dans l'éditeur du shell, Entrée retenue. Aucune réponse ne porte de texte à exécuter : un Broker compromis peut laisser passer la ligne en attente, pas en substituer une autre.

## 4. Contrats

### 4.1 SSH Proxy → Session Broker (nouveau, mTLS, `ssh-proxy` seul)

| Route | Corps | Réponse |
|---|---|---|
| `POST /internal/v1/command-reviews` | `review_id` (tiré par le proxy, 128 bits), `session_id`, `rule`, `program`, `policy_sha256`, `first_sequence`, `last_sequence` | `202` `{status, decision_expires_at}` |
| `POST /internal/v1/command-reviews/{review_id}/claim` | `session_id` | `200` `{status}` : `pending`, `granted`, `rejected`, `expired`, `cancelled` |
| `POST /internal/v1/command-reviews/{review_id}/cancel` | `session_id`, `reason_code` : `operator_abandoned`, `session_ended`, `answer_lost` | `204` |

- Le proxy n'envoie ni la ligne, ni le titulaire, ni le compte : le Broker lit les deux derniers dans **sa** session, dont il vérifie la signature (ADR-0116) et le statut `active`. Un autre `session_id` que celui de la demande donne `404`.
- Échéance : la plus proche entre 5 minutes et la fin de la session. Le Workflow Service en accepte 6, pour l'écart entre les deux horloges.
- `claim` est la seule lecture. Sur une demande approuvée, il la **consomme** et répond `granted` ; tout `claim` suivant répond `expired`. Si la réponse se perd, la ligne est refusée : une approbation perdue vaut mieux qu'une approbation rejouée.
- Avant de répondre `granted`, le Broker revérifie que la session est active et que son titulaire a encore le droit (ADR-0223). S'il ne l'a plus, ou si la session est finie, la réponse est `cancelled` ; si personne ne peut le dire, `503`, et l'approbation reste à consommer jusqu'à l'échéance.
- Une seule demande en attente par session ; une seconde donne `409`, et la ligne est refusée.
- `answer_lost` (ajouté par (c2)) : le proxy n'a pas reçu la réponse à sa demande. Il refuse la ligne, puis annule jusqu'à trois fois une demande qui a pu être créée.

### 4.2 Session Broker → Workflow Service (étendu)

- `POST /internal/v1/approval-requests` accepte `resource_type: "command"` : `request_id` = `idempotency_key` = `resource_id` = `review_id`, et `session_id`, `rule`, `program`, `first_sequence`, `last_sequence`. `ticket_reference` y est vide. Une demande `session` est inchangée, et son empreinte aussi.
- `GET …/{request_id}?actor_user_id=` ne rend qu'une revue que cette personne peut décider : `404` sinon, `409` si elle l'aurait pu et que c'est fini.
- Nouvelle route `POST /internal/v1/approval-requests/{request_id}/consume` (`session-broker` seul) : compare-échange sur `approved` et `consumed_at IS NULL`, avant l'échéance. Seules les demandes `command` se consomment.
- `GET /internal/v1/approval-requests` prend `resource_type` (défaut : `session`) : l'écran des sessions ne reçoit pas de revue par surprise.
- Le Workflow Service vérifie à la création que le titulaire existe et est actif ; à la liste et à la décision, que l'acteur est actif, n'est ni le titulaire ni l'initiateur, et tient le droit du § 4.5 avec ses rôles **courants**.

### 4.3 Command Recorder (étendu)

- `POST /recorder/v1/command-entries` ajoute à son `202` le dernier rang écrit pour chaque session du lot (`last_sequences`). Le rang existe déjà (ADR-0218) ; un ancien recorder ne le rend pas, et la ligne est alors refusée.
- Nouvelle route `GET /recorder/v1/sessions/{id}/reviewed-lines?first=&last=&accountId=&callerId=&actorRoles=` (`api-gateway` seul), 64 rangs au plus. Elle demande à l'Authorization Service le droit du § 4.5, vérifie la chaîne d'intégrité, écrit `recording.command_reviewed` à l'audit, puis répond. Elle n'ouvre pas le reste de l'enregistrement, qui garde son droit `recording:session:*`.

### 4.4 API publique (Gateway)

La Gateway relaie vers les mêmes chemins du Session Broker (`api-gateway` seul), en y ajoutant l'identité du jeton : `callerId` en lecture, `decidedBy` dans le corps d'une décision. Le Broker compare chaque réponse du Workflow Service à sa propre session signée.

| Route | Effet |
|---|---|
| `GET /command-reviews?page=&pageSize=` | demandes que l'appelant peut décider maintenant : session, compte, demandeur, règle, programme, échéance ; sans la ligne |
| `GET /command-reviews/{id}` | la même, avec les lignes lues au Command Recorder |
| `POST /command-reviews/{id}/approve` · `/reject` | `{revision}` ; première décision gagnante, `409` sinon |

- L'acteur et ses rôles viennent du jeton, jamais du corps. Les identifiants de session, de compte et les rangs passés au Command Recorder viennent du Broker, jamais du client.
- Une demande que l'appelant ne peut pas décider donne `404`, comme si elle n'existait pas. Celle qui est déjà décidée ou expirée donne `409` à qui aurait pu la décider.
- Une construction sur plusieurs lignes (`if … fi`) est montrée entière : c'est elle qui est approuvée.
- La réponse publique ne porte pas les rangs, et `GET /command-reviews/{id}` ne répond rien si une seule ligne manque.

### 4.5 Le droit

Ressource `command-review:account:{id}`, action `command:review`. Il est distinct de `session-approve` : approuver une ligne donne à la lire, ce qu'une politique existante n'a pas accordé.

### 4.6 Notification

`command_review.requested` part par le webhook signé d'ADR-0012, avec la session, le compte, le demandeur, l'échéance et le programme **de la règle**. Jamais la ligne. Son échec ne change rien à la demande.

## 5. PostgreSQL (Workflow Service, migration 004, idempotente)

- `workflow_requests.resource_type` admet `'command'` ; colonnes `session_id`, `rule`, `program`, `first_sequence`, `last_sequence`, `consumed_at`, vides pour une demande `session` ;
- `hierarchy_revision` vaut 0 et `workflow_approvals.approver_user_id` est vide pour une demande `command`, et pour elle seule : deux contraintes `CHECK` le disent ;
- index unique partiel sur `session_id` pour une demande `command` en attente.

Aucune ligne existante n'est réécrite ni supprimée. Le Session Broker n'ajoute aucune table.

## 6. Dans le terminal

- Pendant l'attente, seul Ctrl-C est lu ; il abandonne la demande et efface la ligne. Le reste de la frappe est jeté, y compris la suite d'un collage. Ce que la cible affiche continue d'arriver.
- L'injection d'un secret du Vault est refusée pendant l'attente : son Entrée validerait la ligne.
- Approuvée, l'Entrée part. Refusée, expirée ou en erreur, la ligne est effacée comme sous `deny`.
- Une ligne qui porte à la fois `review` et `deny` est refusée tout de suite, sans demande.
- **À une invite de mot de passe, `review` vaut refus** : le recorder n'a gardé qu'une marque, l'approbateur n'aurait rien à lire.
- Une ligne d'une construction est jugée seule, puis la construction entière : `if true; then`, `reboot`, `fi` tapés ligne à ligne demandent deux approbations. Sur une seule ligne, une seule.
- Ce qui est montré doit être exactement ce qui est tapé : caractères imprimables, ni ligne vide ni retrait dans une construction, 64 lignes au plus. Sinon la ligne est refusée sans demande.
- Après la décision, la frappe reprend au bout de 250 ms sans touche : la fin d'un collage reste jetée.
- Même refus si la session n'est pas enregistrée de façon stricte (développement, ou break-glass avec recorder en panne), et si la ligne contient des caractères que l'enregistrement remplacerait : ce qui est lu doit être ce qui s'exécute.

## 7. Pannes

| Ce qui manque | Effet |
|---|---|
| Broker, Workflow, Authentication ou Authorization à la création | ligne refusée tout de suite |
| Un `claim` sans réponse | nouvel essai jusqu'à l'échéance, puis refus |
| Audit Service | ni demande, ni décision, ni consommation |
| Command Recorder à la lecture | l'approbateur reçoit `503` pour les lignes ; l'écran ne lui propose alors que de refuser |
| Session terminée ou droit retiré | demande annulée, jamais `granted` |
| Proxy arrêté | la session tombe ; la demande expire, sans personne pour la consommer |
| Proxy ancien | il refuse une politique qui porte `review` : la connexion est refusée (ADR-0228 § 10) |

## 8. Audit

Jamais la ligne. Toujours la session, le compte, le rang de la règle, son programme et `review_id`.

| Événement | Émis par | Quand |
|---|---|---|
| `session.command_review_requested` | Broker | avant la création |
| `session.command_review_approved` · `_rejected` | Broker | dès la décision, acteur : l'approbateur. Le Workflow Service a écrit la sienne avant de décider ; celle du Broker vient après, pour ne pas dire « approuvée » d'une décision perdue de vitesse |
| `session.command_review_granted` | Broker | après la consommation, avant de répondre `granted` ; sans elle, l'approbation est perdue |
| `session.command_review_expired` · `_cancelled` | Broker | au `claim` qui le constate, ou à l'annulation, avec `reason_code` |
| `recording.command_reviewed` | Command Recorder | avant de montrer les lignes |
| `session.command_refused` | SSH Proxy | pour toute ligne qui ne part pas, avec `reason` : `review_rejected`, `review_expired`, `review_cancelled`, `review_abandoned`, `review_unavailable`, `review_session_ended`, `review_not_shown`, `review_at_secret_prompt` |

Le Workflow Service garde en plus ses propres événements `workflow.*` (création, décision, expiration), avec la ressource `command`.

## 9. Preuves exigées avant livraison

1. Le titulaire et l'initiateur ne voient ni ne décident la demande, même avec le droit.
2. Une approbation sert une fois : deux `claim` concurrents, un seul `granted` ; un `claim` d'une autre session, `404`.
3. Chaque ligne du § 7, service réellement arrêté : la ligne ne s'exécute pas, vérifié par un vrai bash.
4. Session terminée ou droit retiré entre l'approbation et le `claim` : pas de `granted`.
5. Ctrl-C, collage et injection de secret pendant l'attente : rien ne s'exécute.
6. La ligne n'apparaît dans aucune base autre que celle du recorder (chiffrée), aucun journal, aucun événement ni aucune notification.
7. Deux décisions simultanées : une seule gagne.
8. Chaque route interne refuse toute autre identité mTLS.

## 10. Découpage

| | Contenu |
|---|---|
| (c1), livré | Workflow Service, Command Recorder, Session Broker |
| (c2), livré | SSH Proxy, Gateway, notification ; le Vault accepte `review`. Parcours complet sur processus réels |
| (c3), livré | écran des revues dans le User Portal et l'Admin UI, un seul composant. Une ligne s'approuve seulement après y avoir été lue, à la révision lue ; une ligne qui ne peut pas être montrée telle quelle peut seulement être rejetée. `review` était déjà dans l'éditeur de politique, livré avec (c2) : sans lui, l'éditeur aurait enregistré une autre issue |

## 11. Hors périmètre

Quorum, délégation, commentaire de l'approbateur, durée réglable, approbation « pour toute la session », et le break-glass, qui n'est pas dispensé de revue (ADR-0228 § 11).

# ADR-0223 — Une session ouverte est réévaluée, et coupée quand le droit qui l'a ouverte disparaît

**Statut** `Accepté, mis en œuvre` · accepté le 22 décembre 2026 par le propriétaire, incréments (a) et (b) livrés le 23 décembre 2026. Annoncé sous le numéro provisoire 0222 dans `docs/analysis/`.

**Contexte** — GAP-014. L'Authorization Service est interrogé une fois, à la création de la session. Ensuite, plus rien ne vérifie le droit du demandeur, et la session vit jusqu'à son échéance ou une terminaison manuelle (ADR-0017, ADR-0018).

Relevé dans le code du Session Broker le 22 décembre 2026 :

- `connectDetails` vérifie l'identité du demandeur, l'état et l'échéance, **pas son droit** : une session créée avant le retrait s'ouvre encore après, autant de fois qu'on veut. Un compte désactivé, lui, est arrêté par le Vault.
- `decide` vérifie le droit de l'**approbateur**, pas celui du **demandeur**, qui a pu disparaître pendant l'attente.
- La session **ne garde pas les rôles** de son demandeur : le Broker ne peut pas reposer sa question seul.

Ce qui peut retirer un droit aujourd'hui :

| Cause | État |
|---|---|
| Politique `deny` ajoutée (elle l'emporte toujours) | possible ; les politiques n'ont ni modification ni suppression |
| Rôles d'un compte fédéré | mis à jour à sa connexion suivante (ADR-0035), pas avant |
| Compte privilégié désactivé | possible, mais **le Vault n'en écrit aucun événement d'audit** |
| Utilisateur désactivé (`users.disabled_at`) | la colonne est lue partout, mais **aucune commande ni route ne la remplit** |

Le dernier point compte : sans moyen de désactiver un utilisateur, cet ADR ne peut pas couper « l'utilisateur verrouillé ». Ce moyen relève de l'administration des utilisateurs (GAP-021).

Invariants touchés : ADR-0010 (l'émetteur vient du certificat), ADR-0017 (terminer), ADR-0018 (couper avant d'écrire), ADR-0034 (balayage), ADR-0044 (la dette de rotation), ADR-0046 (toutes les instances), ADR-0116 (lignes attestées).

**Décision**

1. **Réévaluer, c'est reposer la question de l'ouverture avec les faits du moment.** Dans l'ordre :
   1. l'utilisateur existe, est actif, et quels sont ses rôles : `GET /auth/v1/internal/users/{id}/authorization-context`, qui existe (ADR-0138) et s'ouvre au certificat `session-broker` ;
   2. le compte existe et n'est pas désactivé (`CheckAccount`) ;
   3. `session:create` sur ce compte, et `session:breakglass` pour un break-glass ;
   4. les capacités accordées à la création : tunnel SSH et chaque sens du presse-papiers.

   Une décision d'approbation déjà prise n'est pas rejouée : c'est l'acte d'une personne, pas un droit qui dure.
2. **Trois moments** :
   - à chaque `connect`, avant de demander une portée au Vault ;
   - à l'approbation d'une demande en attente, sur le droit du demandeur ;
   - pendant la vie de la session, par balayage (point 3), puis par événement (point 4).

   Aux deux premiers, une réponse négative ou absente refuse, sans délai de grâce : rien n'est encore ouvert.
3. **Le balayage est le filet, et il se livre d'abord.** `SESSION_REEVALUATION_SECONDS` : 60 par défaut, de 10 à 3600, valeur hors bornes fatale, sans interrupteur, comme ADR-0034. Une table `session_reevaluations` porte la prochaine échéance, le premier échec et un bail par session ; les réplicas se partagent les lignes par `FOR UPDATE SKIP LOCKED`. La table est à part pour ne pas créer une révision attestée (ADR-0116) à chaque passage. Une session est réévaluée au plus tard un intervalle après la précédente.
4. **Les événements accélèrent, ils ne décident pas.** Authorization, Authentication et le Password Vault écrivent une ligne d'outbox dans la transaction du changement, puis appellent `POST /internal/v1/reevaluate-sessions` avec `{kind, subject, causeEventId}`.
   - `kind` est imposé par le certificat : `policy` pour Authorization, `user` pour Authentication, `account` pour le Vault ; autrement `403`.
   - Le Broker enregistre la demande, idempotente par émetteur et `causeEventId`, avance l'échéance des sessions concernées et répond `202`. Un `kind` `policy` les concerne toutes, puisque la session ne connaît pas les rôles de son demandeur.
   - Le corps ne porte aucune décision. Un émetteur compromis peut coûter des questions, pas couper une session encore permise.
5. **Une réponse négative coupe**, par le chemin d'ADR-0018 : révocation chez toutes les instances du proxy, puis compare-and-swap vers `terminated`, dette de rotation comprise (ADR-0044). Si une instance ne répond pas, la session reste `active` et due : elle est reprise au passage suivant.
   - Événement : `session.terminate`, sans acteur (action du système, comme `session.expire`), avec `reason=access_revoked`, la cause (`user_inactive`, `account_disabled`, `policy`, `capability`) et `causeEventId` s'il existe.
   - L'opérateur reçoit un code stable (ADR-0042), sans le nom de la politique.
   - Perdre une capacité accordée coupe aussi la session : le proxy l'a reçue à la connexion et n'a aucune route pour la lui retirer. La personne peut rouvrir une session sans elle.
6. **L'audit ne retarde pas une coupure.** C'est la règle d'ADR-0017 : refuser de réduire un accès parce que l'audit est en panne ferait plus de mal que l'événement manquant. L'événement est dû, marqué en base comme celui d'une expiration, et renvoyé jusqu'à être accepté.
7. **Une question sans réponse n'est pas un oui.** Si Authorization, Authentication ou le Vault ne répond pas, la session continue pendant `SESSION_REEVALUATION_GRACE_SECONDS` (300 par défaut, de 60 à 3600), comptées depuis le premier échec, durable au redémarrage. Au-delà, elle est coupée avec `reason=reevaluation_unavailable`. Le premier échec lève une alerte (ADR-0045, ADR-0117). **Exception** : une session break-glass n'est pas coupée par une panne, seulement par un refus ; elle existe pour les pannes, et reste bornée et soumise à revue.
8. **Une réévaluation positive n'écrit rien à l'audit** : à 500 sessions et 60 s, ce serait 720 000 événements par jour qui disent que rien n'a changé. Elle compte dans les métriques : réévaluations par issue, retard du balayage, sessions en grâce.
9. **Livraison en deux incréments.** (a) `connect`, approbation et balayage : une seule route existante ouverte à un appelant de plus. (b) Outbox et route d'événements : trois services qui appelleront le Broker, ce qu'ils ne font pas aujourd'hui. L'incrément (a) borne déjà le retrait à un intervalle ; le (b) se décide sur la mesure du (a).

```mermaid
sequenceDiagram
    participant E as Emetteur (Authorization, Authentication, Vault)
    participant B as Session Broker
    participant I as Authentication
    participant Z as Authorization
    participant P as Proxys (toutes les instances)
    participant U as Audit Service
    E-->>B: reevaluate-sessions (increment b, sans decision)
    B->>B: session due (balayage ou evenement), bail pris
    B->>I: roles actuels, actif ?
    B->>Z: session:create et capacites
    alt toujours permise
        B->>B: prochaine echeance
    else refusee
        B->>P: revoke-session
        P-->>B: 200 de chaque instance
        B->>B: terminated (compare-and-swap)
        B->>U: session.terminate (access_revoked), du jusqu'a acceptation
    else sans reponse
        B->>B: grace depuis le premier echec, puis coupure
    end
```

**Vérifications exigées avant `Accepté, mis en œuvre`**

- Processus réels : une politique `deny` ajoutée pendant un shell ouvert le ferme en moins d'un intervalle, sur deux instances de proxy. Rouge sur le code actuel.
- `connect` et approbation refusés après le retrait du droit du demandeur. Rouge sur le code actuel.
- Deux réplicas du Broker : une seule terminaison, un seul événement. Un `causeEventId` rejoué ne change rien.
- Un émetteur qui annonce un `kind` qui n'est pas le sien : `403`. Un événement mensonger sur une session permise : elle reste ouverte.
- Panne d'Authorization : session ordinaire coupée après la grâce, y compris si le Broker redémarre pendant celle-ci ; break-glass maintenu.
- Panne de l'audit : la coupure a lieu, l'événement arrive ensuite.
- Charge mesurée avant de fixer les défauts définitifs.

**Conséquences**

- (+) Un droit retiré ferme l'accès en un intervalle au plus, au lieu de l'échéance de la session (voir « Mesuré »).
- (−) **La disponibilité des sessions dépend désormais du control plane** : une panne d'Authorization plus longue que la grâce coupe toutes les sessions ordinaires, y compris au milieu d'une opération sur la cible. C'est le prix du refus par défaut, accepté par le propriétaire.
- (−) Charge : au moins trois questions par session et par intervalle, soit environ 25 par seconde à 500 sessions et 60 s ; quatre pour une session SSH avec tunnel. La mesure le confirme ; regrouper par utilisateur et par compte la réduit peu (voir « Mesuré »).
- (−) Une politique `deny` trop large coupe des sessions en cours dans l'intervalle : une erreur d'administration devient immédiatement visible.
- (−) Les rôles d'un compte fédéré restent ceux de sa dernière connexion : un groupe retiré chez le fournisseur n'est pas vu avant (limite d'ADR-0035, GAP-021).
- (−) Rien ne désactive un utilisateur aujourd'hui, et la désactivation d'un compte privilégié n'est pas auditée : deux manques à fermer à côté de cet ADR.
- (−) Couper la connexion n'arrête pas ce qui tourne déjà sur la cible (processus détaché, tâche planifiée).
- (−) Le jeton de l'utilisateur reste valable jusqu'à son terme ; seules ses sessions sont coupées.

**Alternatives envisagées**

- **Garder les rôles dans la session** : reposerait la question avec les rôles d'hier, donc ne verrait pas le retrait d'un rôle.
- **Événements seuls** : un événement perdu laisse la session ouverte ; il faut un filet de toute façon.
- **Balayage seul, sans événements** : c'est l'incrément (a), peut-être suffisant ; à trancher sur la mesure.
- **Pousser les politiques aux proxys** (Werbot) : une deuxième source de décision, contre l'autorité unique d'Authorization.
- **Raccourcir les sessions** : réduit la fenêtre sans la fermer, et interrompt tout le monde.

**Décidé par le propriétaire le 22 décembre 2026**

| Question | Réponse |
|---|---|
| Une panne longue du control plane coupe-t-elle les sessions ordinaires ? | oui, après 5 minutes, avec alerte dès le premier échec |
| Le break-glass y échappe-t-il ? | oui, il ne cède qu'à un refus |
| La perte d'une seule capacité coupe-t-elle la session ? | oui, faute de pouvoir la retirer au proxy |

**Incrément (a) mis en œuvre le 23 décembre 2026**

`connect`, l'approbation et le balayage suivent la décision. Ce que le code précise :

- **Une alerte par panne, pas une par session.** `session.reevaluation_unavailable` est écrite au premier échec, quand aucune autre session n'attend déjà une réponse. À 500 sessions, l'alerte à chaque premier échec en aurait produit 500. Elle est poussée (ADR-0045) et entre dans le catalogue d'alertes de session, dont c'est la version `v2` ; `v1` reste tel quel pour les événements déjà en file.
- **Un refus l'emporte sur une question sans réponse.** Si le Vault est muet mais que la politique refuse, la session est coupée, break-glass compris.
- **Un compte dont l'épinglage a été retiré n'est pas un compte désactivé** : le balayage ne coupe pas pour cela, et `connect` le dit déjà lui-même.
- **L'opérateur coupé lit le message d'ADR-0018** (« session ended because it was terminated. »). Le motif est à l'audit, et un `connect` ou une approbation ensuite répond `403` avec `access_revoked`. Montrer le motif dans le terminal demande un changement des proxys, qui n'est pas fait.
- **Une date trop lointaine n'est pas crue.** `session_reevaluations` n'est pas signée : une échéance ou un bail plus loin que l'intervalle ne le permet est tenu pour échu. Qui peut écrire cette table peut encore remettre le délai de grâce à zéro, seulement pendant une panne.
- **« Un seul événement » vaut hors arrêt brutal.** Une réplique tuée entre l'écriture à l'audit et sa note en base laisse une autre l'écrire une seconde fois, comme pour une expiration (ADR-0034).
- **Le Broker a besoin d'`AUTHENTICATION_URL`.** Les deux fichiers Compose livrés ne la donnaient pas : chaque `connect` y aurait répondu `503`. C'est corrigé dans le même changement.

**Incrément (b) mis en œuvre le 23 décembre 2026**

Les outbox, la route et `causeEventId` suivent le point 4. Ce que le code précise :

- **À l'audit, le détail s'appelle `cause_event_id`** : l'Audit Service n'admet que `a-z 0-9 _ .` dans un nom de détail. Le champ de la route garde `causeEventId`.
- **Il n'est écrit que si ce genre de changement peut expliquer la cause** : un `account` n'explique que `account_disabled`, un `policy` jamais un utilisateur inactif. Un émetteur ne signe pas une coupure qui ne le regarde pas. Une session jamais réévaluée est déjà due : si elle est coupée alors, c'est sans identifiant.
- **Ce qui est signalé** : une politique `deny`, un ensemble de rôles qui change, un compte désactivé. Une politique `allow` ne retire rien et n'est pas signalée. Un rôle gagné l'est, car une politique peut lui refuser quelque chose. `users.disabled_at` n'est toujours rempli par aucune commande (GAP-021) : ce changement-là reste au balayage.
- **Un événement qui arrive pendant les questions laisse la session due** : la réponse peut dater d'avant.
- **Un flot d'événements ne prive aucune session.** La première version laissait la tête de file aux mêmes sessions et reverrouillait toutes les lignes à chaque événement : sous un flot, une coupure pouvait attendre. Une session interrogée repasse maintenant derrière les autres, celle qui attend déjà n'est pas réécrite, et un passage n'interroge pas sans fin.
- **Un événement est abandonné après une heure**, l'intervalle le plus long du balayage : toutes les sessions ont été interrogées depuis. Le Broker garde les demandes 30 jours.
- **En mémoire (développement), rien n'est signalé** : pas de transaction où écrire l'outbox. Le balayage suffit.

**Mesuré**

Une machine de 4 processeurs ; Broker, Authorization, Audit et PostgreSQL réels ; Authentication, Vault et proxy simulés, qui répondent aussitôt.

| 500 sessions ouvertes, intervalle de 10 s | 500 personnes et comptes | 25 personnes et comptes |
|---|---|---|
| Durée d'un balayage | 0,31 s | 0,31 s |
| Questions à Authentication en 20 s | 1 000 | 790 |
| Politique `deny` ajoutée : première coupure | 7,8 s | 7,8 s |
| Les 500 sessions coupées | 8,5 s | 8,5 s |

Avec les événements, 500 sessions, personnes et comptes, un Broker, **intervalle par défaut de 60 s** (dernière version, un essai ; quatre essais antérieurs entre 0,82 et 0,88 s, puis 1,54 et 1,55 s) :

| | Mesure |
|---|---|
| Politique `deny` ajoutée : première coupure | 0,88 s |
| Les 500 sessions coupées | 1,64 s |
| Un événement mensonger : 500 questions à Authentication, aucune coupure | 1,5 s |
| Flot de 10 s, 2 977 événements mensongers | 3 584 questions, aucune coupure |

- Le regroupement ne joue qu'à l'intérieur d'un lot de 32 sessions : il économise peu, et la durée n'en demande pas plus. Avec des services distants, la durée croît avec leur latence. **Les défauts (60 s et 300 s) sont gardés.**
- Processus réels, deux instances du proxy SSH : les deux shells d'une session se ferment dans l'intervalle, et une session d'un autre compte reste ouverte. Sur le code d'avant, `connect` répondait `200` avec un ticket, l'approbation passait, et le shell était encore ouvert 12 s après le refus.
- Deux Brokers sur une même base, Authorization arrêtée : une alerte ; les sessions ordinaires sont coupées après la grâce bien qu'une réplique ait redémarré pendant celle-ci ; le break-glass reste ouvert puis cède au refus ; l'audit en panne au moment de la coupure reçoit ensuite un événement par session.
- 42 mutations du code, toutes détectées.
- Événements, sur processus réels en mTLS avec deux Brokers : une politique, un rôle perdu chez le fournisseur et un compte désactivé coupent en 0,1 à 1,2 s, avec une seule fin et un seul événement d'audit chacun ; un changement fait sans aucun Broker coupe à son retour. Sans les émetteurs, le même test échoue. 85 mutations, 83 détectées : l'une est équivalente, l'autre retire l'ordre de verrouillage des lignes, un interblocage que le test ne provoque pas.

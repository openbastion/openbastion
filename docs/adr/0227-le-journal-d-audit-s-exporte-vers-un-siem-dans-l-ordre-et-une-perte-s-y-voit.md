# ADR-0227 — Le journal d'audit s'exporte en continu vers un collecteur SIEM, dans l'ordre, et une perte s'y voit

**Statut** `Accepté, mis en œuvre` · proposé et accepté le 24 décembre 2026 par le propriétaire du projet (« Accepter ADR-0227 »), avec les cinq propositions de fin de document. Incréments (a), (b) et (c) livrés le 24 décembre 2026.

**Contexte** — GAP-019. Un SOC (l'équipe qui surveille la sécurité) ne reçoit d'OpenBastion que trois alertes par webhook (ADR-0045). Il ne peut pas rapprocher une session privilégiée de ce que voient ses autres outils.

Relevé dans le code le 24 décembre 2026 :

- `alert_outbox` pousse trois actions, 256 alertes au plus en attente, cinq tentatives, puis l'alerte est abandonnée. Convient à un rappel, pas à un journal.
- `audit_events` est déjà une file durable et ordonnée : un numéro `seq` croissant, une seule instance qui écrit (ADR-0028), et chaque événement porte le hash du précédent.
- L'archivage (ADR-0032) efface de la base les mois échus. Un export en retard perdrait sa source.
- ADR-0212 a fixé la liste blanche de ce qui sort du journal, et retient le nom saisi à la connexion : on y trouve parfois un mot de passe.

**Mesuré** par une sonde non livrée (TLS local, messages de 500 octets, 5 essais) : quand le récepteur se fige puis meurt après 100 messages traités, l'émetteur en a écrit de 526 à 535 **sans la moindre erreur**. Environ 430 messages sont perdus sans que personne le sache. C'est la limite connue de syslog sur TCP, TLS ou non : [aucun accusé de réception applicatif](https://rainer.gerhards.net/2008/04/on-unreliability-of-plain-tcp-syslog.html). L'analyse de décembre promettait « au moins une fois » avec syslog TLS : ce n'est pas tenable.

Invariants touchés : ADR-0027 (clé de chaîne), ADR-0028 (instance unique, l'ancrage ne bloque pas l'audit), ADR-0032 (ordre de l'archivage), ADR-0045 (alertes), ADR-0212 (liste blanche), ADR-0230 (points distants).

**Décision**

1. **Un curseur, pas une file.** L'Audit Service relit `audit_events` après le dernier événement livré, dans l'ordre de `seq`. Une table `audit_export_cursor` garde, par export : le numéro du dernier message, l'identifiant et le hash de son événement, et la date. Aucun événement n'est recopié, et rien n'est ajouté à l'écriture d'un événement.
2. **HTTPS, un lot à la fois.** `POST` en NDJSON (un objet JSON par ligne), 500 événements ou 1 Mio au plus. Le curseur n'avance que sur une réponse `2xx`. Tout le reste, `4xx` compris, est réessayé avec une attente qui double, de 1 à 60 s : **aucun événement n'est sauté**. Sur `413`, le lot est coupé en deux.
3. **Au moins une fois, à l'identique.** Après une réponse perdue, les mêmes événements repartent avec les mêmes numéros et les mêmes octets par ligne. Le récepteur écarte un doublon par `(export, sequence)`.
4. **Une perte se voit chez le récepteur.** Chaque ligne porte :
   - `export`, le nom de la série, et `sequence`, qui se suit sans trou ;
   - `hash` et `previousHash` de la chaîne d'audit : le `previousHash` d'une ligne est le `hash` de la précédente. L'attestation chaînée demandée par GAP-019 est donc la chaîne elle-même, sans seconde empreinte.
5. **Un battement toutes les 60 s**, même sans événement : dernier numéro, dernier hash, heure, nombre d'événements en attente. Sans lui, une fin coupée ou un export arrêté ressemble à une nuit calme. **Le SIEM doit avoir une règle sur son absence** ; la documentation la donne.
6. **Rien n'est envoyé sans être vérifié.** Avant l'envoi, le service recalcule le HMAC de chaque événement et son lien avec le dernier livré. Un écart arrête l'export sur le dernier événement sain ; il ne repart pas seul.
7. **Liste blanche, celle d'ADR-0212 version 1** : identifiant, heure, acteur, action, résultat, type et identifiant de ressource, émetteur, et l'indication qu'une ressource est retenue. S'y ajoutent les champs du point 4 et `schemaVersion`. **Aucun détail**, ni motif, ticket, note ou adresse source. Tous les événements partent : filtrer ici romprait la suite, le tri se fait dans le SIEM.
8. **Une panne ne bloque pas l'audit, mais elle bloque l'archivage**, comme au point 5 d'ADR-0230 : les événements s'écrivent, et aucun mois non livré ne quitte la base.
9. **Une panne se dit.** Après 15 minutes sans livraison, un événement `audit.export_failing` entre dans la chaîne et part par le webhook d'ADR-0045, une fois par épisode, avec un code : `unreachable`, `refused` ou `chain_mismatch`. `audit.export_recovered` le clôt. Deux métriques donnent le retard, en événements et en secondes.
   Les alertes d'ADR-0117 ne servent pas ici : chacune appartient à une session.
10. **Configuration par l'environnement, pas par l'API.** Un seul export ; un collecteur (Vector, Fluent Bit, Logstash) le distribue s'il le faut.
    - `AUDIT_EXPORT_URL` : `https`, ou `http` vers une adresse de bouclage ; jamais écrite dans un journal, sauf le schéma et l'hôte.
    - `AUDIT_EXPORT_NAME` : le nom de la série. En changer ouvre une nouvelle série.
    - `AUDIT_EXPORT_START` : `now` (défaut) ou `oldest`, lu seulement à l'ouverture d'une série.
    - `AUDIT_EXPORT_CA_FILE`, facultatif. Le certificat est toujours vérifié, sans option pour s'en passer, et les redirections ne sont pas suivies.
    - **Le service s'authentifie** par certificat client (`AUDIT_EXPORT_CERT_FILE` et `_KEY_FILE`) ou par jeton (`AUDIT_EXPORT_TOKEN_FILE`). L'un des deux est exigé : sinon, n'importe qui pourrait écrire de faux événements dans le SIEM.
11. **Tout ou rien.** Sans configuration, rien ne change et le démarrage l'annonce. Une configuration partielle, mal formée, ou sans base PostgreSQL, est fatale.
12. **Ouvrir, détourner ou couper l'export laisse une trace.** `audit.export_started` porte le nom et l'hôte, à l'ouverture d'une série et à chaque changement d'hôte. `audit.export_stopped` est écrit au premier démarrage sans configuration.
13. **`audit-service verify-export`**, hors ligne et sans la clé de chaîne, prend les lignes rendues par le SIEM. Il vérifie la suite des numéros et des hash. Avec un accès PostgreSQL en lecture seule, il compare chaque hash à celui de la base : **une réécriture du passé par qui tient l'hôte de l'Audit Service s'y voit**.

```mermaid
sequenceDiagram
    participant E as Service emetteur
    participant A as Audit Service
    participant D as PostgreSQL
    participant C as Collecteur SIEM
    E->>A: evenement
    A->>D: evenement chaine (HMAC)
    A-->>E: accepte, sans attendre le SIEM
    A->>D: lire apres le curseur, 500 au plus
    A->>A: verifier HMAC et lien
    A->>C: POST NDJSON, numeros et hash
    C-->>A: 2xx
    A->>D: avancer le curseur
    Note over A,C: battement toutes les 60 s
    Note over A,D: un mois non livre ne quitte pas la base
```

**Qui est arrêté par quoi**

| Situation | Sans cette décision | Avec |
|---|---|---|
| Le collecteur tombe une nuit | sans objet | reprise sans trou, alerte après 15 minutes |
| Une ligne est effacée ou modifiée dans le SIEM | sans objet | trou de numéro ou hash rompu |
| Quelqu'un réécrit la base sans la clé | vu par `verify-chain` | en plus, l'export s'arrête et le dit |
| Quelqu'un avance le curseur en base | sans objet | le lien des hash se rompt chez le récepteur |
| Qui tient l'hôte réécrit le passé | vu par les points distants (ADR-0230), s'ils sont activés | aussi vu par `verify-export` |
| Qui tient l'hôte ment à partir de sa prise | non vu | **non vu** : il a la clé |
| Un faux événement est envoyé au collecteur | sans objet | refusé sans certificat ou jeton |

**Livraison en trois incréments**, chacun dans sa PR

- (a) curseur, lots, vérification, reprise, archivage qui attend, traces et alertes ;
- (b) `verify-export` ;
- (c) guide d'exploitation, avec un collecteur réel éprouvé en CI et les règles SIEM à poser (battement absent, numéro manquant).

**Vérifications exigées avant `Accepté, mis en œuvre`**

- Processus réels, mTLS et PostgreSQL : collecteur arrêté, figé, qui répond `401`, `413`, `500`, ou qui perd sa réponse. Aucun trou, mêmes octets au renvoi.
- `SIGKILL` avant et après chaque étape d'un envoi.
- Événement modifié, effacé ou inséré en base, curseur avancé à la main : l'export s'arrête ou la rupture se voit.
- Archivage dû alors que l'export est en retard : le mois reste, puis part après la livraison.
- Certificat d'un autre nom, autorité inconnue, redirection : refusés. L'URL et le jeton n'apparaissent dans aucun journal.
- Un mot de passe saisi comme nom de connexion n'apparaît dans aucune ligne.
- Durées mesurées : délai entre l'écriture et la livraison, rattrapage de 100 000 événements, surcoût sur l'écriture. Mutations sur chaque garantie.

**Conséquences**

- (+) Rien n'est mesuré hors du contexte ci-dessus : non mis en œuvre.
- (+) Bibliothèque standard seulement : aucune dépendance nouvelle.
- (−) **Un `2xx` est cru.** Un collecteur qui répond avant d'avoir écrit perd ce qu'il tenait en mémoire ; le trou se voit, il ne se répare pas seul. Il faut le régler pour ne répondre qu'après écriture.
- (−) **Un SIEM mort fait grossir la base** au-delà de la rétention voulue. Le seul remède est de le réparer, ou de couper l'export, ce qui laisse une trace.
- (−) **Pas d'adresse source ni de nom de connexion refusé.** Une attaque par force brute se voit au nombre de refus, pas à son origine.
- (−) Pas de syslog, de CEF ni d'OCSF en sortie : il faut un collecteur, un composant de plus à exploiter.
- (−) Le SIEM reçoit des identifiants de personnes et l'activité de tous : sa lecture devient un droit sensible, hors du contrôle d'OpenBastion, comme la durée de conservation.
- (−) L'acteur est un identifiant technique, pas un nom lisible.
- (−) Rendre la base à une sauvegarde plus ancienne fait renvoyer des numéros déjà utilisés avec d'autres hash : le SIEM y voit une réécriture. Il faut alors ouvrir une nouvelle série.
- (−) L'Audit Service gagne une sortie réseau, et reste en instance unique.

**Alternatives envisagées**

- **Une outbox par puits**, comme le proposait l'analyse : recopierait chaque événement pour une file que `audit_events` est déjà, et ajouterait une écriture à chaque événement.
- **Des puits gérés par l'API** (`/audit/sinks`), même source : un administrateur de l'application pourrait détourner ou couper la copie qui sert à le surveiller, et le secret du puits passerait par le control plane.
- **Syslog TLS dans l'Audit Service** : la perte silencieuse mesurée plus haut. Un collecteur local peut le produire, sous la responsabilité de qui le choisit.
- **RELP**, un syslog avec accusés : répond au problème, mais demande d'écrire ou d'importer un protocole de plus pour ce que `2xx` donne déjà.
- **OCSF ou CEF dès maintenant** : des dizaines d'actions à classer une à une dans un schéma externe qui change de version. Une erreur de classement serait trompeuse. Le collecteur peut traduire ; le format d'ici reste lisible et versionné.
- **Sauter un lot refusé** : un export qui avance en perdant ne vaut rien comme preuve.
- **Étendre le webhook d'ADR-0045 à toutes les actions** : il abandonne après cinq tentatives.
- **Laisser le SIEM lire PostgreSQL** : donnerait à un tiers les détails et les noms saisis, et l'obligerait à connaître le schéma.

**Décidé par le propriétaire le 24 décembre 2026** : les cinq propositions sont retenues.

| Question | Proposition retenue |
|---|---|
| HTTPS seul, sans syslog TLS ? | oui ; syslog ne peut pas tenir « au moins une fois », et un collecteur local le produit |
| JSON d'OpenBastion seul, sans CEF ni OCSF ? | oui ; à rouvrir si vous visez un SIEM précis |
| Ne rien envoyer des détails, donc ni adresse source ni motif ? | oui pour commencer ; ajouter l'adresse serait une version 2 de la liste, décidée à part |
| Un mois non livré reste-t-il en base, quitte à dépasser la rétention ? | oui ; sinon une panne longue ferait un trou définitif dans le SIEM |
| Configuration par l'environnement, sans écran ni API ? | oui ; qui est surveillé ne doit pas pouvoir couper la copie |

**Mise en œuvre — incrément (a) (24 décembre 2026)**

Choix faits en codant, tous renversables :

- **Un quatrième code, `cursor_moved`** : le curseur a changé en base pendant que le service tournait, parce qu'un second processus exporte la même série ou que quelqu'un a écrit la ligne. L'export s'arrête et le dit, sans attendre 15 minutes.
- **`chain_mismatch` se dit aussitôt**, sans attendre 15 minutes non plus, et même si une autre panne a déjà été écrite. Il faut redémarrer le service pour que l'export reparte, même si la base est réparée. Les battements continuent.
- **Un battement refusé n'arrête pas les événements**, mais il compte comme une panne : sans lui, une coupure ressemblerait à une nuit calme.
- **Seul `audit.export_failing` part par le webhook.** `audit.export_recovered` reste dans la chaîne.
- **Une série arrêtée puis remise reprend où elle en était**, sous le même nom. Si des mois ont été archivés entre-temps au-delà de son curseur, elle s'arrête sur `chain_mismatch` : il faut un autre nom.
- **L'hôte et le code d'une panne restent dans les détails de l'événement**, que ni l'export ni l'écran `Journal` ne montrent (ADR-0212). Un détournement se voit donc par l'événement, pas par l'adresse : pour celle-ci, il faut la base ou le journal du service. Les montrer demanderait une nouvelle version de la liste blanche.
- **Une série nouvelle commence par `audit.export_started`**, qui est sa ligne numéro 1, sauf avec `oldest`.
- **Le certificat client et le jeton sont relus sur disque** : un renouvellement ne demande pas de redémarrage. Avec `http` vers une adresse de bouclage, seul le jeton prouve quelque chose, et il est exigé.
- **Une troisième métrique**, `openbastion_audit_export_failing`, dit si le dernier passage a échoué.

Vérifié sur processus réels, mTLS et PostgreSQL : collecteur qui répond `401`, `500`, `307` ou `413`, qui perd sa réponse après avoir écrit, qui ne répond plus, éteint, ou signé par une autorité inconnue ; neuf `SIGKILL` répartis avant l'écriture du collecteur, après elle et autour de l'avance du curseur. Aucun trou, et chaque ligne reçue deux fois est identique. Un événement modifié, effacé ou inséré en base arrête l'export juste avant lui. Le mois dû reste en base, puis part après la livraison. 71 mutations : 69 tuées, 2 sans effet possible parce qu'un second contrôle refuse la même configuration.

Mesuré le même jour, dans le conteneur de développement, face à un collecteur factice sur la même machine :

| Mesure | Résultat |
|---|---|
| De l'écriture à la livraison (200 événements) | médiane 0,54 s, 95e centile 0,96 s, au plus 1,0 s |
| Rattrapage de 100 000 événements, démarrage compris | 2,3 s |
| Écrire un événement, sans puis avec l'export (3 × 1 000) | médianes de 3,2 à 3,6 ms dans les deux cas ; aucun surcoût visible |

Ces durées ne comptent ni réseau ni écriture sur disque du collecteur.

**Mise en œuvre — incrément (b) (24 décembre 2026)**

Choix faits en codant, tous renversables :

- **Avec la base, chaque ligne est comparée champ par champ**, pas seulement par son hash. Sans la clé, rien d'autre ne montre qu'une ligne a été modifiée dans le SIEM en gardant son hash.
- **Les lignes se lisent dans n'importe quel ordre**, en double, et avec les champs que le SIEM ajoute. Deux lignes différentes sous un même numéro sont un refus.
- **Les battements comptent** : si l'un annonce une ligne qui n'est pas là, la fin manque. Sans aucun battement, l'outil prévient qu'il ne peut pas le savoir.
- **Un événement parti de la base n'est accepté que tout au début** des lignes, et seulement si la base commence juste après : c'est la forme d'un archivage. Ces lignes ne sont pas comparées, et un `WARNING` le dit.
- **L'outil dit `linked`**, jamais « vérifié ». Il ne lit pas les détails des événements : le rôle de base n'en a pas besoin.

Vérifié avec le vrai binaire et PostgreSQL : tous les événements réécrits avec la vraie clé et un nouveau fichier d'ancres sont acceptés par `verify-chain` et refusés par `verify-export`. 40 mutations : 38 tuées, 2 sans effet possible (l'entrée est refusée quand même).

Mesuré dans le conteneur de développement, sur 100 000 lignes : 1,6 à 2,1 s sans la base, 1,5 à 2,4 s avec elle.

**Mise en œuvre — incrément (c) (24 décembre 2026)**

Choix faits en codant, tous renversables :

- **Vector 0.64.0 comme collecteur éprouvé**, image figée par son empreinte, avec la configuration livrée (`deploy/siem/vector.yaml`). Il ne sert qu'au test et au guide : rien dans le produit n'en dépend.
- **Les règles sont des requêtes PostgreSQL** (`deploy/siem/rules.sql`), à traduire. Écrire du Splunk ou de l'Elastic sans pouvoir l'essayer aurait livré des règles non prouvées.
- **Cinq règles au lieu des deux annoncées** : s'ajoutent la fin manquante, le numéro réutilisé et le changement d'export.

Vérifié avec un vrai Vector, un vrai Audit Service et PostgreSQL : sans certificat de l'autorité, rien n'entre ; tué trois fois pendant l'envoi, il ne manque aucune ligne ; s'il ne peut plus écrire, il répond `500` et tout repart une fois réparé ; `verify-export` accepte ses fichiers. **Sans `acknowledgements`, Vector répond `200` et perd la ligne** : la perte est vue par la règle et par `verify-export`. 19 mutations sur les règles et la configuration, toutes tuées ; deux conditions sans effet ont été retirées des règles.

Limite constatée : Vector n'appelle pas `fsync` avant de répondre. Une coupure de courant du collecteur peut donc perdre les dernières lignes.

# Analyse des écarts d'architecture — OpenBastion

**Date :** 20 décembre 2026  
**Branche :** `docs/reference-audit-2026-12`  
**Statut :** propositions d'analyse à valider ; aucune décision d'architecture nouvelle n'est réputée acceptée.

## 1. Synthèse

OpenBastion dispose déjà d'une architecture microservices et de plusieurs garanties fortes : secrets isolés du control plane, enregistrement fail-closed, identité interne mTLS, décisions centralisées, migrations immuables et audit cryptographique.

Les écarts prioritaires sont surtout des écarts de complétude, d'opérationnalisation et de cohérence documentaire :
- le noyau Database Proxy PostgreSQL n'est pas encore un proxy déployable ;
- le workflow livré est spécialisé N+1, pas un moteur générique ;
- l'intégrité AEAD des entrées Command Recorder ne garantit pas encore l'ordre/exhaustivité du flux complet ;
- le mécanisme d'archivage cryptographique ne prouve pas à lui seul l'immutabilité opérationnelle du backend ;
- ABAC/ReBAC, Agent Framework et multi-tenancy doivent être formalisés sans introduire de frontières d'autorité concurrentes ;
- les documents d'état contiennent des descriptions obsolètes.

## 2. Diagramme de l'architecture actuelle et points d'extension

```mermaid
flowchart TB
    subgraph Edge["Edge / Clients"]
      Admin["Admin UI"]
      Portal["User Portal"]
      CLI["CLI / SDK"]
      Desktop["Desktop (futur)"]
    end

    subgraph Access["Access Plane"]
      GW["API Gateway"]
      AuthN["Authentication"]
      AuthZ["Authorization"]
      Broker["Session Broker"]
      Workflow["Workflow Service"]
    end

    subgraph DataPlane["Protocol Data Plane"]
      SSH["SSH Proxy"]
      Screen["RDP / VNC Proxy"]
      DB["Database Proxy (noyau partiel)"]
      Agent["Agent Framework (à concevoir)"]
    end

    subgraph Secrets["Secrets Plane"]
      Vault["Password Vault"]
      KMS["Transit / KMS"]
    end

    subgraph Evidence["Evidence Plane"]
      Cmd["Command Recorder"]
      Video["Video Recorder"]
      Audit["Audit Service"]
      Object["Object / Archive Storage"]
      Search["Search projection (cible)"]
    end

    Admin --> GW
    Portal --> GW
    CLI --> GW
    Desktop --> GW
    GW --> AuthN
    GW --> AuthZ
    GW --> Broker
    Broker --> AuthZ
    Broker --> Workflow
    Broker --> Vault
    Broker --> SSH
    Broker --> Screen
    Broker --> DB
    SSH --> Vault
    Screen --> Vault
    DB --> Vault
    SSH --> Cmd
    Screen --> Video
    DB --> Cmd
    Cmd --> Audit
    Video --> Audit
    Broker --> Audit
    Workflow --> Audit
    Vault --> KMS
    Audit --> Object
    Audit --> Search
```

Le diagramme est une vue conceptuelle des responsabilités. Les flèches ne constituent pas une spécification exhaustive des transports ou de l'ordre des appels. Les liens futurs (Agent Framework, Search projection) sont marqués comme cibles et ne doivent pas être interprétés comme des capacités livrées.

## 3. Registre des écarts

| ID | Écart | État observé | Risque | Action |
|---|---|---|---|---|
| GAP-001 | Documentation de maturité désynchronisée | known-gaps contredit certains services et proxys présents | Décisions et communication fondées sur une information obsolète | Réconcilier doc avec code, tests, configuration et ADR |
| ~~GAP-002~~ | ~~Database Proxy non opérationnel~~ : fermé | Relevé avant : parser, contrôle et tickets présents, écouteur et connexion à la cible absents | Aucun de cet écart | [ADR-0237](../adr/0237-une-base-de-donnees-s-interroge-depuis-la-console-et-le-proxy-parle-seul-a-la-cible.md) livré les 26 et 27 décembre 2026 : ateliers de la console et clients natifs |
| GAP-003 | Workflow non générique | N+1 spécialisé livré | Surpromesse de fonctions avancées | Contrat générique avant extension |
| GAP-004 | ~~Enregistrements sans preuve de séquence complète~~ | Fermé par ADR-0218 (accepté le 20 décembre 2026) : chaîne des entrées du Command Recorder, manifeste vidéo, checkpoints externes vérifiés avant replay | ~~Suppression/réordonnancement non détecté~~ | Voir [`2026-12-recording-integrity-audit.md`](2026-12-recording-integrity-audit.md) |
| GAP-005 | Immutabilité d'archives non démontrée | Hash/checkpoint/lecture de retour présents ; ADR-0219 et ADR-0220 (acceptés) couvrent le bucket vidéo verrouillé en Compliance, et excluent explicitement les archives d'audit et le fichier d'ancres | Suppression externe possible selon backend et IAM | Définir backend WORM, séparation des rôles et restauration ; pour les archives d'audit, voir [ADR-0230](../adr/0230-les-points-de-controle-et-les-archives-d-audit-sont-signes-et-copies-dans-un-stockage-verrouille.md), mis en œuvre le 23 décembre 2026, désactivé par défaut : tête de la chaîne et archives signées et copiées dans un bucket verrouillé |
| GAP-006 | Modèle Authorization limité | rôle + ressource + action + wildcard terminal, et trois conditions sur un `allow` de session | Refermé pour l'horaire, le réseau et le second facteur | [ADR-0236](../adr/0236-une-politique-qui-donne-un-acces-peut-porter-des-conditions.md) accepté et livré le 26 décembre 2026 : conditions d'horaire, de réseau et de second facteur sur un `allow` ; pas de ReBAC |
| GAP-007 | ~~Multi-tenancy non démontré~~ **Fermé le 29 décembre 2026 par [ADR-0239](../adr/0239-une-installation-par-client-et-chaque-base-connait-la-sienne.md)** : une installation par client | Schéma MVP sans isolation tenant complète | Fuite inter-tenant | [Modèle de menace](../security/threat-model-installation-isolation.md) et preuve d'isolation : livrés |
| GAP-008 | Agent Framework à concevoir | Concept cible ; aucun code | Contournement ou compromission d'agent | [ADR-0250](../adr/0250-un-agent-installe-dans-un-site-isole-ouvre-les-connexions-vers-ses-cibles.md) **proposé** le 31 décembre 2026 : agent réseau, enrôlement, révocation, tunnels. La collecte sur les hôtes reste à part (ADR-0107) |
| GAP-009 | Search avancé cible | PostgreSQL source de vérité, OpenSearch cible | Recherche non homogène / index incohérent | Projection reconstructible, outbox et backfill |
| GAP-010 | Couverture identités à qualifier | OIDC/LDAP/MFA présents à différents degrés | Confusion entre connecteur annoncé et parcours complet | Matrice connecteur × fonction × test |
| GAP-011 | Déploiement HA / PRA à prouver | Plusieurs composants stateful et stockage objet | Perte de preuves ou interruption de service | [ADR-0241](../adr/0241-openbastion-s-installe-sur-kubernetes-par-un-chart-et-l-effet-de-chaque-panne-est-eprouve.md) accepté et livré le 30 décembre 2026 : chart Kubernetes, chaque panne jouée sur k3s à trois nœuds. Reste à l'exploitant : la haute disponibilité des dépendances |
| GAP-012 | Frontend benchmark à formaliser | UI React/TypeScript et tokens existants | Réécriture visuelle inutile ou incohérence UX | Benchmark des parcours, pas des copies d'écran |
| ~~GAP-013~~ | ~~Connexion de session sans garde d'adresse~~ : fermé, `pkg/targetdial` | `net.Dial` / `DialContext` directs : SSH (`ssh_server.go:148`, `ssh_terminal.go:180`, `ssh_sftp.go:150`), RDP (`pkg/rdp/transport.go:99`), VNC (`pkg/vnc/client.go:128`) ; seul `ssh_tunnel.go` refuse boucle locale et lien local | Un compte dont l'hôte résout vers `127.0.0.1`, `169.254.169.254` ou un service interne fait du proxy un pivot réseau ; l'épinglage (ADR-0039) bloque l'envoi du secret, pas l'ouverture de la socket | ADR-0222 mis en œuvre |
| ~~GAP-014~~ | ~~Aucune réévaluation des sessions ouvertes~~ : fermé par un balayage et des événements | Relevé avant : le Broker décidait à l'ouverture ; aucune route d'invalidation, aucun vérificateur périodique | Un droit retiré, un utilisateur verrouillé ou un compte désactivé laisse la session vivre jusqu'à son expiration | ADR-0223, mis en œuvre |
| ~~GAP-015~~ | ~~Pas de terminaison groupée des sessions actives~~ : fermé | La liste réelle existe (`GET /sessions/search`, ADR-0198) ; l'écran simulé qui la doublait est supprimé depuis le 23 décembre 2026 (ADR-0195) | Terminaison au cas par cas | [ADR-0224](../adr/0224-plusieurs-sessions-actives-se-terminent-en-un-geste-avec-un-motif.md) accepté ; livré le 23 décembre 2026, serveur et Admin UI : **fermé** |
| GAP-016 | ~~Journal d'audit non lisible depuis l'Admin UI~~ (fermé) | `/audit/events` est servi par la Gateway et lu par l'onglet Journal de l'Admin UI depuis le 23 décembre 2026 (ADR-0212) | Aucun | Mis en œuvre |
| GAP-017 | Pas d'explication ni de simulation de décision | Le PDP rend allow/deny sans la politique décisive | Support et revue d'accès à l'aveugle | [ADR-0225](../adr/0225-une-decision-s-explique-et-une-politique-s-essaie-avant-d-etre-creee.md) accepté le 24 décembre 2026 ; (a) livré : création auditée, verrouillage de l'auteur refusé, refus sans nom ; (b) livré : liste, explication et simulation par l'API ; (c) livré : écran ; ne dépend pas de GAP-006 |
| GAP-018 | Mot de passe seul vers les cibles SSH | Pas de certificat signé par session | Secret statique à faire tourner | [ADR-0226](../adr/0226-une-session-ssh-s-ouvre-avec-un-certificat-ephemere-propre-au-compte.md) accepté le 24 décembre 2026 et livré |
| GAP-019 | Pas d'export SIEM général | Outbox limitée aux webhooks d'alerte | Corrélation impossible, perte non détectable côté SIEM | [ADR-0227](../adr/0227-le-journal-d-audit-s-exporte-vers-un-siem-dans-l-ordre-et-une-perte-s-y-voit.md) accepté et livré : export, reprise, alertes, vérification hors ligne, collecteur éprouvé et règles SIEM |
| GAP-020 | Politique de commande partielle | Commandes SSH permises, signalées, refusées ou mises en revue par compte (ADR-0228) | Aucun de cet écart | ADR-0228 livré : incréments (a), (b) et (c) |
| GAP-021 | Utilisateurs gérés par la CLI seulement | `user disable`, `enable` et `set-roles` livrés (ADR-0229 (a)) : refus à chaque connexion et à chaque requête. Annuaires LDAP et AD relus toutes les 15 minutes (ADR-0229 (b)). Routes publiques, droit par rôle, second facteur et code d'activation (ADR-0229 (c)). Écran de l'Admin UI (ADR-0229 (d)). Le mapping des groupes vers les rôles existe (`role_map_file`), contrairement à la première version de cette ligne | Un groupe retiré chez un fournisseur OIDC n'a d'effet qu'à la connexion suivante | [ADR-0229](../adr/0229-un-utilisateur-se-desactive-et-ses-roles-se-reverifient-tant-que-son-jeton-vit.md) accepté et livré ; complète GAP-010 |

## 4. Dépendances et ordre de résolution

```mermaid
flowchart TD
    Docs["GAP-001 : Source de vérité documentaire"]
    DB["GAP-002 : Database Proxy opérationnel"]
    Rec["GAP-004 : Intégrité des recordings"]
    Archive["GAP-005 : Archivage immuable et restauration"]
    Auth["GAP-006 : Modèle Authorization"]
    Tenant["GAP-007 : Multi-tenancy"]
    Agent["GAP-008 : Agent Framework"]
    Search["GAP-009 : Search"]
    Identity["GAP-010 : Connecteurs identité"]
    HA["GAP-011 : HA / PRA"]

    Docs --> DB
    Docs --> Rec
    Docs --> Archive
    Docs --> Auth
    Auth --> Tenant
    Auth --> Agent
    Rec --> Archive
    Archive --> HA
    DB --> HA
    Tenant --> Search
    Identity --> Auth
```

Ce graphe indique des dépendances de conception, pas une contrainte stricte de livraison. Les activités de vérification et de documentation peuvent être parallélisées lorsque les contrats sont stables.

## 5. Propositions d'architecture à instruire

### 5.1 Enregistrements : intégrité du flux

Étudier un modèle commun d'enveloppe de session :
- identifiant de session et protocole ;
- numéro de séquence monotone ;
- timestamp monotone/UTC et politique de tolérance ;
- hash précédent et hash courant ;
- identifiant de clé et algorithme ;
- bornes de chunk et marqueurs de fin ;
- preuve d'acquittement avant l'action qui doit être enregistrée.

Le modèle doit prendre en charge les flux concurrents (clavier, écran, clipboard, transfert) sans imposer un ordre artificiel qui détruirait la sémantique du protocole. Il faut définir une séquence par flux et une preuve de manifeste global si nécessaire.

### 5.2 Archivage et stockage immuable

Séparer les garanties :
1. intégrité cryptographique des événements ;
2. authenticité des checkpoints ;
3. immutabilité du stockage ;
4. séparation des identités d'administration ;
5. restauration vérifiable ;
6. rétention et suppression conforme.

Un bucket S3 compatible ne signifie pas automatiquement Object Lock/WORM. Les capacités et garanties du fournisseur doivent être vérifiées. Les droits de suppression, de rétention et de gestion de clés doivent être séparés.

### 5.3 Authorization ABAC/ReBAC

Proposition de contexte canonique à évaluer :
- Subject : identité vérifiée, groupes et rôles issus d'une source de confiance ;
- Action : action métier normalisée ;
- Resource : ressource et propriétaire de domaine ;
- Context : MFA, appareil, risque, heure, réseau, ticket, posture ;
- Decision : allow/deny, raison stable, version de politique et obligations.

Aucune décision ne doit reposer sur un attribut fourni directement par le navigateur sans validation. Les données de contexte sensibles doivent être minimisées et leur provenance prouvée.

### 5.4 Multi-tenancy

> **Décidé le 29 décembre 2026** ([ADR-0239](../adr/0239-une-installation-par-client-et-chaque-base-connait-la-sienne.md)) : une installation par client, sans `tenant_id`. Les points ci-dessous y ont leur réponse.

Avant d'ajouter un `tenant_id` global dans toutes les tables, définir :
- tenant comme frontière d'administration et de politique ;
- modèle d'identité globale vs identité locale au tenant ;
- isolation des secrets et clés ;
- isolation des enregistrements et objets ;
- isolation des index, cache, exports et notifications ;
- opérateur global vs administrateur tenant ;
- règles de délégation et accès break-glass ;
- migration d'une installation mono-tenant existante.

Tester les fuites via IDOR, filtres SQL oubliés, clés de cache, index de recherche, URL d'objets et tâches asynchrones.

### 5.5 Agent Framework

L'agent doit être un endpoint de données à capacité bornée :
- identité mTLS à courte durée de vie ;
- enrôlement et rotation de certificat ;
- révocation et quarantaine ;
- liste d'autorisation de destinations ;
- canal de contrôle séparé du canal de session ;
- authentification des commandes du control plane ;
- mises à jour signées ;
- audit des actions ;
- aucune autorité locale de politique qui puisse outrepasser Authorization.

## 6. Critères d'acceptation transverses

Une proposition ne passe en implémentation que si :
- propriétaire de données et service responsable sont explicites ;
- le contrat public/interne est défini ;
- les identités d'appelant sont authentifiées ;
- les secrets ne traversent pas le control plane ;
- le comportement d'échec est explicite et fail-closed pour les opérations sensibles ;
- l'audit et l'enregistrement requis sont intégrés ;
- les limites et budgets de ressources sont documentés ;
- migrations additives et réversibilité opérationnelle sont prévues ;
- tests négatifs, concurrence, reprise et sécurité sont définis ;
- les docs de maturité sont mises à jour avec les preuves CI.

## 7. Ordre proposé

**Lot A — Réconciliation et preuves**
- GAP-001 documentation ;
- ~~GAP-004 intégrité des enregistrements~~ (ADR-0218) ;
- GAP-005 archivage/restauration ;
- GAP-013 garde d'adresse cible et GAP-014 réévaluation des sessions ouvertes (ajoutés le 22 décembre 2026 : ils prolongent deux invariants et passent avant toute extension).

**Lot B — Parcours protocolaires**
- GAP-002 Database Proxy PostgreSQL ;
- tests réels et intégration Vault/Recorder.

**Lot C — Gouvernance**
- GAP-006 Authorization ;
- GAP-003 workflow générique si besoin confirmé ;
- GAP-007 multi-tenancy.

**Lot D — Plateforme**
- GAP-008 Agent Framework ;
- GAP-010 connecteurs ;
- GAP-009 recherche ;
- GAP-011 HA/PRA.

**Lot E — Expérience et écosystème**
- GAP-012 UX ;
- SDK, CLI et Desktop selon contrats stables.

Les lots sont une proposition de séquencement et ne changent aucun jalon existant sans décision du propriétaire.

**Lot B** reçoit aussi GAP-018 (certificats éphémères) ; **Lot C** reçoit GAP-017, GAP-020 et GAP-021 ; **Lot E** reçoit GAP-015, GAP-016 et GAP-019. GAP-013 précède tout nouveau proxy, PostgreSQL compris.

## 8. Compléments du 22 décembre 2026 : propositions d'ADR

Ces propositions résultent d'une seconde lecture des neuf dépôts, à des commits fixés (voir [`2026-12-reference-audit.md`](2026-12-reference-audit.md), section 10), confrontée au `main` du 22 décembre 2026. Les numéros d'origine (0221 à 0229) ont été décalés d'un rang le même jour, ADR-0221 étant pris par la restauration vidéo. **[ADR-0222](../adr/0222-toute-connexion-vers-une-cible-passe-par-une-garde-d-adresse-commune.md) et [ADR-0223](../adr/0223-une-session-ouverte-est-reevaluee-et-coupee-quand-son-droit-disparait.md) ont été acceptés par le propriétaire le 22 décembre 2026** ; ADR-0224 a été accepté le 23 décembre 2026 ; ADR-0230 et ADR-0229 ont été acceptés le même jour ; l'état de chacun est dans son fichier ; ADR-0227 a été accepté le 24 décembre 2026 ; ADR-0226 a été accepté le même jour ; les numéros 0225 et 0228 restent provisoires. Un ADR proposé n'autorise aucune implémentation.

```mermaid
flowchart LR
    G13["GAP-013 garde d'adresse<br/>ADR-0222"] --> DB["GAP-002 proxy PostgreSQL"]
    G13 --> AG["GAP-008 agents"]
    G13 --> G18["GAP-018 certificats SSH<br/>ADR-0226"]
    G14["GAP-014 reevaluation<br/>ADR-0223"] --> G15["GAP-015 sessions actives<br/>ADR-0224"]
    G06["GAP-006 conditions<br/>ADR-0236"] -. "contexte supposé" .-> G17["GAP-017 explication<br/>ADR-0225"]
    G06 --> G14
    G21["GAP-021 annuaire<br/>ADR-0229"] --> G14
    G16["GAP-016 journal lisible<br/>ADR-0212"] --> G19["GAP-019 SIEM<br/>ADR-0227"]
    G05["GAP-005 archives"] --> G29["ADR-0230 checkpoints signes"]
    G29 --> G19
    W["GAP-003 workflow"] --> G20["GAP-020 politiques de commande<br/>ADR-0228"]
```

### ADR-0222 (accepté) — Toute connexion vers une cible passe par une garde d'adresse commune, appliquée après la résolution

Rédigé : [ADR-0222](../adr/0222-toute-connexion-vers-une-cible-passe-par-une-garde-d-adresse-commune.md). Ce que la relecture du code a changé par rapport à la première proposition :

- la garde vit dans un module à part, `pkg/targetdial`, et non dans `pkg/proxycore`, dont `pkg/rdp`, `pkg/vnc` et le Password Vault ne dépendent pas ;
- deux chemins de plus sont couverts : la rotation du Password Vault (`ssh_target.go:36`) et les KDC Kerberos ;
- la table des tunnels ne se généralise pas telle quelle : elle accepte une IPv4 interdite contenue dans une IPv6 (NAT64, 6to4) ;
- les adresses des services OpenBastion ne se devinent pas : l'exploitant les déclare.

### ADR-0223 (accepté) — Une session ouverte est réévaluée, et coupée quand le droit qui l'a ouverte disparaît

Rédigé : [ADR-0223](../adr/0223-une-session-ouverte-est-reevaluee-et-coupee-quand-son-droit-disparait.md). Ce que la relecture du code a changé par rapport à la première proposition :

- `connect` et l'approbation ne revérifient pas le droit du demandeur : ils sont couverts aussi ;
- le balayage se livre d'abord, les événements ensuite, sur mesure ;
- une panne de l'audit ne retarde pas une coupure (ADR-0017), et une réévaluation positive n'écrit rien à l'audit ;
- la désactivation d'un utilisateur est venue après, avec l'incrément (a) d'ADR-0229 (GAP-021).

### [ADR-0224](../adr/0224-plusieurs-sessions-actives-se-terminent-en-un-geste-avec-un-motif.md) (accepté le 23 décembre 2026) — Plusieurs sessions actives se terminent en un geste, avec un motif et un résultat par session

L'ADR fait foi. Par rapport à ce qui était proposé ici :

- pas de seconde liste : `GET /sessions/search` la donne déjà (ADR-0198) ;
- l'audit s'écrit après la coupure, pas avant (ADR-0017) ;
- le budget, non chiffré jusque-là : un jeton par tranche de 10 sessions entamée.

### [ADR-0225](../adr/0225-une-decision-s-explique-et-une-politique-s-essaie-avant-d-etre-creee.md) (accepté le 24 décembre 2026) — Une décision d'accès s'explique, et une politique s'essaie avant d'être créée

- **Contexte.** GAP-017. La rédaction a montré que créer une politique n'est pas audité, qu'un `403` nomme la politique à l'utilisateur refusé, et qu'un `deny` sur son propre rôle verrouille la plateforme.
- **Décision.** `explain` rend toutes les politiques qui comptent, par la même évaluation que `CheckAccess`. `simulate` essaie une politique candidate sans l'enregistrer. `GET /policies` est enfin servie. Lectures auditées, sous `authz:policy:read`.
- **Écarts avec la première proposition.** Pas de `GET /me/access` ; une candidate à la fois, pas un jeu ; GAP-006 n'est pas un préalable.
- **Référence.** Orion Belt (`explain.go`), simulation de BastionOS.

### [ADR-0226](../adr/0226-une-session-ssh-s-ouvre-avec-un-certificat-ephemere-propre-au-compte.md) (accepté le 24 décembre 2026) — Une session SSH peut s'ouvrir avec un certificat éphémère, propre au compte, à la place d'un mot de passe

- **Contexte.** GAP-018. La rédaction a mesuré qu'un certificat au nom Unix (`root`) ouvre toutes les cibles qui font confiance à l'autorité.
- **Décision.** La paire Ed25519 naît dans le proxy ; le moteur SSH d'OpenBao signe la clé publique pour 60 s, au nom **du compte OpenBastion** ; la réponse est vérifiée et auditée avant d'être rendue ; l'épinglage de la cible reste obligatoire ; aucun repli sur un mot de passe.
- **Écarts avec la première proposition.** Le nom inscrit n'est plus celui du compte Unix ; une ligne d'autorité par compte sur la cible ; 60 s au lieu de 5 minutes.
- **Référence.** Werbot, Warpgate, JumpServer, BastionOS.

### [ADR-0227](../adr/0227-le-journal-d-audit-s-exporte-vers-un-siem-dans-l-ordre-et-une-perte-s-y-voit.md) (accepté et livré le 24 décembre 2026) — Le journal d'audit s'exporte en continu vers un collecteur SIEM, dans l'ordre, et une perte s'y voit

- **Contexte.** GAP-019. La rédaction a montré que syslog sur TLS perd des messages sans erreur quand le récepteur meurt : « au moins une fois » n'y est pas tenable.
- **Décision.** Un curseur sur `audit_events`, des lots NDJSON en HTTPS, le numéro et le hash de la chaîne sur chaque ligne, un battement toutes les 60 s, un mois non livré qui reste en base.
- **Écarts de l'ADR rédigé.** Pas d'outbox par puits, pas de syslog, de CEF ni d'OCSF dans le service, pas de route `/audit/sinks` ; l'alerte passe par ADR-0045, car celles d'ADR-0117 appartiennent à une session.
- **Référence.** Werbot (`audit/export`), JumpServer.

### [ADR-0228](../adr/0228-les-politiques-de-commande-ssh-sont-un-garde-fou-applique-par-le-proxy.md) (accepté le 25 décembre 2026) — Les politiques de commande SSH sont un garde-fou appliqué par le proxy

- **Décision.** Une politique par compte SSH : `allow`, `alert`, `review` ou `deny` par programme, jugée par analyse syntaxique avant l'Entrée. Une ligne illisible est refusée. Présenté comme un garde-fou, pas comme une frontière de sécurité.
- **Écarts de l'ADR rédigé.** Pas de classes de risque ; pas d'`exec` à classer, le proxy les refuse déjà ; une politique bloquante ne transmet pas les touches que le proxy ne sait pas suivre (complétion, historique), sinon elles la contourneraient.
- **Accepté avec lui.** La dépendance `mvdan.cc/sh/v3` (BSD-3-Clause) et cette perte de confort.

### [ADR-0229](../adr/0229-un-utilisateur-se-desactive-et-ses-roles-se-reverifient-tant-que-son-jeton-vit.md) (accepté le 23 décembre 2026) — Un utilisateur se crée, change de rôles et se désactive par l'API publique

- **Contexte.** GAP-021. La rédaction a montré qu'un compte désactivé pouvait encore se connecter ; l'incrément (a), livré, le ferme ; l'incrément (b), livré, relit les annuaires ; l'incrément (c), livré, ouvre les routes publiques ; l'incrément (d), livré, est l'écran.
- **Décision.** Refus partout, y compris pour un jeton déjà émis ; routes publiques avec un droit par rôle, second facteur pour ce qui donne un accès, audit ; annuaire LDAP relu toutes les 15 minutes ; suppression logique ; la CLI reste l'amorçage et le secours.
- **Écart de l'ADR rédigé.** Pas de table de groupes : les tables de groupes vers rôles existent déjà par fournisseur, et un groupe local ferait double emploi avec un rôle. Un compte OIDC n'est pas relu entre deux connexions.

### [ADR-0230](../adr/0230-les-points-de-controle-et-les-archives-d-audit-sont-signes-et-copies-dans-un-stockage-verrouille.md) (accepté le 23 décembre 2026) — Les points de contrôle de la chaîne d'audit sont signés par Transit et copiés hors de l'hôte

- **Contexte.** GAP-005, hors du périmètre d'ADR-0219. BastionOS signe ses points de contrôle d'audit par Transit ; Vauban scelle son journal par Ed25519.
- **Décision.** À intervalle réglable et à chaque archive, un point de contrôle (séquence, empreinte de tête, horodatage) est signé par une clé Transit `sign` distincte de la clé HMAC, puis écrit dans un bucket verrouillé comme celui d'ADR-0219. `verify-archive` accepte la clé publique.
- **Limite.** La troncature après le dernier point reste indétectable ; l'intervalle la borne.
- **Écart de l'ADR rédigé.** Il copie aussi les archives elles-mêmes : un point de contrôle dit qu'une archive manque, il ne la rend pas.

### Décisions qui reviennent au propriétaire

| Décision | Proposition (renversable) |
|---|---|
| Nouveaux microservices pour Kubernetes et HTTP(S) | un service par protocole, comme `ssh-proxy` et `rdp-vnc-proxy` ; ADR dédié avant tout code |
| Dépendance `mvdan.cc/sh` pour ADR-0228 | acceptée le 25 décembre 2026 : analyseur éprouvé, licence compatible |
| Ordre | ADR-0222 et ADR-0223 d'abord, puis l'acceptation d'ADR-0212 et ADR-0195, puis ADR-0224 |

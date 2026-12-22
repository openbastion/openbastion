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
| GAP-002 | Database Proxy non opérationnel | Parser/contrôle/tickets présents, listener/upstream absents | Exposition prématurée ou faux sentiment de capacité | Terminer le parcours TLS/Vault/Recorder/upstream |
| GAP-003 | Workflow non générique | N+1 spécialisé livré | Surpromesse de fonctions avancées | Contrat générique avant extension |
| GAP-004 | ~~Enregistrements sans preuve de séquence complète~~ | Fermé par ADR-0218 (accepté le 20 décembre 2026) : chaîne des entrées du Command Recorder, manifeste vidéo, checkpoints externes vérifiés avant replay | ~~Suppression/réordonnancement non détecté~~ | Voir [`2026-12-recording-integrity-audit.md`](2026-12-recording-integrity-audit.md) |
| GAP-005 | Immutabilité d'archives non démontrée | Hash/checkpoint/lecture de retour présents ; ADR-0219 et ADR-0220 (acceptés) couvrent le bucket vidéo verrouillé en Compliance, et excluent explicitement les archives d'audit et le fichier d'ancres | Suppression externe possible selon backend et IAM | Définir backend WORM, séparation des rôles et restauration ; pour les archives d'audit, voir la proposition ADR-0229 (section 8) |
| GAP-006 | Modèle Authorization limité | rôle + ressource + action + wildcard terminal | Besoin de contexte fin non couvert par le modèle actuel | ADR ABAC/ReBAC centralisé |
| GAP-007 | Multi-tenancy non démontré | Schéma MVP sans isolation tenant complète | Fuite inter-tenant | Modèle de menace et preuve d'isolation |
| GAP-008 | Agent Framework à concevoir | Concept cible | Contournement ou compromission d'agent | Contrat d'enrôlement, mTLS, révocation, tunnels |
| GAP-009 | Search avancé cible | PostgreSQL source de vérité, OpenSearch cible | Recherche non homogène / index incohérent | Projection reconstructible, outbox et backfill |
| GAP-010 | Couverture identités à qualifier | OIDC/LDAP/MFA présents à différents degrés | Confusion entre connecteur annoncé et parcours complet | Matrice connecteur × fonction × test |
| GAP-011 | Déploiement HA / PRA à prouver | Plusieurs composants stateful et stockage objet | Perte de preuves ou interruption de service | Tests de reprise, RPO/RTO et exercices |
| GAP-012 | Frontend benchmark à formaliser | UI React/TypeScript et tokens existants | Réécriture visuelle inutile ou incohérence UX | Benchmark des parcours, pas des copies d'écran |
| GAP-013 | Connexion de session sans garde d'adresse | `net.Dial` / `DialContext` directs : SSH (`ssh_server.go:148`, `ssh_terminal.go:180`, `ssh_sftp.go:150`), RDP (`pkg/rdp/transport.go:99`), VNC (`pkg/vnc/client.go:128`) ; seul `ssh_tunnel.go` refuse boucle locale et lien local | Un compte dont l'hôte résout vers `127.0.0.1`, `169.254.169.254` ou un service interne fait du proxy un pivot réseau ; l'épinglage (ADR-0039) bloque l'envoi du secret, pas l'ouverture de la socket | ADR-0221 proposé (section 8) |
| GAP-014 | Aucune réévaluation des sessions ouvertes | Le Broker décide à l'ouverture ; aucune route d'invalidation, aucun vérificateur périodique | Un droit retiré, un utilisateur verrouillé ou un compte désactivé laisse la session vivre jusqu'à son expiration | ADR-0222 proposé |
| GAP-015 | Pas de liste des sessions actives | `GET /sessions` ne sert que `pending_approval` et `breakglass_review` (`session-broker/internal/interfaces/http.go:258`) ; l'onglet de l'Admin UI est simulé (`Sessions.tsx:484`) | Supervision simulée ; terminaison au cas par cas | ADR-0223 proposé |
| GAP-016 | Journal d'audit non lisible depuis l'Admin UI | `/audit/events` décrit dans `openapi.yaml`, servi par aucun service Go ; onglet simulé (`AuditCompliance.tsx:221`) | Auditeur sans outil ; écran qui ne dit pas la vérité (ADR-0195, proposé) | Accepter ADR-0212 (proposé) |
| GAP-017 | Pas d'explication ni de simulation de décision | Le PDP rend allow/deny sans la politique décisive | Support et revue d'accès à l'aveugle | ADR-0224 proposé, en aval de GAP-006 |
| GAP-018 | Mot de passe seul vers les cibles SSH | Pas de certificat signé par session | Secret statique à faire tourner | ADR-0225 proposé |
| GAP-019 | Pas d'export SIEM général | Outbox limitée aux webhooks d'alerte | Corrélation impossible, perte non détectable côté SIEM | ADR-0226 proposé |
| GAP-020 | Pas de politique de commande | Commandes enregistrées et cherchables, ni filtrées ni mises en revue | Aucun frein aux commandes destructives, pas de quatre yeux | ADR-0227 proposé |
| GAP-021 | Utilisateurs créés par la CLI seulement, sans groupes | `roles TEXT[]`, pas de table de groupes, pas de mapping de groupes IdP | Pas d'administration en libre-service ; un groupe retiré à l'IdP ne retire rien | ADR-0228 proposé, complète GAP-010 |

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

Ces propositions résultent d'une seconde lecture des neuf dépôts, à des commits fixés (voir [`2026-12-reference-audit.md`](2026-12-reference-audit.md), section 10), confrontée au `main` du 22 décembre 2026. **Aucun fichier n'est créé dans `docs/adr/`** ; les numéros 0221 à 0229 sont provisoires et seront réattribués s'ils sont pris d'ici là. Un ADR proposé n'autorise aucune implémentation.

```mermaid
flowchart LR
    G13["GAP-013 garde d'adresse<br/>ADR-0221"] --> DB["GAP-002 proxy PostgreSQL"]
    G13 --> AG["GAP-008 agents"]
    G13 --> G18["GAP-018 certificats SSH<br/>ADR-0225"]
    G14["GAP-014 reevaluation<br/>ADR-0222"] --> G15["GAP-015 sessions actives<br/>ADR-0223"]
    G06["GAP-006 ABAC"] --> G17["GAP-017 explication<br/>ADR-0224"]
    G06 --> G14
    G21["GAP-021 annuaire<br/>ADR-0228"] --> G14
    G16["GAP-016 journal lisible<br/>ADR-0212"] --> G19["GAP-019 SIEM<br/>ADR-0226"]
    G05["GAP-005 archives"] --> G29["ADR-0229 checkpoints signes"]
    G29 --> G19
    W["GAP-003 workflow"] --> G20["GAP-020 politiques de commande<br/>ADR-0227"]
```

### ADR-0221 (proposé) — Toute connexion vers une cible passe par un `Dialer` commun qui refuse les adresses internes après résolution

- **Contexte.** GAP-013. BastionOS (`libs/go/platform/targetguard`) contrôle l'adresse au moment du `connect`, après DNS, ce qui ferme aussi le rebinding. Vauban fait ouvrir la socket par un superviseur qui refuse la boucle locale.
- **Décision.** `pkg/proxycore` expose un `TargetDialer` dont la fonction `net.Dialer.Control` refuse, pour chaque adresse tentée : la boucle locale, l'adresse non spécifiée, le lien local, le multicast, les métadonnées cloud et les adresses des services OpenBastion. Une liste d'exceptions déclarée par installation, lue et auditée au démarrage, couvre les cas légitimes. Les plages privées restent permises par défaut. Tout proxy passe par ce `Dialer`, et un test de structure refuse un `net.Dial` direct sous `services/proxy`.
- **Conséquences.** (+) Un seul point de contrôle, testable par table d'adresses. (−) Une cible légitime sur une plage refusée exige une exception explicite.
- **Alternatives écartées.** Valider l'hôte à la création du compte : contournable par DNS. Faire ouvrir la socket par un processus tiers : sans objet en conteneurs, et `Control` intervient au même moment.
- **Tests.** Résolution vers `127.0.0.1`, `::1`, `169.254.169.254` ou `fe80::1`, puis rebinding : refus et événement `session.target_refused`. Contre-épreuve : sans le contrôle, le test échoue.

### ADR-0222 (proposé) — Une session ouverte est réévaluée quand ce qui l'a autorisée change, et coupée avec un motif audité

- **Contexte.** GAP-014. Casvisor (30 s), BastionOS (battement de cœur), Werbot (60 s et à chaque instantané de politique) et Warpgate (fin de validité d'un rôle) réévaluent.
- **Décision.** Authorization, Authentication et le Password Vault notifient le Broker par une route mTLS d'invalidation, depuis une outbox, sans bus. Le corps porte `{kind, subject, cause_event_id}` et l'émetteur est attribué par son certificat. Le Broker réévalue les sessions actives concernées et termine celles qui ne passent plus, avec le motif `access_revoked`. Un filet périodique réglable rattrape un événement perdu. Un PDP injoignable au-delà d'un seuil termine la session.
- **Conséquences.** (+) Révocation effective en secondes. (−) Charge sur le PDP proportionnelle aux sessions actives : à mesurer avant de fixer les défauts.
- **Alternatives écartées.** Sondage seul : trop lent. Politique compilée et poussée aux proxys (Werbot) : deuxième source de décision, contraire au principe d'autorité unique.

### ADR-0223 (proposé) — La liste des sessions actives est une lecture autorisée du Broker ; la terminaison groupée exige un motif

- **Décision.** `GET /sessions?status=active` (additif, paginé) rend les sessions que l'appelant peut voir. `POST /sessions/terminate` prend au plus 50 identifiants et un motif obligatoire, sous budget d'actions (ADR-0016). Chaque session est autorisée et auditée individuellement avant l'ordre au proxy. L'onglet simulé est retiré.

### ADR-0224 (proposé) — Le PDP explique ses décisions et simule une politique sans la publier

- **Décision.** `explain` rend la décision et les politiques qui l'ont produite. `simulate` évalue un jeu de politiques candidat contre une requête, sans l'enregistrer. `GET /me/access` rend les accès effectifs de l'appelant. Ces routes sont en lecture seule, auditées, et soumises à une action dédiée.
- **Référence.** Orion Belt (`explain.go`), simulation de BastionOS.

### ADR-0225 (proposé) — Le proxy SSH présente à la cible un certificat éphémère signé par la CA SSH d'OpenBao

- **Décision.** Un compte peut être de type `ssh-certificate`. Le proxy génère une paire Ed25519 en mémoire protégée (ADR-0115). Le Vault fait signer la clé publique par le moteur SSH d'OpenBao, avec le principal du compte et une durée au plus égale au minimum de la session restante et de 5 minutes. La clé privée ne quitte jamais le proxy (ADR-0003). L'épinglage de la clé d'hôte reste obligatoire.
- **Référence.** Werbot, Warpgate, JumpServer, BastionOS.

### ADR-0226 (proposé) — L'audit s'exporte vers des puits SIEM, dans l'ordre, au moins une fois, avec attestation chaînée

- **Décision.** Puits syslog TLS (RFC 5424 sur RFC 5425, certificat vérifié) ou HTTPS. Formats CEF et OCSF. Une outbox par puits garantit l'ordre ; chaque message porte sa séquence dans le puits et l'empreinte du précédent, pour qu'une perte soit détectable côté SIEM. Un puits en échec ne bloque jamais le service : il lève une alerte durable (ADR-0117) et alimente un compteur de retard.
- **Référence.** Werbot (`audit/export`), JumpServer.

### ADR-0227 (proposé) — Les politiques de commande sont une aide à l'audit appliquée par le proxy ; une commande illisible est refusée

- **Décision.** Un nouveau paquet `pkg/cmdpolicy` classe chaque `exec` et chaque ligne validée par analyse syntaxique shell, en classes de risque. L'issue est `allow`, `alert`, `deny` ou `review`. La revue passe par le Workflow Service, avec refus à l'expiration. Une ligne non reconstructible donne `deny` (leçon d'OneTerm). L'interface le présente comme une aide à l'audit, pas comme une frontière de sécurité.
- **À décider.** **Dépendance nouvelle** : l'analyseur `mvdan.cc/sh` (BSD-3-Clause).

### ADR-0228 (proposé) — Utilisateurs et groupes s'administrent par l'API publique ; les groupes d'un IdP se résolvent en rôles

- **Décision.** Authentication détient des tables de groupes et d'appartenances. Le CRUD public est soumis à un budget d'actions, à une MFA récente (ADR-0134) et à l'audit. Un mapping déclaratif relie les groupes OIDC/LDAP aux groupes, et une resynchronisation périodique retire les appartenances disparues ; une perte de groupe déclenche ADR-0222. La CLI reste le moyen d'amorçage, et la suppression d'un utilisateur est logique (à confirmer par le propriétaire).

### ADR-0229 (proposé) — Les points de contrôle de la chaîne d'audit sont signés par Transit et copiés hors de l'hôte

- **Contexte.** GAP-005, hors du périmètre d'ADR-0219. BastionOS signe ses points de contrôle d'audit par Transit ; Vauban scelle son journal par Ed25519.
- **Décision.** À intervalle réglable et à chaque archive, un point de contrôle (séquence, empreinte de tête, horodatage) est signé par une clé Transit `sign` distincte de la clé HMAC, puis écrit dans un bucket verrouillé comme celui d'ADR-0219. `verify-archive` accepte la clé publique.
- **Limite.** La troncature après le dernier point reste indétectable ; l'intervalle la borne.

### Décisions qui reviennent au propriétaire

| Décision | Proposition (renversable) |
|---|---|
| Nouveaux microservices pour Kubernetes et HTTP(S) | un service par protocole, comme `ssh-proxy` et `rdp-vnc-proxy` ; ADR dédié avant tout code |
| Dépendance `mvdan.cc/sh` pour ADR-0227 | l'accepter : analyseur éprouvé, licence compatible |
| Ordre | ADR-0221 et ADR-0222 d'abord, puis l'acceptation d'ADR-0212 et ADR-0195, puis ADR-0223 |

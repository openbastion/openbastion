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
| GAP-004 | Enregistrements sans preuve de séquence complète | AEAD par entrée, pas de chaîne de lignes | Suppression/réordonnancement non détecté | Concevoir manifeste/chaîne d'intégrité |
| GAP-005 | Immutabilité d'archives non démontrée | Hash/checkpoint/lecture de retour présents | Suppression externe possible selon backend et IAM | Définir backend WORM, séparation des rôles et restauration |
| GAP-006 | Modèle Authorization limité | rôle + ressource + action + wildcard terminal | Besoin de contexte fin non couvert par le modèle actuel | ADR ABAC/ReBAC centralisé |
| GAP-007 | Multi-tenancy non démontré | Schéma MVP sans isolation tenant complète | Fuite inter-tenant | Modèle de menace et preuve d'isolation |
| GAP-008 | Agent Framework à concevoir | Concept cible | Contournement ou compromission d'agent | Contrat d'enrôlement, mTLS, révocation, tunnels |
| GAP-009 | Search avancé cible | PostgreSQL source de vérité, OpenSearch cible | Recherche non homogène / index incohérent | Projection reconstructible, outbox et backfill |
| GAP-010 | Couverture identités à qualifier | OIDC/LDAP/MFA présents à différents degrés | Confusion entre connecteur annoncé et parcours complet | Matrice connecteur × fonction × test |
| GAP-011 | Déploiement HA / PRA à prouver | Plusieurs composants stateful et stockage objet | Perte de preuves ou interruption de service | Tests de reprise, RPO/RTO et exercices |
| GAP-012 | Frontend benchmark à formaliser | UI React/TypeScript et tokens existants | Réécriture visuelle inutile ou incohérence UX | Benchmark des parcours, pas des copies d'écran |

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
- GAP-004 intégrité des enregistrements ;
- GAP-005 archivage/restauration.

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

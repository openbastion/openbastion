# Feuille de route d'intégration des références — OpenBastion

**Date :** 20 décembre 2026  
**Branche :** `docs/reference-audit-2026-12`  
**Statut :** proposition d'intégration, soumise à validation. Cette feuille de route ne remplace pas `docs/roadmap.md` et ne modifie aucun jalon existant.

## 1. Règles de priorisation

- Sécurité et preuves avant extension fonctionnelle.
- Compléter un parcours bout en bout avant d'annoncer un protocole comme supporté.
- Préserver les frontières et invariants des ADR acceptés.
- Un service propriétaire par domaine de données.
- Aucun credential cible dans le control plane.
- Pas de second moteur d'autorisation concurrent.
- Les fonctionnalités ML restent optionnelles et postérieures à la qualité des données.
- Pas de code propriétaire ni de copie d'implémentation issue des références.

## 2. Lots proposés

### Lot 0 — Réconciliation de l'état réel

**Objectif :** disposer d'une source de vérité cohérente.

Travaux :
- rapprocher `.agents/architecture/known-gaps.md`, `docs/security/known-limitations.md`, `docs/roadmap.md`, ADR, sources et tests ;
- distinguer implémenté, partiel, prévu, désactivé par défaut et non supporté ;
- documenter les preuves de statut par tests, workflows CI et configurations ;
- clarifier la disponibilité réelle de RDP/VNC, MFA, workflow et Database Proxy.

Critères de sortie :
- aucune affirmation de maturité contredite par un document de référence ;
- les fonctionnalités non testées en intégration sont marquées comme telles ;
- validation du propriétaire avant changement des ADR.

### Lot 1 — Preuves, audit et enregistrements

**Objectif :** renforcer la fiabilité des éléments probants.

Travaux :
- analyser les propriétés du backend d'archives ;
- tester la restauration et la vérification hors ligne ;
- définir les contrôles WORM/Object Lock selon le backend réellement retenu ;
- concevoir une preuve d'ordre et d'exhaustivité des enregistrements ;
- définir les politiques de rétention, purge et crypto-shredding ;
- vérifier les rotations et restaurations des clés.

Références d'étude : Vauban et Werbot pour les mécanismes d'acquisition et de preuves ; architecture OpenBastion existante prioritaire.

Critères de sortie :
- ADR approuvé ;
- scénario de corruption/suppression/réordonnancement détecté ;
- restauration d'une archive démontrée ;
- séparation des rôles et clés documentée.

### Lot 2 — Database Proxy PostgreSQL

**Objectif :** transformer le noyau protocolaire en proxy utilisable.

Travaux :
- listener TCP/TLS ;
- admission de session via Broker ;
- cible résolue depuis une source de confiance ;
- échange scope/credential exclusivement dans le proxy ;
- relais amont et gestion du protocole PostgreSQL ;
- admission fail-closed du Recorder ;
- révocation, CancelRequest, timeouts et limites ;
- tests PostgreSQL 16, libpq et drivers ;
- fuzzing et tests négatifs.

Critères de sortie :
- parcours réel de bout en bout ;
- aucune connexion directe utilisateur → cible ;
- aucun secret dans Gateway/Broker ;
- recorder indisponible = session refusée ;
- CI d'intégration et sécurité verte.

### Lot 3 — Authorization et gouvernance

**Objectif :** faire évoluer les politiques sans multiplier les autorités.

Travaux :
- définir le contexte subject/action/resource/environment ;
- évaluer ABAC et ReBAC ;
- définir provenance et fraîcheur des attributs ;
- documenter obligations et raisons de décision ;
- conserver le deny-by-default ;
- décider si un moteur externe apporte une valeur réelle ;
- formaliser le workflow générique si les besoins multi-étapes sont confirmés.

Références d'étude : Orion Belt, Werbot, BastionOS.

Critères de sortie :
- ADR validé ;
- tests de conflits, deny, erreurs, cache et révocation ;
- aucune divergence de décision entre services ;
- compatibilité ascendante des politiques existantes.

### Lot 4 — Inventaire, agents et connecteurs

**Objectif :** étendre la portée opérationnelle.

Travaux :
- modèle canonique des ressources et provenance ;
- connecteurs CMDB et synchronisation ;
- découverte contrôlée des comptes et ressources ;
- Agent Framework avec identité mTLS, enrôlement, rotation et révocation ;
- tunnels sortants à destinations bornées ;
- matrice LDAP, AD, Entra ID, SCIM, Kerberos et RADIUS.

Références d'étude : Orion Belt, BastionOS, OneTerm, JumpServer.

Critères de sortie :
- identité machine vérifiable ;
- révocation rapide testée ;
- aucun accès agent hors politique ;
- synchronisation idempotente et auditée.

### Lot 5 — Multi-tenancy et haute disponibilité

**Objectif :** garantir l'isolation et la continuité.

> Isolation : **livrée le 29 décembre 2026** par [ADR-0239](../adr/0239-une-installation-par-client-et-chaque-base-connait-la-sienne.md), une installation par client. Les travaux de modèle tenant ci-dessous sont remplacés par cette décision ; la partie haute disponibilité reste ouverte.

Travaux :
- modèle tenant et séparation global/tenant/operator/auditor ;
- isolation SQL, cache, index, secrets, objets, audit et tâches ;
- tests de fuite inter-tenant ;
- budgets de ressources et pool PostgreSQL ;
- scénarios de perte de gateway, Broker, Audit, Vault et stockage objet ;
- RPO/RTO et procédures PRA/PCA.

Critères de sortie :
- tests négatifs d'isolation ;
- exercices de reprise reproductibles ;
- clés et données restaurables ;
- dégradation explicite et fail-closed pour les opérations sensibles.

### Lot 6 — UX, recherche et écosystème

**Objectif :** unifier l'expérience et les intégrations.

Travaux :
- Session Center et inspection ;
- recherche reconstructible OpenSearch ;
- replay et timeline unifiés ;
- reporting de conformité ;
- CLI/SDK à partir de contrats stables ;
- client Desktop après validation de l'architecture d'identité et des sessions.

Références d'étude : Orion Belt, Casvisor, JumpServer, RustGuac, OneTerm.

Critères de sortie :
- parcours E2E ;
- accessibilité et responsive ;
- SDK générés/documentés et tests de compatibilité ;
- recherche reconstruisible depuis les sources de vérité.

## 3. Vue de séquencement

```mermaid
flowchart TD
    L0["Lot 0 — Réconcilier la source de vérité"]
    L1["Lot 1 — Audit et intégrité des preuves"]
    L2["Lot 2 — Database Proxy PostgreSQL"]
    L3["Lot 3 — Authorization / Workflow"]
    L4["Lot 4 — Inventaire / Agents / Identités"]
    L5["Lot 5 — Multi-tenancy / HA / PRA"]
    L6["Lot 6 — UX / Search / SDK / Desktop"]

    L0 --> L1
    L0 --> L2
    L0 --> L3
    L1 --> L5
    L2 --> L5
    L3 --> L4
    L3 --> L5
    L4 --> L5
    L5 --> L6
```

Des travaux de documentation et de tests peuvent être menés en parallèle si les contrats et propriétaires sont identifiés.

## 4. Correspondance indicative avec les jalons produit

Ne pas réintroduire des versions arbitraires. La correspondance avec les jalons existants de `docs/roadmap.md` doit être faite après réconciliation du statut réel.

| Horizon | Résultat fonctionnel |
|---|---|
| MVP consolidé | Proxys existants fiables, audit/recording vérifiables, workflow spécialisé, Vault et MFA documentés |
| Prochaine version mineure | Database Proxy PostgreSQL complet, connecteurs prioritaires, inventaire et recherche |
| Version plateforme | Authorization contextuelle, Agent Framework, multi-tenancy, HA/PRA |
| Extensions | Desktop, SDK étendus, reporting avancé et intégrations supplémentaires |

## 5. Gouvernance de chaque incrément

Chaque incrément doit fournir :
1. objectif et périmètre non-objectifs ;
2. ADR nouveau ou référence à un ADR accepté ;
3. contrat API et schéma de données ;
4. analyse de menace et invariants ;
5. code original, tests et documentation ;
6. preuve CI ;
7. contrôle licence/provenance ;
8. état livré / partiel / désactivé / futur ;
9. plan de migration et rollback.

Les branches doivent rester petites et cohérentes. Préparer les incréments en parallèle lorsque les dépendances le permettent, committer/pousser chaque incrément, puis ouvrir une PR de synthèse lorsque tous les incréments prévus sont prêts. Ne pas force-push et préserver l'historique.

## 6. Compléments du 22 décembre 2026

État du **Lot 1** sur `main` : l'intégrité des enregistrements et le stockage vidéo verrouillé sont livrés par ADR-0218, ADR-0219 et ADR-0220 (acceptés). L'immutabilité des archives d'audit l'est aussi, désactivée par défaut ([ADR-0230](../adr/0230-les-points-de-controle-et-les-archives-d-audit-sont-signes-et-copies-dans-un-stockage-verrouille.md) mis en œuvre). Reste ouverte la restauration démontrée.

Placement des écarts ajoutés dans [`2026-12-architecture-gap-analysis.md`](2026-12-architecture-gap-analysis.md) :

| Écart | ADR proposé | Lot | Raison du placement | Critère de sortie (test et contre-épreuve) |
|---|---|---|---|---|
| GAP-013 garde d'adresse cible | 0222 | **Lot 1** | prolonge l'épinglage (ADR-0039) ; doit précéder le proxy PostgreSQL du Lot 2 | une cible résolue vers une adresse interne est refusée avant `connect` sur chaque proxy |
| GAP-014 réévaluation des sessions | 0223 | **Lot 1** | prolonge le moindre privilège ; préalable aux conditions horaires du Lot 3 | une politique retirée termine la session avec `access_revoked` audité ; un événement rejoué ne termine qu'une fois |
| GAP-015 sessions actives | 0224 | Lot 6 (Session Center), à avancer dès GAP-014 | liste réelle livrée (ADR-0198), écran simulé retiré (ADR-0195), terminaison groupée livrée (ADR-0224) | aucun onglet simulé monté en production (fait) ; terminaison groupée testée en processus réels (fait) |
| GAP-016 journal d'audit | 0212 (mis en œuvre) | Lot 6, livré | même raison | `/audit/events` servi, audité et paginé (fait) ; onglet Journal de l'Admin UI raccordé (fait) |
| GAP-017 explication | 0225 | Lot 3 | ne dépend plus du contexte de décision (GAP-006) | `explain` désigne toutes les politiques décisives |
| GAP-018 certificats SSH | 0226 | Lot 2 | même chemin que l'échange scope-credential | une cible `ssh-certificate` s'ouvre sans secret stocké |
| GAP-019 SIEM | 0227 | Lot 6 | s'appuie sur le journal lisible et les checkpoints | un message manquant est détectable par sa séquence |
| GAP-020 politiques de commande | 0228 | Lot 3 | la revue passe par le workflow | une commande illisible est refusée ; une revue expirée refuse |
| GAP-021 annuaire et groupes IdP | 0229 | Lot 4 | complète la matrice d'identités | un groupe retiré à l'IdP retire le rôle à la resynchronisation suivante |

```mermaid
flowchart LR
    G13["GAP-013"] --> L2["Lot 2 proxy PostgreSQL"]
    G13 --> G18["GAP-018"]
    G14["GAP-014"] --> G15["GAP-015"]
    G14 --> L3["Lot 3 conditions"]
    G16["GAP-016"] --> G19["GAP-019"]
    G21["GAP-021"] --> G14
    L3 --> G17["GAP-017"]
    L3 --> G20["GAP-020"]
```

Ces ajouts ne modifient ni `docs/roadmap.md` ni `.agents/tasks/backlog.md`. Leur mise à jour suivra l'acceptation des ADR correspondants.

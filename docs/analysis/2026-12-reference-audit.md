# Audit technique comparatif — références PAM et état OpenBastion

**Date de l'audit :** 20 décembre 2026  
**Dépôt audité :** `openbastion/openbastion`  
**Branche de travail :** `docs/reference-audit-2026-12`  
**Périmètre :** revue documentaire et inspection statique ciblée des sources, migrations, contrats et tests.  
**Statut :** analyse préliminaire, non-certificative ; aucun test d'exécution ni pentest n'est revendiqué.

## 1. Objectif et méthode

Cette analyse compare les capacités et approches techniques de neuf projets publics avec l'architecture existante d'OpenBastion :

- Orion Belt — https://github.com/orion-belt-dev/orion-belt
- Casvisor — https://github.com/casvisor/casvisor
- Vauban — https://github.com/rbenaley/Vauban
- BastionOS Community — https://github.com/su2626/bastionos-community
- Werbot — https://github.com/werbot/werbot
- RustGuac — https://github.com/sol1/rustguac
- Warpgate — https://github.com/warp-tech/warpgate
- JumpServer — https://github.com/jumpserver/jumpserver
- OneTerm — https://github.com/veops/oneterm

Méthode :
1. Identification des métadonnées GitHub, branches par défaut et licences déclarées.
2. Exploration des arborescences et des manifestes technologiques.
3. Lecture de README, documents d'architecture et contrats disponibles.
4. Inspection ciblée de composants représentatifs backend, frontend, protocoles et stockage.
5. Comparaison avec les sources, migrations, ADR et documents d'OpenBastion.

Les fonctionnalités mentionnées dans un README ne sont pas considérées comme implémentées sans preuve dans le code ou les tests. Les constats ci-dessous ne sont pas une revue exhaustive de chaque ligne de code ni une validation de sécurité.

## 2. Synthèse des références

| Projet | Licence déclarée / identifiée | Technologies observées | Domaine d'intérêt |
|---|---|---|---|
| Orion Belt | AGPL-3.0 | Go, React, TypeScript | Agents, tunnels, JIT, ReBAC, session UX |
| Casvisor | Apache-2.0 | Go, Beego, React | Assets, sessions, protocoles, SFTP |
| Vauban | BSD-2-Clause | Rust, Axum | Isolation de processus, IPC, enregistrement |
| BastionOS Community | AGPL-3.0 | Go, OpenAPI | Control plane/gateway, multi-tenant, politiques |
| Werbot | AGPL-3.0 (composants à vérifier individuellement) | Go, Protobuf, Cedar | Autorisation par commande, audit, SIEM |
| RustGuac | Apache-2.0 | Rust, Axum, guacd | Remote desktop, VDI, sessions web |
| Warpgate | Apache-2.0 | Rust | Proxies protocolaires, tickets, identité |
| JumpServer | GPL-3.0 | Python, Django et composants web | Profondeur fonctionnelle PAM, inventaire, automatisation |
| OneTerm | AGPL-3.0 selon métadonnées et LICENSE consultés | Go, Vue 2 | CMDB, assets, sessions et SFTP |

**Réserve juridique :** les licences de dépôt ne suffisent pas à déterminer celles de tous les fichiers, dépendances, sous-modules, assets et composants générés. OneTerm présente une incohérence entre le badge du README et les métadonnées/fichier LICENSE ; AGPL-3.0 est retenue par prudence. Werbot nécessite une vérification par sous-projet. Aucun code, asset, texte documentaire substantiel ou marque n'est repris dans OpenBastion par cette analyse.

## 3. État OpenBastion constaté dans les sources

### 3.1 Architecture et invariants

Les documents suivants ont été consultés :
- `.agents/architecture/invariants.md`
- `.agents/architecture/known-gaps.md`
- `.agents/architecture/transport-and-contracts.md`
- `.agents/architecture/data.md`
- `docs/architecture/data-architecture.md`
- `docs/architecture/workflow-approval-contracts.md`
- `docs/security/known-limitations.md`
- `docs/api/rest/openapi.yaml`

Invariants à préserver :
- ADR-0003 : les secrets ne traversent pas le control plane ; le Session Broker ne possède pas de méthode de lecture des credentials.
- ADR-0008 : pas de session sans enregistrement requis ; les commandes doivent être acquittées avant exécution.
- ADR-0010 : identité des services internes fondée sur mTLS.
- ADR-0029 : SQL écrit manuellement, pas d'ORM.
- ADR-0030 : migrations numérotées, checksum vérifié et migrations appliquées immuables.
- ADR-0050 : HTTP/JSON sous mTLS comme transport interservices par défaut.
- ADR-0070 : exception gRPC limitée au flux du Video Recorder.
- Les services restent propriétaires de leurs données ; pas de jointures SQL interservices.

Toute évolution de transport, de modèle de données, de chiffrement, de politique d'enregistrement ou d'identité doit passer par les ADR et les règles existantes.

### 3.2 État fonctionnel corrigé

| Domaine | État observé | Limite ou vérification restante |
|---|---|---|
| SSH | Proxy, Broker, terminal web, injection de secrets et SFTP navigateur encadrés par ADR | Vérifier les scénarios complets et les contrôles de production |
| RDP | Moteur Go et suite de tests d'interopérabilité Windows présents | Vérifier la couverture fonctionnelle protocolaire, les canaux et la maturité de déploiement |
| VNC | Moteur écran présent ; pool partagé avec RDP dans le routeur de protocoles | Vérifier les limites restantes de redirection et d'interopérabilité |
| Workflow | Service dédié et approbation hiérarchique N+1 présents | Pas de moteur générique multi-étapes, quorum ou délégation démontré |
| MFA | TOTP, WebAuthn, Passkeys, codes de secours, appareils de confiance et approbation de connexion documentés/présents | Consulter les limites exactes dans known-limitations.md |
| Database Proxy | Noyau pgwire, SCRAM, tickets et contrôle interne présents | README confirme l'absence de listener TCP/TLS, de relais amont et de binaire opérationnel |
| Audit | Chaîne HMAC versionnée, clés de chaîne, archivage et vérification d'archives présents | Vérifier backend de stockage externe, immutabilité réelle, restauration, rétention et opérations de clés |
| Command Recorder | AES-256-GCM, DEK par session et KEK enveloppante | Les lignes ne forment pas encore une chaîne ; suppression/réordonnancement DB non détectés par l'enveloppe seule |
| Video Recorder | Ingestion gRPC dédiée, chiffrement et stockage objet S3 compatibles | Vérifier producteur graphique, restauration, disponibilité et politique de rétention |
| Vault | AES-256-GCM, comptes, rotation, réconciliation et adaptateur Transit | Le LocalKMS est un substitut ; ne pas assimiler cette configuration à un KMS/HSM de production |
| Authorization | Décision centralisée, politiques rôle/ressource/action, deny-by-default | Modèle actuel de pattern simple ; ABAC/ReBAC générique non démontré |
| Inventory | Ressources et comptes privilégiés gérés | CMDB et découverte automatique à qualifier par protocole et source |
| Search | Recherche actuelle dans les services et PostgreSQL | OpenSearch est une projection cible documentée, pas la source de vérité |
| Multi-tenancy | Pas de modèle d'isolation tenant complet démontré dans le schéma MVP consulté | Nécessite ADR, modèle de menace et tests d'isolation |

### 3.3 Incohérences documentaires à corriger

`.agents/architecture/known-gaps.md` contient des déclarations anciennes : il affirme notamment qu'il n'existe pas de Workflow/Approval Engine et que seul SSH est utilisable, alors que le dépôt contient un Workflow Service, des approbations N+1 et des proxys RDP/VNC. Il doit être corrigé ou explicitement daté et limité au périmètre historique auquel il se rapporte.

Le contrat `docs/architecture/workflow-approval-contracts.md` est plus précis : il décrit l'approbation hiérarchique N+1 et précise explicitement qu'il ne s'agit pas encore d'un moteur générique multi-étapes.

Le README de `services/proxy/database-proxy` est également déterminant : le noyau protocolaire n'est pas encore un proxy déployable. Ne pas annoncer PostgreSQL Proxy comme capacité opérationnelle avant intégration du listener TLS, du relais amont, de Vault, du Recorder et des tests avec PostgreSQL réel et clients libpq.

Les documents de maturité doivent être rapprochés des sources et tests actuels avant toute communication de disponibilité.

## 4. Enseignements techniques des références

### Orion Belt
À étudier : agents et tunnels sortants, JIT, relations d'autorisation, composants de visualisation des sessions, command palette, supervision en direct et ergonomie de gestion des machines. Ne pas importer son modèle d'autorisation sans comparaison avec l'autorité Authorization actuelle.

### Casvisor
À étudier : navigation des assets, expériences de connexion multi-protocoles, SFTP, historique des sessions et séparation des contrôleurs backend. Vérifier les différences de modèle et de garanties avant de reprendre une idée.

### Vauban
À étudier : séparation de privilèges, architecture superviseur/worker, IPC et transmission contrôlée de descripteurs, acquisition des ressources d'enregistrement avant la session, comportement en cas d'échec d'écriture. Ces idées doivent être évaluées dans le contexte Go et des invariants OpenBastion, sans copier d'implémentation.

### BastionOS Community
À étudier : séparation control plane/data plane, modèle multi-tenant, évaluation contextuelle de l'accès, API contract-first et stockage des enregistrements chiffrés. Comparer les contrats et la maturité réellement livrée à ceux d'OpenBastion.

### Werbot
À étudier : politiques Cedar, autorisation à granularité commande/SQL, accès JIT, audit et exports SIEM. Évaluer si une extension du moteur Authorization existant est préférable à l'introduction d'un second moteur concurrent. Vérifier les licences de chaque composant.

### RustGuac
À étudier : ergonomie remote desktop, partage de sessions, VDI éphémère, contrôles clipboard et transferts. Le projet s'appuie sur guacd ; il ne constitue donc pas une preuve d'une implémentation autonome des protocoles. Ne pas introduire guacd comme dépendance sans ADR et sans réévaluer l'exigence de proxies Go.

### Warpgate
À étudier : séparation par protocole, gestion des tickets temporaires, authentification fédérée, CA/certificats et contrôles de connexion. Comparer les bibliothèques et modèles de confiance, pas le code.

### JumpServer
À étudier : couverture fonctionnelle PAM, inventaire, gestion des comptes, rotation, automatisation, RemoteApp, workflows, reporting et parcours utilisateur. Son architecture Python ne doit pas conduire à remplacer le backend Go.

### OneTerm
À étudier : intégration CMDB, organisation des assets, UX de sessions et SFTP. Le frontend Vue 2 n'est pas une base de migration ; conserver React/TypeScript et les design tokens OpenBastion.

## 5. Écarts et priorités d'investigation

Les priorités ci-dessous désignent l'ordre de fermeture des inconnues et des lacunes, pas une déclaration de vulnérabilité.

| Priorité | Sujet | Action attendue | Critère de sortie |
|---|---|---|---|
| P0 | Source de vérité documentaire | Corriger les écarts entre known-gaps, ADR, code et tests | Chaque capacité porte un statut et des preuves |
| P0 | Database Proxy PostgreSQL | Fermer listener TLS, upstream, intégration Vault/Recorder, limites et tests réels | Parcours bout en bout validé avec PostgreSQL 16 et drivers supportés |
| P0 | Audit et archivage | Vérifier stockage externe, immutabilité, restauration, rotation de clés, reprise après incident | Exercices de corruption, restauration et vérification reproductibles |
| P0 | Recording | Définir intégrité anti-suppression/réordonnancement, rétention, crypto-shredding et disponibilité | Modèle de menace et tests de preuve approuvés |
| P1 | Authorization | Évaluer ABAC/ReBAC et politiques de commande sans second point de décision | ADR avec modèle, migration et tests de non-régression |
| P1 | Inventaire/CMDB | Cartographier sources, découverte, provenance et cycle de vie des assets | Contrat de ressource et modèle de synchronisation validés |
| P1 | Multi-tenancy | Définir isolation des données, identités, secrets, audit et stockage | Modèle de menace tenant + tests d'isolation négatifs |
| P1 | Agent Framework | Définir enrôlement, identité mTLS, révocation, mises à jour et tunnels | ADR et protocole d'enrôlement validés |
| P1 | Identités | Définir matrice de couverture LDAP/AD/Entra/SCIM/Kerberos/RADIUS | Matrice protocole/fonctionnalité/test vérifiable |
| P2 | Search & Reporting | Définir projections OpenSearch reconstructibles, indexation et rapports | Reconstruction depuis sources de vérité testée |
| P2 | Anomaly detection | Démarrer par règles déterministes explicables et données vérifiées | Qualité des données, faux positifs et audit mesurés |
| P2 | UX / Desktop / SDK | Benchmark parcours et contrats, sans réécriture du design system | Spécifications UX et API approuvées |

## 6. Risques de sécurité à instruire

1. **Dépendance à l'audit :** les opérations sensibles doivent rester fail-closed lorsque l'événement préalable n'est pas durablement accepté. Mesurer les conséquences opérationnelles et les modes de reprise.
2. **Intégrité des enregistrements :** l'enveloppe AEAD protège confidentialité et intégrité d'un enregistrement individuel, mais ne prouve pas l'ordre ni l'exhaustivité de l'ensemble des lignes. Concevoir une preuve complémentaire.
3. **Archivage externe :** un hash et une signature ne garantissent pas à eux seuls l'immutabilité du stockage. Vérifier les droits de suppression, versioning/object lock, séparation des identités et restauration indépendante.
4. **Clés :** distinguer KEK locale, Transit, KMS et HSM ; documenter rotation, sauvegarde, révocation, rewrap et perte de clé.
5. **Proxy PostgreSQL :** tester authentification, TLS, SCRAM, CancelRequest, protocole étendu, erreurs, timeouts, pooling, exfiltration et limites réseau avant toute exposition.
6. **ABAC/ReBAC :** éviter les divergences de décisions entre Gateway, Broker, Vault, Proxy et Authorization. Une seule autorité doit prendre la décision d'accès.
7. **Agents :** considérer un agent compromis comme une identité de service potentiellement hostile ; prévoir révocation rapide, périmètre de cible strict et mises à jour signées.
8. **Multi-tenant :** rechercher les fuites par cache, index, recherche, export, stockage objet, audit, logs et tâches asynchrones.
9. **Enregistrements sensibles :** définir explicitement les règles de masquage, clipboard, transfert, rétention et accès au replay.

Aucun de ces points n'est qualifié de vulnérabilité exploitable par le seul examen statique effectué ici.

## 7. Décisions d'architecture provisoires

- Conserver le monorepo et les frontières de services existantes.
- Conserver Go pour les services et proxies OpenBastion.
- Conserver React/TypeScript pour Admin UI et User Portal.
- Ne pas introduire un framework RPC global : HTTP/JSON sous mTLS reste la règle, gRPC reste l'exception vidéo existante.
- Conserver PostgreSQL comme source de vérité transactionnelle ; OpenSearch reste une projection reconstructible.
- Ne pas introduire un second moteur d'autorisation. Étudier l'extension du modèle existant.
- Ne pas annoncer Database Proxy comme opérationnel tant que son parcours réseau bout en bout n'est pas validé.
- Ne pas annoncer un moteur de workflow générique : le périmètre N+1 actuel est un premier workflow spécialisé.
- Ne pas intégrer de code des références dans cette phase.

## 8. Livrables suivants

1. `feature-comparison-matrix.md` — comparaison détaillée par fonctionnalité et niveau de preuve.
2. `frontend-ux-analysis.md` — benchmark des parcours, composants et design system.
3. `backend-analysis.md` — services, protocoles, enregistrements, vault et autorisation.
4. `architecture-gap-analysis.md` — écarts, dépendances, risques et critères de sortie.
5. `license-compliance.md` — licences fichier par fichier et dépendances.
6. `feature-integration-roadmap.md` — séquencement et dépendances.
7. `feature-integration.md` — propositions d'intégration et diagrammes Mermaid.
8. Une revue de cohérence des documents d'architecture existants, sans modification d'ADR accepté sans validation.

## 9. Limites de cette analyse

- Revue statique et documentaire sur la branche principale observée.
- Pas de compilation, test automatisé, test de charge, fuzzing ni pentest exécuté pendant cette phase.
- Pas d'audit complet des neuf historiques Git, dépendances transitives ou licences de chaque fichier.
- Les fonctionnalités des projets externes sont décrites à partir des éléments consultés ; elles ne sont pas certifiées.
- Les statuts d'OpenBastion doivent être confirmés par CI, tests d'intégration et configuration de déploiement avant toute annonce de production.

## 10. Compléments du 22 décembre 2026

Une seconde lecture des neuf dépôts a été faite à des commits fixés, sur des clones locaux en lecture seule, puis confrontée au `main` d'OpenBastion du 22 décembre 2026. Aucun code n'a été copié.

| Dépôt | Commit analysé | Date du commit |
|---|---|---|
| orion-belt-dev/orion-belt | `86202add923c` | 2026-12-20 |
| casvisor/casvisor | `1667edd68e55` | 2026-12-20 |
| rbenaley/Vauban | `3fc299916d19` | 2026-12-20 |
| su2626/bastionos-community | `d0b0db718e6d` | 2026-12-20 |
| werbot/werbot | `defa34146e84` | 2026-12-17 |
| sol1/rustguac | `53cc1038a210` | 2026-12-15 |
| warp-tech/warpgate | `4d0ccb5e4b0b` | 2026-12-16 |
| jumpserver/jumpserver | `31c5a0baf53c` | 2026-12-20 |
| veops/oneterm | `600db5719ba5` | 2026-12-17 |

Apports reportés dans les autres documents de cette série :

- **Deux écarts de sécurité confirmés sur `main`** :
  - les connexions de session SSH, RDP et VNC vers la cible s'ouvrent sans contrôle d'adresse (GAP-013, inscrit dans `docs/security/known-limitations.md`) ;
  - aucune réévaluation des sessions ouvertes (GAP-014).

  Voir [`2026-12-architecture-gap-analysis.md`](2026-12-architecture-gap-analysis.md).
- **Écarts de valeur, de GAP-015 à GAP-021**, et des propositions d'ADR numérotées provisoirement de 0221 à 0229.
- **Licences** :
  - historique de la Business Source License de BastionOS, sa marque et son CLA ;
  - édition fermée de Werbot ;
  - relicenciement d'Orion Belt ;
  - composants tiers à risque.

  Voir [`2026-12-license-compliance.md`](2026-12-license-compliance.md), section 8.
- **Faiblesses récurrentes des références et tests d'attaque correspondants.** Voir [`2026-12-backend-analysis.md`](2026-12-backend-analysis.md), section 12.

Faiblesses relevées dans les références, à ne pas reproduire. Chacune est citée avec son chemin dans le dépôt concerné :

| Faiblesse | Où |
|---|---|
| Enregistrement SSH qui continue si l'écriture échoue | Orion Belt `server.go:1017` |
| Identifiants en clair quand aucune clé n'est configurée | Warpgate, Casvisor (MySQL) |
| Clé dérivée sans KDF du secret applicatif | JumpServer (`SECRET_KEY`), avec repli ECB |
| Chiffrement sans données associées liées à la ligne | Werbot (`secretbox`) |
| TLS amont `prefer` ou non vérifié | BastionOS (proxy BD, `life.go:125-170`), Warpgate (RDP), OneTerm (`ignore-cert`) |
| Confiance à la première connexion pour les clés d'hôte | Casvisor, BastionOS, Werbot, Warpgate, OneTerm |
| Destination fournie par le client | OneTerm (proxy web, `target_host`) |
| Mot de passe de base de données passé en argument de processus | OneTerm |
| Administrateur qui contourne la décision d'accès | Orion Belt, Casvisor |


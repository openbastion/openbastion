# Matrice comparative des fonctionnalités — OpenBastion et références

**Date :** 20 décembre 2026  
**Statut :** matrice d'analyse statique ; les statuts ne valent pas certification de production.

## 1. Échelle de maturité

| Code | Signification |
|---|---|
| I | Implémentation identifiée dans les sources consultées |
| P | Implémentation partielle, noyau ou parcours incomplet |
| D | Documenté / prévu / ADR, sans preuve suffisante d'un parcours complet |
| N | Non identifié dans le périmètre inspecté |
| V | À vérifier par tests d'exécution, intégration ou audit complémentaire |

Un même domaine peut cumuler I et P : une brique existe, mais la capacité métier complète n'est pas livrée.

## 2. Matrice fonctionnelle

| Domaine | OpenBastion | Orion Belt | Casvisor | Vauban | BastionOS | Werbot | RustGuac | Warpgate | JumpServer | OneTerm |
|---|---|---|---|---|---|---|---|---|---|---|
| SSH proxy | I | I | I | I | I/D | I | I | I | I | I |
| RDP proxy | I/V | I | I | I | D/V | D | I via guacd | I | I | I |
| VNC proxy | I/V | I | I | I | D/V | D | I via guacd | I | I | I |
| Database proxy | P (PostgreSQL core, pas listener) | I/D | I | I/D | I/D | I/D | N/V | I | I | D |
| SFTP / SCP | P/I (SFTP navigateur via SSH) | I | I | I | D | D | I/D | I/D | I | I |
| Kubernetes | D/P selon parcours | I | I | D | D | D | D | I | I | D |
| HTTP / navigateur isolé | D | D | I | I | D | D | I (sessions web/VDI) | I | I | D |
| Agents / tunnels sortants | D | I | D | I/D | I/D | I | D | D | I/D | D |
| Session recording | I (commandes + vidéo) | I | I | I | I/D | I/D | I/D | I | I | I |
| Replay terminal | I | I | I | I/D | I/D | I/D | D | I | I | I |
| Replay vidéo / desktop | I (producteur à vérifier) | I | I | I | I/D | D | I | I | I | I |
| Clipboard / transfert | I/P selon protocole | I | I | I | D | D | I | I/D | I | I |
| Vault / secrets | I (LocalKMS/Transit) | I/D | I | I/D | I (OpenBao) | I (OpenBao) | I (OpenBao) | I/D | I | I |
| Rotation comptes | I | I/D | I/D | D | I/D | I/D | D | D | I | I/D |
| Découverte assets | P | I | I | D | I/D | D | D | D | I | I |
| CMDB | D | D | D | D | D | D | D | D | I/D | I |
| RBAC | I | I | I | I | I | I | I/D | I | I | I |
| ABAC / politiques contextuelles | P | I/D (ReBAC/permissions) | P/I | I/D | I | I (Cedar) | P | I/D | I | P |
| ReBAC | N/P | I/D | N/V | D | D | D | N | N/V | D | N |
| Workflow approbation | P/I (N+1 spécialisé) | I | I/D | D | I/D | I | D | I/D | I | I/D |
| Multi-étapes / quorum | D | I/D | D | D | D | I/D | D | D | I/D | D |
| MFA / WebAuthn | I | I | I/D | I | I/D | I/D | I/D | I | I | I/D |
| LDAP / OIDC | I | I | I | I | I/D | I/D | I/D | I | I | I/D |
| AD / Entra / SCIM / Kerberos | P/V | I/D | P/V | P/V | D | D | D | P/V | I | P/V |
| Audit cryptographique | I | I/D | I/D | I | I/D | I | I/D | I | I | I/D |
| Export SIEM | P/D | I/D | P/D | D | I/D | I | D | D | I | D |
| Recherche avancée | P (PostgreSQL) | I | I | I/D | I/D | I/D | P | I | I | I |
| Multi-tenancy | D | I/D | I/D | D | I | D | D | I/D | I | I/D |
| Reporting / conformité | P/D | I | I/D | D | I/D | I/D | D | I/D | I | I/D |
| Desktop client | D | I/D | D | D | D | D | D | D | I/D | D |
| API / SDK | I (REST, contrats internes) | I | I | I | I | I | I | I | I | I |
| Garde d'adresse cible à la connexion, après DNS ¹ | P (tunnels seulement) | N | P | I | I | V | P | V | V | N |
| Réévaluation des sessions ouvertes ¹ | N | P | I | I | I | I | V | I | V | P |
| Liste des sessions actives, terminaison groupée ¹ | P (en attente seulement ; onglet simulé) | P | I | I | I | I | I | I | I | I |
| Journal d'audit lisible par l'UI ¹ | P (contrat sans route ; onglet simulé) | I | I | P | I | I | V | I | I | I |
| Certificats SSH éphémères vers la cible ¹ | N | N | N | N | I | I | N | I | I | N |
| Politiques de commande (alerte, refus, revue) ¹ | N | P | I | N | I | I | N | N | P | P |
| Explication et simulation de décision ¹ | N | I | N | N | I | I | N | N | V | P |
| Conditions horaires, CIDR, validité ¹ | P | P | I | P | I | I | V | P | I | I |
| Partage, prise en main ¹ | D (ADR-0206) | N | I | N | I | N (édition fermée) | P | N | I | P |
| Gel ciblé ou total ¹ | N | N | N | N | I | P | N | N | P | N |
| Filigrane ¹ | N | N | I | N | I | N | V | N | I | P |

¹ Lignes ajoutées le 22 décembre 2026, aux commits listés dans [`2026-12-reference-audit.md`](2026-12-reference-audit.md), section 10. Correspondance avec la première grille de travail : présent → I, partiel → P, conçu → D, absent → N, non vérifié → V.

**Précaution :** les colonnes externes sont des repères d'investigation à partir des README, arbres et échantillons de code consultés. Elles ne constituent pas une certification de chaque fonctionnalité, de chaque édition ou de la dernière version de chaque projet.

## 3. Écarts OpenBastion confirmés par les sources consultées

### 3.1 Database Proxy

Source : `services/proxy/database-proxy/README.md`.

Déjà identifié :
- parsing borné des messages PostgreSQL de démarrage et frontend ;
- client SCRAM-SHA-256 avec vérification de la preuve serveur ;
- tickets opaques consommés atomiquement ;
- limites de connexions et registre CancelRequest ;
- contrôle interne réservé à l'identité mTLS du Session Broker ;
- refus de COPY dans le premier profil ;
- empreinte HMAC SQL par session sans journaliser le texte.

Manque explicite dans le README :
- listener TCP/TLS et binaire ;
- relais amont et ouverture réelle de la cible ;
- raccordement Vault et Command Recorder ;
- champ database_name dans Vault et Session Broker ;
- tests d'interopérabilité PostgreSQL 16 et libpq.

**Conclusion : P (noyau protocolaire), pas capacité proxy opérationnelle.**

### 3.2 Workflow

Sources : `docs/architecture/workflow-approval-contracts.md`, `services/access/workflow-service/internal/domain/approval.go`, `services/access/workflow-service/internal/application/approvals.go`.

Déjà identifié :
- service propriétaire de la hiérarchie et de sa révision ;
- résolution du manager N+1 et conservation de l'instantané ;
- vérification de l'identité et du statut actif des acteurs ;
- décision Authorization distincte ;
- audit préalable fail-closed ;
- idempotence, hash de requête, expiration et révision ;
- outbox transactionnelle.

Non démontré par le contrat actuel :
- moteur générique multi-étapes ;
- quorums, délégations et escalades génériques ;
- connecteurs ITSM/Slack/Teams complets.

**Conclusion : I pour le workflow spécialisé N+1 ; D/P pour le moteur général.**

### 3.3 Authorization

Sources : `services/access/authorization/internal/domain/policy.go`, `services/access/authorization/internal/application/authorization_service.go`, migrations Authorization.

Le modèle observé évalue les patterns de ressource et d'action associés à un rôle, avec effet allow/deny et wildcard terminal simple. La décision centralisée est un bon point d'extension.

Non identifié dans les fichiers consultés :
- moteur ReBAC générique ;
- moteur ABAC générique évaluant un contexte riche et des attributs dynamiques ;
- politiques temporelles et géographiques généralisées.

**Conclusion : conserver l'Authorization Service comme unique autorité ; proposer une extension incrémentale après ADR et modèle de menace.**

### 3.4 Audit et archivage

Sources : `services/recording-audit/audit-service/internal/application/archive.go`, `archive_verify.go`, `chain_keys.go`.

Éléments observés :
- événements signés par HMAC-SHA-256 avec versions de hachage ;
- clés courantes et précédentes pour vérifier l'historique ;
- archivage par mois, vérification de la chaîne avant archivage ;
- lecture de retour et comparaison des sommes ;
- checkpoints et vérification autonome des archives.

Questions non résolues par cette inspection :
- le backend de stockage configuré dans chaque déploiement est-il réellement immuable ?
- quels contrôles empêchent une suppression par un administrateur du stockage ?
- comment s'effectuent sauvegarde, restauration et rotation des clés hors ligne ?
- quelle est la garantie d'exhaustivité lors de panne, de réplication ou de reprise ?

**Conclusion : la cryptographie et le mécanisme d'archivage existent ; l'immuabilité opérationnelle et la résilience doivent être vérifiées séparément.**

### 3.5 Recording

Source : `services/recording-audit/command-recorder/internal/infrastructure/envelope.go`.

Le Command Recorder utilise une DEK aléatoire par session, des enregistrements AES-256-GCM et une KEK enveloppante. L'AAD lie le contenu à l'identifiant de session et à l'horodatage.

La documentation du code reconnaît explicitement que cela ne protège pas contre la suppression ou le réordonnancement de lignes individuelles. Une chaîne d'intégrité dédiée ou un manifeste de séquence doit être étudié, sans confondre l'intégrité de l'audit et celle des données de replay.

Source vidéo : `services/recording-audit/video-recorder/internal/infrastructure/s3_object_store.go`. Le client S3 valide l'endpoint, exige HTTPS sauf exception de développement explicitement activée, prend en charge les CA et peut vérifier l'identité de service attendue.

### 3.6 Vault et rotation

Sources : `services/vault/password-vault/internal/infrastructure/crypto.go`, `services/vault/password-vault/internal/application/rotation.go`.

Éléments observés :
- AES-256-GCM pour le chiffrement local ;
- clé persistante exigée lorsque PostgreSQL est configuré ;
- adaptateur Transit possible ;
- rotation via compte de réconciliation ;
- nouveau secret maintenu en attente jusqu'à vérification sur la cible ;
- audit de la rotation.

Limites :
- LocalKMS n'est pas un KMS/HSM ;
- vérifier l'implémentation réelle de Transit, la rotation de KEK et les procédures de restauration ;
- la découverte automatique de comptes et la rotation de tous les types de secrets ne sont pas établies par ces seuls fichiers.

**Mise à jour du 22 décembre 2026 :** la limite d'ordre et d'exhaustivité décrite ci-dessus est refermée par ADR-0218 (accepté, implémenté), et le stockage vidéo est verrouillé en Compliance par ADR-0219 et ADR-0220.

### 3.7 Chemin de session (ajout du 22 décembre 2026)

Sources : `services/proxy/ssh-proxy/internal/interfaces/ssh_server.go:148`, `ssh_terminal.go:180`, `ssh_sftp.go:150`, `ssh_tunnel.go`, `services/access/session-broker/internal/interfaces/http.go:258`, `web/admin-ui/src/pages/sessions/Sessions.tsx:484`, `web/admin-ui/src/pages/audit/AuditCompliance.tsx:221`.

- Les chemins de session SSH (shell, terminal web, SFTP), RDP (`pkg/rdp/transport.go:99`) et VNC (`pkg/vnc/client.go:128`) ouvrent la socket vers la cible sans contrôle d'adresse ; seul le chemin des tunnels refuse boucle locale et lien local.
- Aucun composant ne réévalue une session ouverte quand une politique, un utilisateur ou un compte change.
- `GET /sessions` ne sert que `pending_approval` et `breakglass_review`. Les sessions actives se lisent par `GET /sessions/search` (ADR-0198) ; les composants simulés (`pages/mockup/`) sont supprimés depuis le 23 décembre 2026 (ADR-0195). `/audit/events` est servi par la Gateway et lu par l'onglet Journal de l'Admin UI depuis le 23 décembre 2026 (ADR-0212).

**Conclusion : P pour la supervision, N pour la révocation vivante ; garde d'adresse à généraliser.**

## 4. Priorisation consolidée

| Priorité | Domaine | Décision attendue |
|---|---|---|
| P0 | Statuts et documentation | Une source de vérité des capacités, reliée aux tests et aux ADR |
| P0 | Database Proxy | Contrat de production et tests end-to-end PostgreSQL |
| P0 | Audit/archives | Modèle de menace, preuve de rétention, restauration et stockage immuable |
| P0 | ~~Recording~~ | ~~Intégrité de séquence et complétude des captures~~ — ADR-0218 |
| P0 | Garde d'adresse cible (GAP-013) | `pkg/targetdial`, commun aux proxys et au Password Vault (ADR-0222, mis en œuvre) |
| P0 | Révocation vivante (GAP-014) | Réévaluation périodique et à `connect`, coupure auditée (ADR-0223, mis en œuvre, à l'événement compris) |
| P0 | Fin du simulé (GAP-015, GAP-016) | Écrans simulés supprimés (ADR-0195, fait). Journal d'audit réel (ADR-0212, fait). Terminaison groupée (ADR-0224, fait) |
| P1 | Certificats SSH, SIEM, politiques de commande, explication, annuaire | ADR-0226 (certificats SSH) accepté et livré : Vault, proxy, écran, conversion d'un compte ; ADR-0225 (explication) accepté, à mettre en œuvre ; ADR-0228 (politiques de commande) accepté, incrément (a) livré : `allow`, `alert`, `deny` par l'API ; écran et revue à venir ; ADR-0227 (SIEM) accepté et livré ; ADR-0229 (annuaire) accepté et livré : désactiver un compte, annuaire relu, routes publiques, écran |
| P2 | Partage/prise en main, gel, rapports, rotation Windows/PostgreSQL, Kubernetes, HTTP | ADR-0206 ; nouveaux ADR, dont deux décisions de service |
| P3 | Filigrane, MFA hors bande, GitOps, agents IA (MCP), OT/IACS | Sur demande seulement |
| P1 | Authorization | Décider d'une évolution ABAC/ReBAC centralisée |
| P1 | Agent Framework | Contrat d'enrôlement, identité, révocation, mises à jour et tunnels |
| P1 | Inventory/CMDB | Modèle de ressource, découverte et synchronisation |
| P1 | Multi-tenancy | Isolation testable de bout en bout |
| P1 | Identity connectors | Matrice de protocoles et parcours de provisioning |
| P2 | Search | Projection OpenSearch reconstructible |
| P2 | Anomaly detection | Règles déterministes avant ML |
| P2 | UX/SDK/Desktop | Spécifications à partir des parcours, pas copie de l'interface |

## 5. Règle de validation des futures intégrations

Aucune fonctionnalité ne sera déclarée « intégrée » sans :
1. un propriétaire de domaine et un ADR lorsque nécessaire ;
2. un contrat API versionné et des erreurs définies ;
3. un modèle de données et une migration additive si nécessaire ;
4. une analyse de menace et des invariants explicites ;
5. des tests unitaires, d'intégration et de non-régression ;
6. une preuve CI et une documentation de statut ;
7. une vérification de licence et de provenance si une dépendance externe est introduite.

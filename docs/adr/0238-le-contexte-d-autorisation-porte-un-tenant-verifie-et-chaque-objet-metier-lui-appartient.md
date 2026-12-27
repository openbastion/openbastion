# ADR-0238 — Le contexte d'autorisation porte un tenant vérifié, et chaque objet métier lui appartient

**Statut** `Proposé` · 27 décembre 2026 · décision du propriétaire du projet requise avant toute implémentation multi-tenant du backend.

## Contexte

TEN-01 et TEN-02 sont les prérequis du multi-tenant. L'Atelier (`web/ui-prototype`) présente déjà le modèle et des scénarios de refus, mais ne constitue ni une implémentation ni une preuve d'isolation. Le relevé du dépôt sur `admin-ui-refactor-2`, après synchronisation avec `origin`, montre que le backend actuel est mono-périmètre :

- **Authentication** possède une identité globale. `domain.User` porte directement `Roles []string`; le JWT signé contient `sub`, `username`, `roles`, `epoch` et `second_factor` (`services/access/authentication/internal/domain/user.go`, `internal/infrastructure/token.go`). Il n'existe pas de membership ni de contexte tenant dans ce contrat.
- **API Gateway** construit son identité depuis `/auth/v1/verify`, qui relit le compte et ses rôles à chaque vérification (ADR-0229). `identity` ne porte que l'utilisateur, le nom, les rôles et les faits MFA/réseau. Les routes injectent cette identité dans les corps envoyés aux services.
- **Authorization** évalue des politiques globales indexées par rôle, ressource et action. `policies` et `policies_conditional` n'ont pas de tenant (`services/access/authorization/migrations/001_init.sql`, `007_conditional_policies.sql`). `CheckAccess` reçoit les rôles, la ressource et l'action, et non un périmètre d'organisation.
- **RequestContext** dans `proto/common/v1/common.proto` porte `trace_id`, `actor_user_id`, `actor_roles` et `calling_service_id`; il ne porte pas de tenant ni de membership.
- **Session Broker** possède sa base indépendante. `sessions` référence le demandeur et le compte privilégié par identifiants texte, sans `tenant_id` ni FK inter-service (`services/access/session-broker/migrations/001_init.sql`). Le même découplage existe entre bases des autres services.
- Les services propriétaires du coffre, des workflows, des enregistrements et de l'audit ont leurs propres schémas et projections. Une séparation des bases par microservice n'est pas une isolation entre tenants : un service peut encore lire ou modifier les objets de plusieurs organisations.
- Les termes « tenant » déjà présents dans les connecteurs Entra ID/OIDC désignent le tenant du fournisseur d'identité, pas une organisation OpenBastion. Les deux identifiants ne doivent jamais être confondus.

**Risque mesuré dans les contrats, pas encore dans un test d'attaque** : les identifiants d'objets sont opaques mais aucun tenant ne borne actuellement les politiques ou les lectures. Un identifiant difficile à deviner ne constitue pas une autorisation. Il n'existe donc pas encore de garantie démontrable contre un IDOR ou une fuite de recherche entre organisations.

Invariants touchés : ADR-0010 (identité mTLS), ADR-0011/0012 (approbations), ADR-0114 (ressource + action), ADR-0131 (capacités), ADR-0138 (hiérarchie), ADR-0191/0193 (break-glass), ADR-0212 (audit), ADR-0223 (réévaluation), ADR-0225/0231/0232/0236 (décisions Authorization et politiques), ADR-0229 (révocation immédiate des rôles), ADR-0235 (transport interne mTLS). Les contrats actuels sont décrits dans `docs/api/grpc/README.md` et `docs/api/rest/openapi.yaml`.

## Décision proposée

### 1. Identité globale, membership contextualisé

1. **Un principal humain est global à l'installation.** L'identifiant `user_id` reste stable entre organisations et fournisseurs d'identité. Le compte d'identité, ses facteurs, ses appareils et son `token_epoch` ne sont pas dupliqués par tenant.
2. **Un tenant OpenBastion est une frontière de propriété et d'autorisation**, distincte du tenant Entra ID, de l'issuer OIDC, du domaine LDAP ou d'un cluster Kubernetes.
3. **L'appartenance est portée par un membership** (`user_id`, `tenant_id`, état, révision, dates de validité et rôles). Un utilisateur peut avoir zéro, un ou plusieurs memberships. Les rôles d'un membership sont limités à ce tenant ; les rôles de plateforme sont séparés et ne sont jamais copiés implicitement dans un membership.
4. **Authentication reste l'autorité du principal et du membership dans le premier incrément.** Il possède le registre des tenants et memberships pour éviter un nouveau microservice et une seconde source d'identité. Authorization reste propriétaire des politiques et décisions. Une extraction ultérieure vers un Tenant Management Service nécessitera un ADR et des contrats versionnés ; elle n'est pas un préalable.
5. Les comptes existants conservent leur identifiant global. Les noms d'utilisateur et identités fédérées ne sont pas dupliqués artificiellement pour créer un compte par organisation.

### 2. Sélection du tenant et contexte de confiance

6. Un client peut **demander** un tenant actif (proposition : en-tête public `X-OpenBastion-Tenant`). Cet identifiant est un sélecteur non fiable, au même titre qu'un identifiant de ressource ; il ne confère aucun droit. Le corps d'une requête métier ne peut pas définir l'identité de son auteur ni substituer son tenant.
7. Pour chaque requête tenant-scoped, la Gateway :
   - vérifie le jeton avec Authentication selon ADR-0229 ;
   - résout le tenant demandé ;
   - relit le membership actif et sa révision ;
   - vérifie sa validité et sa suspension ;
   - construit un contexte interne immuable avec `tenant_id`, `actor_user_id`, les rôles du membership, les éventuels rôles de plateforme distincts, `membership_revision`, `trace_id` et l'identité mTLS de l'appelant.
8. **Aucun tenant par défaut implicite.** Tenant absent, membership absent/inactif/expiré, révision inconnue, contexte incohérent ou service d'identité indisponible : refus fermé (`400` pour une sélection invalide, `403` pour une appartenance non autorisée, `503` si la vérification ne peut être faite). Ne jamais choisir le premier tenant, le dernier tenant en cache ou un tenant issu d'un rôle global.
9. Le tenant sélectionné ne devient pas une revendication durable du JWT. Le JWT continue d'identifier le principal ; le contexte est résolu à chaque requête, ce qui conserve la révocation immédiate d'ADR-0229 et permet à une même session de navigateur de changer de tenant après invalidation de son état local.
10. Les endpoints explicitement platform-scoped ne requièrent pas de tenant, mais exigent une capacité de plateforme distincte. Un endpoint ne peut pas être ambigu entre les deux portées : sa portée est déclarée dans le registre des routes et testée.

### 3. Propagation interne et décision centralisée

11. Étendre `RequestContext` avec des champs additifs versionnés : `tenant_id`, `scope` (`PLATFORM` ou `TENANT`) et `membership_revision`. Les rôles transmis dans un contexte tenant sont ceux du membership vérifié, pas la concaténation de rôles reçus du navigateur. Les rôles plateforme restent explicitement séparés.
12. Les appels HTTP internes sous mTLS transportent le même contexte reconstruit par le service de confiance amont. L'identité de service vient toujours du certificat SPIFFE (ADR-0010), jamais d'un champ de message. Un service ne transforme jamais un appelant humain en service principal et ne propage pas un contexte tenant absent.
13. Étendre `CheckAccess` avec la portée et le tenant. Authorization n'évalue que les politiques de la portée exacte : une politique `tenant` ne s'applique qu'au tenant égal ; une politique `platform` ne s'applique qu'à une opération plateforme. Pas d'héritage implicite, de joker inter-tenant ou de repli d'une portée vers l'autre.
14. Chaque ressource tenant-scoped porte un `tenant_id` immuable. Avant toute lecture, mutation, export, replay, approbation ou opération asynchrone, le service propriétaire vérifie que le tenant de la ressource correspond au contexte. La Gateway ne peut pas remplacer ce contrôle métier.
15. Un identifiant global ou opaque n'est jamais une preuve d'appartenance. Les réponses aux objets d'un autre tenant ne doivent pas révéler leur existence ; la convention `404` non révélateur ou `403` uniforme sera fixée par domaine et testée.

### 4. Modèle de rôles et privilèges de plateforme

16. Les rôles de départ sont des capacités, pas des titres magiques : `Tenant Admin`, `Operator`, `Auditor`, `Requester` et `Approver` sont des rôles assignables dans un membership, avec RBAC + ABAC et politiques Authorization explicites.
17. `Global Admin` est un rôle de plateforme séparé. Il permet de gouverner les tenants (création, suspension, configuration globale), **pas de lire automatiquement les secrets, sessions, enregistrements ou données métier de chaque tenant**.
18. Toute intervention de support ou accès transversal à des données d'un tenant exige un mécanisme distinct de délégation temporaire (JIT), lié à un tenant explicite, une justification, une approbation indépendante, une durée maximale, un step-up, une bannière visible et un audit signé. Ce mécanisme est hors de l'incrément de fondation ; sans lui, l'accès transversal est refusé.
19. L'approbation d'une demande par son initiateur reste interdite. Les règles N+1, double validation, break-glass et séparation des tâches s'appliquent à l'intérieur du tenant et ne traversent jamais une frontière par défaut.

### 5. Isolation des données et des systèmes distribués

20. **PostgreSQL :** chaque table qui contient un objet tenant-scoped reçoit `tenant_id NOT NULL` après migration et backfill. Les requêtes gardent des prédicats explicites tenant-scoped. Une Row-Level Security (RLS) PostgreSQL en défense en profondeur est exigée pour les tables sensibles : `ENABLE` et `FORCE ROW LEVEL SECURITY`, rôle applicatif sans `BYPASSRLS`, tenant établi avec `SET LOCAL` dans la transaction. Un contexte absent ou vide ne voit aucune ligne. Les tests doivent couvrir les chemins SQL bruts et les pools de connexions ; aucune variable de session persistante entre transactions.
21. **OpenSearch :** chaque document indexé porte `tenant_id`; le filtre tenant est ajouté côté serveur à toute requête, agrégation, facette, suggestion, export et relecture. Le client ne peut pas retirer ou remplacer ce filtre. Les index globaux sont réservés aux seules données explicitement plateforme.
22. **Redis :** toute clé et entrée de cache tenant-scoped inclut le tenant, la version de membership et la version de politique. Aucun cache de décision ou d'objet sans tenant. Les changements de membership/politique invalident ou rendent inopérantes les entrées précédentes.
23. **MinIO / S3 :** chaque objet tenant-scoped porte le tenant dans son préfixe et ses métadonnées vérifiées côté serveur ; les autorisations de lecture/suppression ne reposent pas sur la connaissance d'une clé objet. Le tenant fait partie du contexte de chiffrement authentifié (AAD) quand le format le permet. Les buckets verrouillés et Object Lock restent inchangés.
24. **NATS / Kafka :** chaque événement métier tenant-scoped porte un tenant explicite dans une enveloppe versionnée. Le consommateur vérifie le tenant et l'identité du producteur ; un événement sans tenant, inconnu ou incohérent est rejeté/quarantiné, jamais traité dans un tenant par défaut. Les jobs planifiés portent un service principal et un tenant explicite.
25. **Audit et enregistrements :** le tenant fait partie de l'événement canonique signé, de la chaîne de hash et des métadonnées de session/recording. Les événements plateforme ont une portée explicite `PLATFORM`, sans tenant artificiel. Recherche, export, SIEM, restauration et vérification d'archives conservent le même périmètre.
26. Les identifiants de tenant ne sont jamais dérivés d'un nom, d'un domaine, d'un chemin utilisateur ou d'un en-tête proxy. Ils sont générés côté serveur, stables, opaques et non réutilisables.

### 6. Migration du mono-tenant

27. **Un tenant initial unique est créé lors de la migration**, avec un identifiant généré et consigné. Toutes les données existantes sont attribuées à ce tenant avant l'activation des contrôles. Il n'y a pas de conversion silencieuse d'une installation existante en plateforme multi-tenant ouverte.
28. Les rôles globaux existants et politiques doivent être classés explicitement avant migration : rôle tenant, rôle plateforme ou rôle retiré. `platform-admin` ne devient pas automatiquement `Tenant Admin` et ne reçoit pas de droits de lecture des données de tous les tenants.
29. Les ressources et agrégats à inventorier et backfiller comprennent au minimum : comptes privilégiés et secrets, sessions et demandes, hiérarchie et approbations, politiques et décisions, événements et archives d'audit, enregistrements vidéo/terminal et index, pièces jointes, intégrations, connecteurs, alertes, exports, projections de recherche, caches et jobs en attente.
30. Le basculement est une opération coordonnée. Une version ancienne qui ne sait pas propager le tenant doit échouer fermée sous RLS ; aucune variable `LEGACY_TENANT`, bypass SQL ou route de compatibilité ne peut lui laisser accès aux données. Les migrations sont additives, versionnées et testées sur copie représentative avant activation.
31. Les identifiants et contenus historiques ne sont pas déplacés vers un autre tenant par simple changement de rôle. Une future migration inter-tenant sera un workflow séparé, approuvé, atomique par lot et audité.

## Contrats proposés (non implémentés)

| Contrat | Évolution proposée | Autorité / validation |
|---|---|---|
| Public REST | Sélecteur de tenant facultatif seulement pour routes tenant-scoped (`X-OpenBastion-Tenant`) ; réponse expose le tenant résolu dans les métadonnées non sensibles | Gateway valide le membership ; le client ne fournit jamais les rôles |
| `/auth/v1/verify` interne | Retourne les rôles de plateforme et l'état d'identité ; une lecture dédiée résout le membership demandé | Authentication, sans cache dans le premier incrément |
| `common.v1.RequestContext` | `tenant_id`, `scope`, `membership_revision` ajoutés sans réutiliser de numéros de champs | contexte reconstruit côté serveur et transporté sous mTLS |
| `Authorization.CheckAccess` | `scope` + `tenant_id` obligatoires pour une décision tenant-scoped | Authorization applique les politiques de portée exacte |
| Politiques | `scope_type` explicite et `tenant_id` nullable uniquement pour `PLATFORM`, avec contrainte cohérente ; unicité incluant la portée | aucun wildcard ne traverse les tenants |
| Objets métier | `tenant_id` obligatoire sur toutes les entités tenant-scoped ; immuable après création | service propriétaire + RLS |
| Événements | enveloppe versionnée avec `tenant_id` ou `scope=PLATFORM` | producteur authentifié, consommateur fail-closed |

Aucune route publique de création de tenant ou de membership, aucun nouveau champ OpenAPI et aucun changement de JWT ne sont introduits par ce document. Ils feront l'objet des incréments après acceptation de cet ADR.

## Ordre d'implémentation proposé

1. **TEN-01a — Contrat de contexte :** types Go/Protobuf, résolution membership dans Authentication, middleware Gateway, registre des portées de routes, tests de falsification du tenant et compatibilité mono-tenant.
2. **TEN-01b — Autorisation :** politiques tenant/platform, `CheckAccess`, capacités, explication/simulation, migration et revue des politiques existantes.
3. **TEN-02a — Données PostgreSQL :** tenant_id, backfill, contraintes, RLS FORCE, rôle DB sans bypass, tests sur processus réels et connexions de pool.
4. **TEN-02b — Surfaces distribuées :** Vault, Session Broker, Workflow, Audit, Recorders, OpenSearch, Redis, MinIO, NATS/Kafka, jobs et exports.
5. **TEN-02c — Preuve d'isolation :** tests adversariaux à deux tenants et trois identités (membre, admin tenant, admin plateforme) couvrant IDOR, recherche, agrégats, pagination, replay, secrets, workflow, événements et caches.
6. **TEN-01c — Gestion des memberships :** API d'administration, invitations/provisionnement SCIM et UI tenant selector, seulement après que le contexte et l'isolation sont démontrés.
7. **OPS-01 — Validation Shadow/Takeover par tenant :** attacher tenant et membership aux sessions, demandes d'observation/prise en main, preuves RDP/VNC réelles, révocation, audit, replay et restitution multi-réplicas. Les flags restent désactivés tant que les critères ne sont pas satisfaits.

## Critères d'acceptation et tests de sécurité

- Deux tenants A et B, mêmes rôles et ressources homonymes : A ne lit, ne modifie, ne liste, n'exporte ni ne rejoue aucun objet de B.
- Un utilisateur membre de A et B change de tenant : la requête suivante utilise les nouveaux rôles ; aucune session, socket, cache, filtre ou pièce jointe de A n'est réutilisée implicitement dans B.
- Un membre A forge `tenant_id=B` dans le corps, l'URL, un paramètre de recherche, un message interne ou un en-tête client : la Gateway reconstruit le contexte ou refuse ; aucun service ne fait confiance à la valeur forgée.
- Un Tenant Admin A ne peut ni énumérer B ni administrer ses membres, politiques, secrets, sessions ou intégrations.
- Un Global Admin peut gérer les métadonnées de plateforme mais ne lit aucun secret/session/recording de tenant sans délégation JIT explicitement approuvée.
- Contexte absent, membership révoqué, version périmée, service Authentication/Authorization indisponible, filtre OpenSearch absent, tenant manquant dans un événement ou variable RLS non définie : aucun accès et aucune fuite partielle.
- Tests PostgreSQL avec le rôle applicatif réel, `FORCE ROW LEVEL SECURITY`, transaction commit/rollback, pool réutilisé, requêtes préparées, jobs et migrations ; tests mutation sur suppression de chaque prédicat/filtre.
- Tests de recherche couvrant hits, `total`, facettes, agrégations, suggestions, exports et pagination ; tests objets couvrant URL présignée, copie, restauration et suppression.
- Tests d'événements couvrant tenant manquant, tenant falsifié, service producteur non autorisé, rejeu et reprise DLQ.
- Tests de migration depuis une base mono-tenant représentative : comptage avant/après, aucune ligne orpheline, signatures d'audit/recording vérifiables, rollback documenté et aucune période où une ancienne réplique contourne l'isolation.
- Tests de performance : coût de lecture membership à chaque requête, coût RLS, fan-out des index et charge de recherche ; seuils à établir par mesure, pas par supposition.

## Conséquences

- (+) L'identité d'une personne reste stable et peut être membre de plusieurs organisations sans dupliquer ses facteurs MFA.
- (+) La portée est explicite de la Gateway jusqu'au stockage et au replay ; l'Authorization Service reste le point de décision RBAC/ABAC.
- (+) Les privilèges de plateforme ne se transforment pas en accès implicite aux données clients.
- (+) Une révocation de membership peut prendre effet à la requête suivante, comme la désactivation et le retrait de rôles d'ADR-0229.
- (−) **Aucune isolation multi-tenant n'est livrée par cet ADR proposé.** Les écrans du prototype ne doivent pas être présentés comme une fonctionnalité active.
- (−) Le changement touche presque tous les agrégats, contrats internes, index, stores et projections ; la migration doit être découpée et testée sur des données réalistes.
- (−) L'Authentication Service devient le point de lecture des memberships à chaque requête ; son indisponibilité ferme les routes tenant-scoped. Les performances et le budget de connexions restent à mesurer.
- (−) RLS ne remplace pas les contrôles d'autorisation métier ; une mauvaise politique SQL, un rôle `BYPASSRLS` ou un `SET LOCAL` mal borné peut annuler la défense. Les rôles DB et les transactions doivent être audités.
- (−) Les données plateforme et tenant exigent une taxonomie claire. Toute route non classée reste indisponible en production multi-tenant.
- (−) La délégation de support inter-tenant est exclue du premier incrément ; l'exploitation devra fonctionner sans accès transversal jusqu'à un ADR dédié.
- (−) La fédération externe (Entra ID, OIDC, LDAP) ne définit pas automatiquement le tenant OpenBastion : les règles de mapping et de provisioning devront être configurées explicitement.

## Alternatives envisagées

- **Un compte utilisateur par tenant :** écarté. Cela duplique les facteurs, fragmente l'audit, rend les identités fédérées ambiguës et complique la révocation globale.
- **Mettre seulement `tenant_id` dans le JWT :** écarté comme autorité. Le jeton peut être ancien, le membership révoqué ou les rôles changés ; le contexte doit être résolu côté serveur à chaque requête. Le JWT reste l'identité du principal.
- **Faire confiance au tenant transmis par le navigateur :** écarté. Un header ou un champ JSON est une sélection, jamais une preuve d'appartenance.
- **Dupliquer toutes les bases par tenant :** écarté en première étape. Cela multiplie les migrations, connexions, sauvegardes et coûts opérationnels ; cela ne supprime pas les fuites via recherche, bus, audit ou stockage partagé.
- **Un schéma PostgreSQL par tenant :** écarté pour le premier incrément, pour les mêmes coûts et les migrations dynamiques. Peut être réévalué pour une offre dédiée à forte isolation.
- **RLS seule sans prédicats applicatifs :** écarté. Elle ne protège pas les systèmes externes et ne rend pas les décisions métier explicables ; elle est une défense en profondeur.
- **Ajouter un nouveau microservice Tenant dès maintenant :** écarté pour la fondation. Authentication est déjà l'autorité des identités et des rôles relus à chaque requête ; un nouveau service augmenterait le fan-out et les pannes sans bénéfice démontré. Une extraction reste possible plus tard.
- **Considérer `platform-admin` comme accès à tous les tenants :** écarté. Le rôle d'administration de la plateforme n'est pas une délégation d'accès aux secrets et sessions des clients.

## Décisions explicites demandées au propriétaire

1. Valider l'identité globale et les memberships tenant-scoped, avec Authentication comme autorité initiale.
2. Valider le tenant transmis comme simple sélecteur public, revérifié à chaque requête, et l'absence de tenant par défaut.
3. Valider la séparation stricte des rôles plateforme et tenant, notamment l'absence d'accès automatique aux données pour `Global Admin`.
4. Valider PostgreSQL RLS `FORCE` en défense en profondeur, en plus des prédicats dans les services.
5. Valider la migration de toutes les données existantes vers un tenant initial unique, avec classification manuelle des rôles/politiques avant bascule.
6. Garder la délégation JIT inter-tenant hors du premier incrément, avec refus par défaut jusqu'à son ADR dédié.

**Tant que ces décisions ne sont pas acceptées, aucun code backend, migration SQL, contrat OpenAPI/protobuf ou sélecteur de tenant de production ne doit être implémenté.**

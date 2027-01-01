# Phase 5 — Lot 5 : backlog d'implémentation priorisé

**Date :** 27 décembre 2026
**Référence :** [`phase-5-lot-5-synthese.md`](phase-5-lot-5-synthese.md)

Ce backlog décrit les travaux restants après comparaison du prototype avec les applications et contrats présents dans le dépôt. Les priorités portent sur les dépendances d'architecture et les risques, pas sur l'ordre visuel des maquettes.

## P0 — Bloquants d'architecture ou de mise en service

### TEN-01 — ADR du modèle Multi-Tenant et du contexte d'organisation

**Cible :** Authentification, Authorization, Gateway, services métier, Admin UI, User Portal.
**État :** contrat public de tenant et modèle de rôles global/tenant non établis dans OpenAPI.

Travail attendu :
- définir tenant, organisation, membership, rattachement des ressources et relations inter-tenants ;
- distinguer Global Admin, Tenant Admin, Operator, Auditor et titulaire de session ;
- définir la provenance et la durée de vie du contexte tenant, son injection côté Gateway et sa propagation mTLS/gRPC ;
- définir les capacités et attributs ABAC évalués pour chaque ressource, y compris les ressources sans tenant explicite ;
- décider comment les utilisateurs multi-tenant changent de contexte et comment les tâches système agissent sans usurper un tenant ;
- définir audit, migration des données existantes, compatibilité mono-tenant et comportement fail-closed.

**Critères d'acceptation :** ADR accepté ; matrice rôles × ressources × actions ; contrats de contexte versionnés ; tests négatifs d'accès cross-tenant spécifiés ; aucune interface de sélection tenant n'est codée avant cette décision.

### TEN-02 — Isolation inter-tenant de bout en bout

**Dépend de :** TEN-01.
**Cible :** Gateway, Authorization, Broker, Vault, Audit, Workflow, Search et services de données.

Travail attendu : tests d'accès direct par ID, pagination, recherche, export, replay, commandes, secrets, approbations, sessions, notifications et opérations asynchrones. Tester aussi les identifiants forgés, les claims absents/obsolètes, le changement de tenant en cours de session et les tâches de fond.

**Critères d'acceptation :** aucun objet d'un autre tenant n'est lisible ou modifiable ; refus par défaut si le contexte manque ; audit de la décision sans divulgation de l'objet interdit ; mêmes garanties sur REST, gRPC, workers et exports ; tests multi-réplicas.

### OPS-01 — Dossier de mise en service ADR-0205 / ADR-0206

**Cible :** Docker Compose, Kubernetes/Helm, Gateway, Session Broker, RDP/VNC Proxy, Audit, Recorder, Admin UI et User Portal.
**État :** fonctionnalités présentes dans le code et les contrats ; Takeover désactivé par défaut ; état documentaire Shadow à réconcilier.

Travail attendu :
- vérifier que `SESSION_TAKEOVER_ENABLED` est cohérent sur Broker, proxy et builds des deux interfaces ;
- vérifier `WEB_SHADOW_ATTACH_STORE=redis`, Redis HA, TLS, ACL, secrets et clés dédiées, sans fallback mémoire en production ;
- exécuter les parcours réels RDP et VNC : consentement, notification persistante, shared/exclusive, attribution des entrées, replay et restitution ;
- tester expiration, proxy perdu, redémarrage, audit indisponible, Recorder indisponible, Redis indisponible et bascule entre réplicas ;
- prouver qu'aucune entrée observateur Shadow n'atteint le canal input ;
- vérifier qu'une perte d'audit/enregistrement ferme l'action et restaure le contrôle conformément aux ADR ;
- documenter l'exploitation, les métriques, alertes, rotation des clés et procédure de désactivation d'urgence.

**Critères d'acceptation :** rapport de tests signé et reproductible sur processus réels ; aucun chemin d'activation partielle ; aucune capacité ni image sans audit/enregistrement requis ; configuration de production explicitement documentée. Ne pas activer le flag par défaut dans ce lot.

## P1 — Évolutions fonctionnelles dépendant des contrats backend

### INF-01 — Inventaire d'infrastructure vivant

**État :** écran `/infrastructure` présent ; contrat de topologie et de métriques opérationnelles à formaliser.

Définir API et permissions pour connecteurs, cibles, clusters, état de santé, synchronisation, capacité et métriques. Distinguer disponibilité du connecteur et disponibilité de la cible. Prévoir provenance, horodatage, fraîcheur et état inconnu.

**Critères :** aucune donnée illustrative ; indicateurs avec `asOf` et état stale ; scope tenant ; permissions séparées lecture/administration ; tests de panne de source ; actions auditées.

### ID-01 — Administration des fournisseurs d'identité

**État :** `IdentitySettings.tsx` est informatif ; les sources sont actuellement chargées par Authentication depuis une configuration protégée au démarrage.

Décider si les fournisseurs sont administrables dynamiquement ou restent déclaratifs. Si dynamique : API de lecture/écriture, validation, test de connexion, rotation des secrets, historique de changements, rollback et audit. Définir précisément OIDC, LDAP/AD, Entra ID, SAML, SCIM et les capacités réellement supportées.

**Critères :** aucun secret relu dans l'UI ; écriture via API autorisée ; validation avant activation ; modification atomique ; audit avant effet ; erreur de fournisseur visible sans exposer de secrets.

### INT-01 — Administration des intégrations et canaux

**État :** `IntegrationSettings.tsx` décrit les intégrations et canaux ; ce n'est pas un gestionnaire dynamique de connecteurs.

Définir le cycle de vie des webhooks, Slack, Teams et ITSM (ServiceNow/Jira) : credentials, validation, scopes, signature, retry, dead-letter, rotation, suppression et audit.

**Critères :** aucun token affiché après création ; secrets chiffrés côté serveur ; test de connectivité sans divulgation ; contrôle SSRF/egress ; état et dernière synchronisation sourcés ; gestion des erreurs et des quotas.

### AUD-01 — Rapports, preuves et rétention

**État :** journal vérifié et détail signé disponibles (`/audit/events`, `/audit/events/{eventId}`) ; rapport d'activité privilégiée disponible (`/reports/privileged-activity`).

Compléter l'inventaire réel des sous-vues `reports`, `evidence`, `retention`. Identifier les fonctions existantes et les contrats manquants avant tout nouvel écran : exports vérifiables, politiques de rétention, légal hold, preuve d'intégrité et traçabilité des consultations.

**Critères :** chaque rapport indique son périmètre, sa période, son horodatage et ses limites ; exports signés/vérifiables ; lecture et export eux-mêmes audités ; aucune affirmation de conformité/certification sans preuve.

### SEARCH-01 — Recherche transversale bornée par les droits

**État :** journal d'audit filtrable par acteur/action/période ; recherche de commandes enregistrées disponible ; recherche non universelle.

Définir les corpus indexés (audit, commandes, sessions, enregistrements vidéo, ressources), leurs politiques de rétention et leur modèle d'autorisation. Chaque résultat doit être revalidé avant ouverture ; indexer ne doit jamais élargir les droits du service source.

**Critères :** recherche tenant-scoped ; aucune fuite par facette, total, extrait ou suggestion ; pagination stable ; suppression/expiration propagée ; résultat et accès au détail auditables.

### WORK-01 — Workflow et approbations avancés

**État :** demandes break-glass, hiérarchie d'approbation, consentement Shadow et revues de commandes existent ; un moteur générique N+1/quorum/ITSM n'est pas établi par ces seuls parcours.

Définir un modèle de workflow versionné : approbateurs, quorum, délégation, fenêtre horaire, durée, ticket externe, annulation, expiration, révision et idempotence. Garder les décisions Shadow et les approbations de session distinctes.

**Critères :** aucune auto-approbation non autorisée ; séparation des tâches ; transitions atomiques ; revalidation des permissions au moment de décider ; audit signé ; intégrations ITSM en échec = politique explicite, jamais approbation implicite.

### UX-01 — États d'autorisation et d'erreur sur les applications réelles

**État :** plusieurs frontières sont déjà gérées dans les vues actuelles ; la validation exhaustive du prototype ne couvre pas toutes les pages de production.

Établir une matrice commune 401/403/404/409/429/5xx, timeout, données partielles, état stale, session expirée et perte de connexion. Harmoniser sans cacher les distinctions de sécurité propres à chaque domaine.

**Critères :** aucune mutation déclarée réussie avant confirmation serveur ; aucun retry automatique non idempotent ; 403 n'expose pas l'existence d'une ressource ; 409 réconcilie la révision ; 503 ferme les actions dépendantes.

## P2 — Qualité, ergonomie et performance

### A11Y-01 — Audit WCAG 2.2 AA des applications de production

**État :** Lot 4 valide des interactions du prototype ; cela ne prouve pas la conformité de l'Admin UI et du User Portal.

Exécuter tests clavier, focus, landmarks, formulaires, tableaux, dialogues, contrastes, zoom, lecteurs d'écran et réduction des animations sur les parcours réels FR/EN.

**Critères :** audit manuel documenté ; aucun blocage clavier ; annonces de statut et erreurs accessibles ; focus restitué ; contrastes conformes ; plan de correction des écarts.

### RESP-01 — Matrice responsive de production

Tester les pages réelles aux largeurs 1440, 1280, 768, 390, 375 et 320 px, portrait/paysage, zoom 200 %, tables et panneaux d'inspection.

**Critères :** aucun débordement de page ; tables scrollables dans leur conteneur ; actions accessibles ; aucune information perdue ; preuve par capture et tests automatisés.

### PERF-01 — Fractionnement des bundles

**Constat :** les builds réussissent, mais les bundles principaux Admin UI et User Portal dépassent 500 kB minifiés.

Analyser les imports, différer les écrans lourds et composants de replay/workbench, puis mesurer taille gzip, LCP et navigation sur réseau contraint.

**Critères :** budgets documentés ; aucun ralentissement de navigation critique ; les écrans lazy-loaded gardent un fallback accessible ; pas de hausse du nombre de dépendances sans justification.

### DOC-01 — Réconciliation des documents de référence

- dater explicitement `docs/ui/reference-screens-audit.md` comme photographie historique ;
- harmoniser le statut du stockage Shadow dans `docs/api/rest/session-shadow-internal.md` après vérification du code ;
- compléter `docs/api/README.md` depuis OpenAPI sans dupliquer les schémas ;
- faire pointer les guides d'exploitation vers les configurations réellement testées.

**Critères :** aucun statut contradictoire ; chaque capacité marquée « disponible », « conditionnelle », « planifiée » ou « absente » avec preuve et date.

## Ordre recommandé

1. TEN-01 — ADR Multi-Tenant & Authorization Context.
2. TEN-02 — preuve d'isolation inter-tenant (en parallèle du backend après acceptation de TEN-01).
3. OPS-01 — dossier de mise en service ADR-0205/0206, en parallèle mais sans activer les flags par défaut.
4. DOC-01 — réconciliation des contrats et guides pour disposer d'une source de vérité.
5. P1 — Infrastructure, Identités, Intégrations, Audit et Search selon les contrats acceptés.
6. UX-01, A11Y-01, RESP-01 et PERF-01 sur chaque incrément de production, pas en phase finale uniquement.

## Hors périmètre de ce backlog

- Aucun sélecteur de tenant fictif ou changement de rôle côté navigateur.
- Aucun nouveau endpoint REST/gRPC défini avant l'ADR tenant et les contrats de domaine.
- Aucune migration des écrans prototypes vers `web/admin-ui` ou `web/user-portal` sans comparaison avec les composants existants.
- Aucun changement des valeurs par défaut de Shadow/Takeover.

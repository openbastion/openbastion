# Phase 5 — Lot 5 : synthèse finale et passage vers la production

**Statut : terminé — 27 décembre 2026**
**Branche d'étude :** `admin-ui-refactor-2`
**Périmètre :** synthèse UX, cartographie de l'existant, critères de passage en production et backlog priorisé. Aucun écran de production ni contrat API n'a été modifié dans ce lot.

## 1. Décision générale

La Phase 5 est terminée pour le périmètre prototype. Elle ne constitue pas une refonte de l'Admin UI ou du User Portal : elle fournit une référence de parcours, d'interactions, de responsive et d'accessibilité pour les travaux de production.

**Le prototype n'est pas la source de vérité fonctionnelle.** L'Admin UI et le User Portal possèdent déjà des implémentations réelles, des contrats API et des contrôles de sécurité qui ne doivent pas être remplacés par les simulations du prototype. Avant tout portage d'un écran, il faut réutiliser l'existant et vérifier le contrat serveur associé.

La priorité architecturale qui ressort de l'audit est le multi-tenant : le modèle d'organisation, le contexte de tenant et les frontières d'autorisation ne sont pas définis par un contrat public suffisamment complet. Aucun sélecteur de tenant ni aucune interface Global Admin / Tenant Admin / Operator ne doit être rendu opérationnel avant cette décision backend.

## 2. État de la Phase 5

| Lot | Résultat | Preuve / livrable |
|---|---|---|
| Lot 1 — parcours et responsive | Terminé | 5 parcours × 5 largeurs : 25/25 sans débordement horizontal ; écran Demandes d'accès ajouté au prototype. [`phase-5-lot-1-validation.md`](phase-5-lot-1-validation.md) |
| Lot 2 — harmonisation responsive | Terminé | Variantes desktop/tablette/mobile pour les cinq parcours ; 25/25 combinaisons viewport sans débordement horizontal. [`phase-5-lot-2-responsive.md`](phase-5-lot-2-responsive.md) |
| Lot 3 — interactions | Terminé | 61 assertions Chromium réussies ; scénarios de demandes, approbations, audit et sessions simulés localement. [`phase-5-lot-3-interactions.md`](phase-5-lot-3-interactions.md) |
| Lot 4 — accessibilité et sécurité UX | Terminé | 20 assertions Chromium réussies ; navigation clavier, focus, dialogues, réduction des animations et garde-fous ADR-0206. [`phase-5-lot-4-accessibilite-securite.md`](phase-5-lot-4-accessibilite-securite.md) |
| Lot 5 — synthèse et backlog | Terminé | Présent document et [`phase-5-lot-5-backlog.md`](phase-5-lot-5-backlog.md). |

Les assertions des Lots 1, 3 et 4 sont des validations du prototype. Elles ne doivent pas être additionnées ou présentées comme un taux de couverture des applications de production.

## 3. Cartographie réelle des interfaces

### 3.1 Admin UI

La navigation est centralisée dans `web/admin-ui/src/app/navigation.ts` (ADR-0137). Les destinations, sous-vues et capacités requises proviennent d'une seule déclaration :

| Destination | Route | Sous-vues déclarées |
|---|---|---|
| Vue d'ensemble | `/overview` | Vue d'ensemble |
| Accès privilégiés | `/access` | `resources`, `accounts`, `policies`, `requests`, `hierarchy`, `users` |
| Sessions | `/sessions` | `live`, `mine`, `history`, `recordings`, `alerts`, `reviews`, `commands` |
| Infrastructure | `/infrastructure` | Écran dédié présent ; inventaire/topologie dynamique à distinguer des éléments de présentation actuels |
| Audit & conformité | `/audit` | `journal`, `reports`, `evidence`, `retention` |
| Sécurité | `/security` | Centre de sécurité / posture |
| Paramètres | `/settings` | `general`, `security`, `identities`, `integrations`, `notifications` |

Les capacités de navigation sont une aide d'interface, pas une autorisation. La Gateway et les services restent les autorités pour chaque lecture et mutation. Les routes inconnues sont traitées comme 404 ; les écrans protégés disposent de contrôles de capacités.

### 3.2 User Portal

Le User Portal conserve un shell et une navigation distincts. Ses neuf destinations principales sont :

- `/` — accueil ;
- `/resources` et `/resources/:resourceId` ;
- `/requests` et `/requests/:requestId` ;
- `/sessions` et `/sessions/:sessionId` ;
- `/approvals` ;
- `/activity` ;
- `/notifications` ;
- `/security`, `/security/mfa`, `/security/devices` ;
- `/profile`.

Les parcours terminal, SFTP et workbench sont des routes dédiées, dont certaines sont activées par configuration. Le jeton reste en mémoire ; un lien profond revient à la route demandée après authentification.

### 3.3 Correspondance des cinq parcours prototypes

| Parcours prototype | Réalisation de production à réutiliser | Limite à conserver |
|---|---|---|
| Sessions | Admin UI : `features/sessions`, historique, enregistrements, alertes, inspections et revues. User Portal : `pages/sessions`, détail, workspace et connexions. | Ne pas transformer une liste de demandes autorisées en inventaire global de sessions. Ne pas contourner le droit de lecture d'une session en réutilisant un droit de décision. |
| Inspection / Shadowing | Admin UI : `ShadowObservation.tsx`, `ShadowViewer.tsx`. User Portal : `ScreenWorkspace.tsx`. Contrats `/sessions/{id}/shadow-*` documentés dans OpenAPI. | Shadow est une observation en lecture seule : aucune entrée, commande, clipboard, resize ou transfert ne doit être ouvert à l'observateur. Le budget, le consentement, le MFA, l'audit et la fermeture restent côté serveur/proxy. |
| Prise en main RDP/VNC | Admin UI : `TakeoverControl.tsx`. User Portal : `ScreenWorkspace.tsx`. Contrats `/sessions/{id}/takeover-*` dans OpenAPI. | Fonction réelle, mais désactivée par défaut à la livraison (`SESSION_TAKEOVER_ENABLED=false`). Les interfaces doivent être construites avec `VITE_SESSION_TAKEOVER_ENABLED=true` uniquement pour les environnements de validation/activation prévus. La configuration des services et du stockage partagé doit être cohérente. |
| Demandes d'accès | User Portal : `Requests.tsx`, `RequestDetail.tsx`, routes `/requests`. Admin UI : demandes dans `/access/requests`. | La demande n'accorde pas l'accès ; le serveur décide, contrôle les politiques, les validations et l'échéance. Le prototype Lot 3 ne faisait que préparer une simulation locale. |
| Inbox d'approbation | User Portal : `Approvals.tsx` et `LoginApprovalInbox`. Admin UI : file des demandes break-glass, hiérarchie et revues. | Distinguer approbation de connexion, approbation break-glass, consentement Shadow et revue de commande. Ces décisions n'ont ni la même ressource ni la même permission. |
| Audit Explorer | Admin UI : `AuditJournal.tsx`, `/audit/events` et `/audit/events/{eventId}` ; alertes dans `SessionAlerts.tsx`. | Le journal signé existe. Une lecture est elle-même auditée ; une indisponibilité de vérification ne doit jamais être présentée comme une chaîne valide ou comme un résultat partiel. |

Le prototype conserve volontairement des états simulés (403/409/429/503, préparation de demande, export, step-up) qui ne sont pas des réponses backend. Il ne faut pas copier ces simulations dans les applications réelles.

## 4. Capacités déjà disponibles et frontières constatées

### Journal d'audit

Le contrat OpenAPI expose `GET /audit/events` et `GET /audit/events/{eventId}` (ADR-0212). La liste et le détail lisent la chaîne et ses archives, exigent `audit:journal:read`, et écrivent l'événement de lecture avant de répondre. Le détail expose la signature. Ce périmètre est déjà bien au-delà de l'ancien audit de référence de novembre 2026.

Le rapport `GET /reports/privileged-activity` existe également. Les sous-vues de conformité ne doivent toutefois pas être interprétées comme la preuve que toute la gestion de rétention, tous les exports d'évidence ou tous les rapports réglementaires sont disponibles.

### Shadow et Takeover

ADR-0205 et ADR-0206 ne sont pas de simples concepts de maquette : leurs routes, composants de production, états, MFA, décisions et mécanismes proxy sont présents dans le dépôt. La prise en main est volontairement désactivée par défaut ; `SESSION_TAKEOVER_ENABLED` coordonne le Broker, le proxy et les deux interfaces. Le stockage de tickets Shadow/Takeover est une configuration séparée (`WEB_SHADOW_ATTACH_STORE`) ; le mode Redis exige une configuration dédiée, TLS, ACL, clés et un service Redis adapté à la haute disponibilité.

**Décision de mise en service :** ne pas activer la fonction en production sur la seule base d'un build vert. Exiger une preuve de déploiement complet avec configuration cohérente, tests sur processus RDP/VNC réels, plusieurs réplicas et pannes d'Audit/Recorder/Redis, puis conserver le flag désactivé partout ailleurs.

### Infrastructure, identités et intégrations

- L'écran Infrastructure existe. Il ne faut pas le décrire comme « absent », mais distinguer sa présentation actuelle d'une topologie vivante alimentée par une API de découverte, d'état et de métriques.
- `IdentitySettings.tsx` est une page d'information en lecture seule : les sources d'identité sont chargées par Authentication depuis une configuration protégée au démarrage. Ce n'est pas un gestionnaire dynamique de fournisseurs.
- `IntegrationSettings.tsx` décrit les intégrations et canaux pris en charge ; ce n'est pas un CRUD de connecteurs ou de secrets.
- Aucun sélecteur de tenant ni contrat global de contexte tenant n'a été trouvé dans OpenAPI. Le rôle d'administrateur de plateforme ne doit pas être assimilé implicitement à un rôle tenant.

## 5. Écarts documentaires à traiter

L'audit `docs/ui/reference-screens-audit.md` date du 16 novembre 2026. Ses constats « aucun écran Infrastructure », « pas de journal d'audit global » et « paramètres réduits aux préférences locales » sont des constats historiques, contredits par l'état actuel du dépôt. Le document doit rester identifiable comme photographie historique et être remplacé, à terme, par une matrice maintenue.

`docs/api/rest/session-shadow-internal.md` contient des paragraphes de statuts incompatibles : un passage indique que le registre Redis n'est pas livré, tandis qu'une section ultérieure décrit son stockage HA et ses contrôles. Il faut vérifier le code et les profils de déploiement, puis fusionner ces paragraphes en un statut unique daté.

`docs/api/README.md` est un résumé utile mais incomplet au regard d'OpenAPI : plusieurs routes actuelles (journal d'audit, alertes, replay vidéo, commandes, approbations et détails Shadow/Takeover) ne sont pas représentées dans son tableau. Il faut le synchroniser sans recopier les contrats OpenAPI ni créer une seconde source de vérité.

## 6. Validation exécutée dans InstaBox

Commande : `make ui-test ui-build`.

| Contrôle | Résultat |
|---|---|
| Construction du package `@openbastion/icons` | PASS |
| Contraste des design tokens clair/sombre | PASS |
| Contrôle des couleurs applicatives | PASS — aucune couleur codée en dur détectée dans les périmètres contrôlés |
| Thème Tailwind | PASS — toutes les valeurs sont des tokens |
| Admin UI — Vitest | 91 fichiers, 860 tests PASS |
| User Portal — Vitest | 28 fichiers, 417 tests PASS |
| Admin UI — TypeScript + Vite + contrôle du bundle de production | PASS |
| User Portal — TypeScript + Vite | PASS |
| Prototype Phase 5 — TypeScript + Vite | PASS — 49 modules transformés |
| `git diff --check` | À exécuter après ajout des présents documents |

Les builds Admin UI et User Portal affichent un avertissement Vite : certains chunks minifiés dépassent 500 kB. Le build réussit, mais le fractionnement du bundle est une amélioration de performance à planifier.

Avertissements de tests observés : avertissements React `act(...)` dans quelques tests et avertissements de dépendances circulaires provenant de l'environnement de test. Ils n'ont pas fait échouer les suites. Les tests jsdom ne remplacent pas un test navigateur ou lecteur d'écran.

**Non couvert par cette validation :** E2E de production avec backend réel, matrice RDP/VNC multi-réplicas, audit WCAG 2.2 AA complet, lecteur d'écran réel, test mobile natif, mesure de performance sur réseau lent et validation CI GitHub du commit final.

## 7. Critères de passage du prototype vers la production

1. Réutiliser les composants et contrats de production ; aucune nouvelle API frontend ne doit appeler directement un microservice, une base, un bus ou MinIO.
2. Toutes les autorisations sont revérifiées par la Gateway et le service métier ; la visibilité d'un lien ou d'un bouton n'accorde jamais un droit.
3. Les erreurs 401/403/404/409/429/5xx ont un état explicite, sans faux succès ni retry d'une mutation non idempotente.
4. Toute action sensible a une confirmation adaptée, un feedback accessible et un événement d'audit produit côté serveur.
5. Aucune donnée fictive, aucun score de risque, aucune métrique de disponibilité et aucun statut de connecteur ne sont affichés comme réels.
6. Les interfaces restent séparées : Admin UI pour les opérations autorisées, User Portal pour le titulaire de session et ses demandes/consentements.
7. FR/EN, thèmes clair/sombre, responsive, clavier, focus, lecteurs d'écran et réduction des animations sont testés sur les applications réelles, pas seulement sur le prototype.
8. Les fonctions RDP/VNC Shadow et Takeover restent fermées par défaut et ne sont activées qu'après les preuves de déploiement décrites ci-dessus.

## 8. Prochaine étape recommandée

Ouvrir une phase d'architecture **Multi-Tenant & Authorization Context** : ADR du modèle tenant, du contexte propagé, de la séparation Global Admin / Tenant Admin / Operator, des rôles et des permissions, puis tests d'isolation inter-tenant. Après validation de ces contrats, seulement, concevoir le sélecteur de tenant et les vues globales.

Le backlog détaillé, ses dépendances et ses critères d'acceptation sont dans [`phase-5-lot-5-backlog.md`](phase-5-lot-5-backlog.md).

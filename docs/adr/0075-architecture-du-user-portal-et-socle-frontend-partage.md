# ADR-0075 — Architecture du User Portal et socle frontend partagé

**Statut** `Remplacé par ADR-0185` · 4 décembre 2026 · proposé le 6 novembre 2026, accepté par le propriétaire du projet le 4 décembre 2026 (« Accepté ADR-0075 et créer web/user-portal/ »).

**Note de remplacement (8 décembre 2026)** — La décision du § 7 sur l'absence du User Portal dans la prévisualisation Base44 est remplacée par [ADR-0185](0185-le-user-portal-est-servable-par-la-gateway-dans-la-previsualisation-base44.md). Le reste de l'ADR-0075 demeure applicable.

**Note à l'acceptation (4 décembre 2026)** — Le texte ci-dessous est celui du 6 novembre. Ce qui a changé depuis :

- **Routeur** : [ADR-0137](0137-navigation-adressable-de-l-admin-ui-avec-react-router.md) est `Accepté` (24 novembre 2026) et l'Admin UI utilise `react-router`. Pour le User Portal, la règle du § 1 tient : son routeur se décide à part, et UP-01 n'en ajoute pas.
- **Paquets partagés** : `web/packages/` contient aujourd'hui `design-tokens`, `icons` et `ui`. `api-client`, `contracts` et `utilities` n'existent pas encore. Ils naîtront quand une seconde application en aura l'usage réel (§ 3), pas avant.
- **Contrats publics** : [ADR-0161](0161-le-self-service-d-un-operateur-repose-sur-deux-lectures-ses-comptes-utilisables-et-ses-sessions.md) fournit les deux lectures que les lots UP-02 et UP-04 consomment, `GET /me/accounts` et `GET /me/sessions`. L'Admin UI les affiche déjà (#370) ; le portail les reprendra.
- **Hébergement (§ 7)** : aucun chemin `/portal/` n'est servi par la Gateway. Le chemin de montage sera défini et testé avant toute exposition.


## Contexte

OpenBastion possède une application d'administration `web/admin-ui/`, dont la pile, le mode de service et les contraintes de sécurité sont définis par l'ADR-0036. Le portail destiné aux utilisateurs finaux répond à un autre objectif : découvrir les ressources auxquelles ils ont droit, demander un accès, lancer une session proxifiée, suivre leurs demandes et consulter leur activité.

Ces deux interfaces partagent des besoins transverses (tokens visuels, primitives accessibles, icônes, client API et types de contrats), mais ne partagent ni les mêmes parcours, ni les mêmes responsabilités métier. Faire du portail une section de l'Admin UI mélangerait les usages opérateur et self-service et compliquerait leur évolution indépendante.

La structure de référence du dépôt est `docs/development/repository-structure.md`, en particulier sa section 5. La présente ADR formalise l'arborescence frontend détaillée retenue : applications indépendantes sous `web/`, package d'icônes au sein des packages frontend partagés. Elle ne crée pas de nouvelle capacité backend et ne prétend pas que les parcours décrits sont déjà tous exposés par l'API.

L'ADR-0036 reste applicable : les interfaces web communiquent exclusivement avec l'API publique de l'API Gateway, sont servies sous la même origine et ne stockent pas de jeton d'accès dans un stockage persistant du navigateur. Les services, bases de données, bus, moteurs de recherche et stockages objets ne sont jamais accessibles directement depuis le navigateur.

## Décision

### 1. Deux applications frontend indépendantes

Le dépôt contient deux applications distinctes :

- `web/admin-ui/` : interface des administrateurs et opérateurs, gouvernance, configuration, supervision et audit selon les capacités réellement disponibles ;
- `web/user-portal/` : interface self-service des utilisateurs, demandes d'accès, lancement et suivi des sessions et activité personnelle.

Chaque application possède son propre point d'entrée, son routeur, ses providers, ses layouts, ses fonctionnalités et ses tests. Aucune application n'importe le code métier de l'autre. Les évolutions et livraisons de l'une ne doivent pas imposer une régression fonctionnelle à l'autre.

Le User Portal adopte React, TypeScript et Vite, en cohérence avec l'ADR-0036. Le choix de nouvelles dépendances runtime, d'un routeur tiers ou d'un gestionnaire d'état tiers n'est pas implicite dans cette ADR : toute dépendance supplémentaire doit être justifiée, évaluée pour la sécurité et validée séparément. Le routeur de l'Admin UI est tranché par [ADR-0137](0137-navigation-adressable-de-l-admin-ui-avec-react-router.md) (proposé le 24 novembre 2026) ; pour le User Portal, la règle tient.

### 2. Arborescence frontend normative

L'organisation cible est la suivante. Elle constitue la référence pour les incréments frontend ; les répertoires peuvent être créés progressivement à mesure que les fonctionnalités sont implémentées.

```text
web/
├── admin-ui/
│   ├── src/
│   └── ...
│
├── user-portal/
│   └── src/
│       ├── app/
│       │   ├── router/
│       │   ├── providers/
│       │   └── layouts/
│       │
│       ├── features/
│       │   ├── home/
│       │   ├── resources/
│       │   ├── access-requests/
│       │   ├── sessions/
│       │   ├── approvals/
│       │   ├── activity/
│       │   └── profile/
│       │
│       ├── components/
│       │   ├── navigation/
│       │   ├── resources/
│       │   ├── sessions/
│       │   └── feedback/
│       │
│       ├── services/
│       ├── hooks/
│       ├── stores/
│       ├── types/
│       └── test/
│
├── packages/
│   ├── icons/
│   │   ├── src/
│   │   └── ...
│   ├── ui/
│   ├── design-tokens/
│   ├── api-client/
│   ├── contracts/
│   └── utilities/
│
└── package.json
```

Le manifeste racine `web/package.json` coordonne les outils et scripts communs au frontend. Les modalités précises de gestion des workspaces, des lockfiles, de construction et de publication des packages devront préserver les installations reproductibles (`npm ci`) et seront vérifiées dans l'incrément d'outillage frontend ; cette ADR ne justifie pas une migration silencieuse des lockfiles existants.

### 3. Frontières et responsabilités des packages partagés

| Emplacement | Responsabilité | Interdictions |
|---|---|---|
| `web/packages/icons/` | Icônes de marque et icônes fonctionnelles OpenBastion, exports React/SVG et ressources associées | Pas de logique métier ni d'accès réseau |
| `web/packages/design-tokens/` | Source de vérité de la charte OpenBastion Infrastructure : palettes primitives et sémantiques, typographie, espacements, densité, rayons, bordures, élévation, focus, mouvement, points de rupture et thèmes clair/sombre | Pas de composants, de préférences utilisateur, de données métier ni de décision d'autorisation |
| `web/packages/ui/` | Bibliothèque React/TypeScript de composants visuels et interactifs partagés (API publiques typées, états, variantes, styles et tests) construits sur les tokens ; consommée par Admin UI et User Portal | Pas de connaissance des endpoints, des ressources PAM ou des règles de privilège ; pas de copie de composants propriétaires tiers |
| `web/packages/api-client/` | Transport HTTP vers l'API publique Gateway, gestion cohérente des erreurs et des identifiants de corrélation | Aucun appel direct aux microservices ; aucun stockage persistant de jeton ou de secret |
| `web/packages/contracts/` | Types et schémas frontend dérivés des contrats API publics versionnés | Pas de modèles internes copiés depuis les bases ou les domaines privés des services |
| `web/packages/utilities/` | Fonctions frontend génériques sans dépendance métier | Pas de logique d'autorisation faisant autorité |
| `web/packages/screen/` | Client du protocole d'écran de la Gateway (ADR-0162) : encodage, clavier, composant de visualisation monté sur le chemin d'attachement que l'application lui donne | Aucune route propre, aucun jeton, cookie ni stockage, aucun texte propre ; ne dépend d'aucune application |
| `web/packages/auth-ui/` | La connexion (ADR-0165) : formulaire du compte, second facteur (code, clé de sécurité), enrôlement et clé de secours, sur les routes `/auth/login` et `/auth/mfa/*` du contrat public | Aucun client HTTP propre, aucun jeton ni stockage, aucun texte propre ; aucune route hors du contrat ; ne dépend d'aucune application |

Les applications consomment les packages partagés par leurs interfaces publiques. Les packages partagés ne dépendent jamais d'une application. Les dépendances entre packages doivent rester orientées vers les couches les plus génériques ; les cycles sont interdits.

Le package `contracts` ne devient pas une seconde source de vérité : OpenAPI et les contrats publics restent la référence backend. Les types TypeScript sont générés ou synchronisés depuis ces contrats selon un processus vérifiable. Les messages gRPC internes et les modèles de persistance ne sont pas exposés au navigateur.

### 3.1 Charte graphique partagée : OpenBastion Infrastructure

Les deux applications adoptent une même identité visuelle nommée **OpenBastion Infrastructure**. Pour l'Admin UI, cette charte formalise la direction prise à l'ADR-0073 §3.1 ; la présente ADR l'étend au User Portal sans fusionner les parcours métier. La direction recherchée reprend les qualités fonctionnelles d'une console d'infrastructure moderne, notamment celles observées dans UniFi Network : navigation latérale persistante, hiérarchie de page nette, densité d'information maîtrisée, tableaux lisibles, filtres explicites, états opérationnels visibles et interactions prévisibles. Il s'agit d'une inspiration ergonomique, pas d'une reproduction : aucun logo, pictogramme, code, capture, texte propriétaire, illustration ni agencement distinctif de Ubiquiti/UniFi n'est repris.

La charte s'applique aux deux applications sans fusionner leurs responsabilités :

- l'Admin UI reste une console d'exploitation, d'administration, de gouvernance et d'audit ;
- le User Portal reste un espace de self-service centré sur les ressources, les demandes, les sessions et l'activité personnelle.

Leur navigation métier, leurs autorisations, leurs états et leurs données restent indépendants. Seuls l'identité visuelle, les tokens, les primitives réellement génériques et les règles d'accessibilité sont partagés.

Principes visuels obligatoires :

1. **Structure avant décoration** : barre latérale sombre structurée, en-tête clair compact, titre et contexte de page, contenu principal clairement délimité ; les cartes ne remplacent pas les tableaux lorsque l'utilisateur doit comparer ou parcourir des lignes.
2. **Densité lisible** : priorité aux informations utiles, colonnes alignées, nombres tabulaires, filtres visibles, pagination conforme aux contrats réels ; la compacité ne réduit ni la lisibilité ni les cibles tactiles.
3. **Surfaces sobres** : fonds neutres, séparateurs explicites, ombres rares et faibles, rayons cohérents ; pas de dégradés décoratifs, de grandes cartes uniformes ni d'animation permanente.
4. **Sémantique explicite** : succès, avertissement, danger, sélection, indisponibilité et focus sont identifiables par leur libellé ou pictogramme en plus de leur couleur.
5. **Thèmes équivalents** : clair et sombre exposent les mêmes actions, informations, niveaux de priorité et états. Le thème système est utilisé par défaut ; le choix explicite reste une préférence locale non sensible.
6. **Accessibilité et adaptation** : navigation clavier, focus visible, zoom, réduction du mouvement, mode contraste forcé et fonctionnement à partir de 320 px ; les tableaux peuvent défiler dans leur conteneur sans imposer un débordement horizontal à toute la page.

La palette normative, les rôles de tokens, les règles de typographie, d'espacement, de densité, de mouvement et le plan de migration sont définis dans [`../development/admin-ui-design-system.md`](../development/admin-ui-design-system.md). Les composants consomment exclusivement des tokens sémantiques ; les valeurs primitives ne sont jamais utilisées directement dans les composants. Les icônes restent issues de `web/packages/icons/` et héritent de `currentColor`.

La cible d'accessibilité est WCAG 2.2 AA. Les ratios documentés dans la spécification portent uniquement sur les paires de couleurs explicitement mesurées ; ils ne constituent pas une déclaration de conformité de l'application. Les états, contrôles, bordures, focus, icônes, graphiques et composants composés doivent être vérifiés sur leurs surfaces effectivement rendues, dans les deux thèmes.

### 4. Responsabilités propres au User Portal

Les domaines fonctionnels du portail sont :

- **home** : synthèse personnelle composée uniquement de données réelles et autorisées ;
- **resources** : catalogue des ressources accessibles, avec métadonnées non sensibles et actions autorisées ;
- **access-requests** : création, justification et suivi des demandes d'accès ;
- **sessions** : lancement et suivi des sessions proxifiées, durée restante, état et historique ;
- **approvals** : décisions d'approbation uniquement pour les utilisateurs disposant du rôle correspondant ;
- **activity** : activité propre à l'utilisateur, limitée aux événements que l'API lui permet de consulter ;
- **profile** : préférences non sensibles et informations d'identité exposées par les API prévues.

Les composants communs propres au portail résident dans `user-portal/src/components/`. Les composants spécifiques à une fonctionnalité restent dans son dossier `features/<domaine>/` tant qu'ils n'ont pas de réutilisation réelle. Un composant ne rejoint `packages/ui/` que s'il est indépendant du métier et utile à plusieurs applications.

### Stratégie des composants React partagés

- `@openbastion/ui` expose des composants React/TypeScript depuis `web/packages/ui/src/`, avec des contrats typés et des tests exécutés par le pipeline frontend. React est une peer dependency fournie par chaque application ; le package ne crée pas une seconde instance de React.
- **Option C** : éléments HTML natifs et React pour les primitives simples (boutons, champs, cases à cocher, badges, alertes, cartes, séparateurs, skeletons) ; Radix UI est réservé aux interactions complexes qui exigent une gestion éprouvée du focus, du clavier, des portails et de l'état ARIA (dialogues, menus, popovers, accordions complexes). Chaque primitive Radix est enveloppée par une API OpenBastion et stylée avec les tokens ; aucune API Radix ne fuit dans les contrats publics du package.
- Les composants ne contiennent ni accès réseau, ni client API, ni logique d'autorisation, ni connaissance du domaine PAM. Les applications gardent leurs libellés métier, leurs états de chargement liés aux API et leurs règles de présentation propres.
- Le CSS commun reste dans `styles.css` et les styles propres à chaque application restent dans l'application. Les thèmes clair et sombre sont pilotés exclusivement par `@openbastion/design-tokens`.
- L'implémentation est incrémentale : fondations natives, formulaires, overlays/navigation complexes, puis composants avancés et notifications. Les consommateurs valident le package au moyen de tests de contrat partagés.

### 5. Parcours et séparation des rôles

Le portail guide l'utilisateur à travers le parcours suivant :

1. authentification via le mécanisme OIDC de la plateforme ;
2. consultation des ressources autorisées par le backend ;
3. demande d'accès avec justification et informations exigées par la politique ;
4. approbation éventuelle par le workflow backend ;
5. création d'une session par le Session Broker ;
6. lancement à l'aide d'un ticket éphémère, à usage unique et limité à la session ;
7. suivi, terminaison et consultation de l'activité selon les droits.

L'interface ne décide jamais qu'un utilisateur possède un privilège. Les règles RBAC/ABAC, l'éligibilité d'une ressource, les approbations, les durées, les limites et les révocations sont évaluées côté serveur à chaque opération.

Le rôle d'approbateur ne transforme pas le portail en Admin UI : seules les décisions explicitement permises par les contrats publics sont proposées, dans un parcours séparé et audité.

### 6. Sécurité et non-divulgation

Les invariants suivants sont obligatoires :

- Toutes les requêtes passent par l'API Gateway publique, sur une origine maîtrisée et sous TLS.
- Aucun accès navigateur direct aux microservices, bases de données, NATS/Kafka, Redis, OpenSearch ou MinIO.
- Aucun mot de passe, clé privée, secret de cible ou credential privilégié n'est transmis au navigateur.
- Le navigateur ne reçoit qu'un ticket de lancement de session borné, éphémère, à usage unique et non réutilisable ; le secret de la cible reste dans le plan de contrôle/proxy selon l'ADR-0003.
- Les jetons d'accès restent en mémoire uniquement, conformément à l'ADR-0036 ; aucun jeton ou ticket n'est écrit dans `localStorage`, `sessionStorage`, IndexedDB, une URL ou un journal.
- Les cookies éventuels de session d'interface sont `Secure`, `HttpOnly`, `SameSite` et protégés contre les requêtes CSRF ; leur introduction nécessite un contrat d'authentification explicite.
- CSP stricte, rendu des données non fiables comme texte, validation côté serveur, limitation de débit et protection contre l'IDOR/XSS/CSRF/SSRF restent obligatoires.
- Chaque lecture ou mutation est autorisée côté serveur. Masquer un bouton dans React n'est jamais un contrôle d'accès.
- Les erreurs publiques sont présentées à partir de codes stables ; aucune erreur interne, donnée protégée ou existence de ressource non autorisée n'est révélée.

L'application doit distinguer les états de chargement, vide, interdit, absent, erreur métier, erreur technique, action en cours et résultat. Les actions sensibles explicitent leur cible et leurs conséquences ; les mutations non idempotentes ne sont pas rejouées automatiquement après une réponse ambiguë.

### 7. Hébergement et intégration Gateway

Le User Portal reste une application distincte au niveau du build et de l'arborescence, mais partage le modèle de déploiement de même origine défini par l'ADR-0036. Le chemin HTTP de montage, les variables de build et les changements du serveur statique Gateway doivent être définis et testés avant son exposition ; cette ADR ne prétend pas qu'une route `/portal/` existe déjà.

Les deux applications ne partagent ni serveur de développement ni runtime métier. Le déploiement doit permettre à la Gateway de servir les artefacts construits sans ouvrir une origine tierce et sans assouplir la CSP. Une application non configurée ne doit pas être servie par défaut.

### 8. Accessibilité, responsive et qualité

L'objectif est WCAG 2.2 niveau AA, sans revendiquer de conformité avant audit. Les écrans doivent être utilisables au clavier, disposer de noms accessibles, conserver un focus visible, gérer correctement les dialogues et panneaux, annoncer les erreurs et changements d'état, respecter les préférences de réduction des animations et rester fonctionnels sur petits écrans.

Les tests unitaires couvrent les états heureux, vides, refusés et en erreur, les contrôles d'accès côté interface sans leur attribuer de valeur de sécurité, l'absence de requête après annulation et les invariants de non-divulgation. Les tests API et E2E valident les contrats et les parcours avec la Gateway réelle. Les contrôles d'accessibilité automatisés complètent une vérification manuelle clavier/lecteur d'écran.

### 9. Évolution incrémentale

Les lots fonctionnels sont séparés afin de livrer une base utile sans simuler les capacités non disponibles :

1. **UP-01 — Fondations** : application, shell, navigation, tokens, thèmes, packages partagés minimaux et tests.
2. **UP-02 — Home et ressources** : synthèse limitée aux API existantes, catalogue autorisé et recherche dans les données effectivement exposées.
3. **UP-03 — Access Requests** : création, justification, suivi et timeline des décisions.
4. **UP-04 — Sessions** : lancement SSH via Broker, états, durée, terminaison et historique.
5. **UP-05 — Protocoles et transferts** : RDP/VNC/Kubernetes et transferts uniquement lorsque les proxies et contrats correspondants sont disponibles.
6. **UP-06 — Approvals, Activity et Profile** : décisions conditionnées par rôle, activité personnelle, MFA et préférences.

Aucun écran ne présente de données, compteurs, disponibilité, scores ou fonctions simulés. Une capacité backend absente reste absente de l'interface jusqu'à livraison de son contrat public.

### UP-01 — livré le 4 décembre 2026 (#372)

- **Application** : `web/user-portal/`, React, TypeScript et Vite. Elle est construite sur `@openbastion/ui`, `@openbastion/design-tokens` et `@openbastion/icons`, sans importer de code de l'Admin UI.
- **Connexion** :
  - un compte local (`POST /auth/login`), puis, quand les rôles l'exigent, le code à usage unique (`POST /auth/mfa/verify`) ;
  - une clé de sécurité exigée ou un enrôlement est annoncé avec un renvoi vers l'Admin UI, jamais contourné ;
  - l'annuaire et le fournisseur fédéré viendront à leur lot (renversable) ;
  - les textes d'erreur sont ceux du portail, jamais ceux du serveur.
- **Jeton** : en mémoire seulement (§ 6). Recharger la page déconnecte.
- **Coque** : la coque partagée, avec les seules destinations livrées (« Accueil »). Aucune donnée simulée (§ 9).
- **Thème** : système, clair ou sombre. C'est la seule préférence conservée (`localStorage`).
- **Pas de routeur** (§ 1, renversable) : une destination tenue en état. `react-router` n'est installé que comme pair de `@openbastion/ui`.
- **Hébergement** : build sous `/portal/`. La Gateway ne sert pas encore ce chemin (§ 7).
- **Dépendances** : le lockfile est un sous-ensemble strict de celui de l'Admin UI, aux mêmes versions (193 paquets). `npm install` échouait dans le résolveur de pairs d'npm ; le lockfile a été dérivé de celui de l'Admin UI, puis élagué par npm, et `npm ci` le reproduit. `make ui-test`, `make ui-build`, `make vuln` et Dependabot couvrent le portail.
- **Tests** : 9 tests Vitest. 7 mutations, 7 tuées :
  - jeton en stockage ;
  - jeton gardé à la déconnexion ;
  - mot de passe gardé ;
  - second facteur non pris en charge demandé quand même ;
  - texte du serveur relayé ;
  - défi perdu ;
  - thème non conservé.

### UP-02 — livré le 4 décembre 2026

- **Source unique** : `GET /me/accounts` (ADR-0161), lu une fois par connexion et à la demande (« Actualiser »). L'accueil et la page « Ressources » partagent cette lecture ; la recherche n'envoie rien.
- **Accueil** : l'identité affichée depuis le jeton, puis la seule synthèse qu'une API expose : le nombre de comptes utilisables et, parmi eux, ceux soumis à approbation. « Au moins » quand la liste est tronquée. Aucun autre compteur (§ 9).
- **Ressources** : nom, identifiant, protocole et approbation de chaque compte, rendus comme texte. Rien ne déclenche de demande : elle vient avec UP-03 et UP-04.
- **Recherche** : sur le nom, l'identifiant et le protocole rendus, sans casse ni espaces de bord. Elle ne porte que sur les comptes affichés, et la page le dit quand la liste est tronquée.
- **Réponse hors contrat rejetée entière** : champ inconnu, type faux, identifiant vide ou répété, plus de 500 comptes. Le portail n'affiche jamais une liste partielle.
- **Erreurs dans les mots du portail** : `401` propose de se reconnecter, `422` dit que le catalogue dépasse la borne du serveur, tout le reste dit « indisponible ». Le texte du serveur n'est jamais affiché.
- **Changement d'utilisateur** : le catalogue est lié au jeton qui l'a lu. Sous un autre jeton, ou aucun, il est « en chargement » dès le premier rendu. Une déconnexion, une nouvelle lecture ou la fermeture de la page annulent la lecture en cours, et une réponse arrivée quand même est ignorée.
- **Tests** : 31 tests Vitest, dont 22 pour UP-02. 20 mutations, 20 tuées. Deux ont d'abord survécu :
  - une recherche sensible à la casse, que seul un protocole déjà en minuscules mettait à l'épreuve ;
  - une réponse annulée qui s'affichait quand même. Le faux serveur rejetait toute requête annulée ; un test fait maintenant arriver la réponse après l'annulation.
- **Pas encore servi à cette date** : la Gateway servira `/portal/` au lot suivant.

### Service de `/portal/` par la Gateway — livré le 4 décembre 2026

- **Montage** : `/portal/`, par le gestionnaire qui sert `/ui/` (ADR-0036), sur le répertoire que désigne `USER_PORTAL_DIR`. Le chemin doit être absolu et contenir `index.html` ; sinon la Gateway refuse de démarrer.
- **Non configuré, rien n'est servi** : sans `USER_PORTAL_DIR`, `/portal/` répond `404`, que l'Admin UI soit servie ou non.
- **Même politique** : chaque réponse porte la même CSP que `/ui/` (`default-src 'none'; script-src 'self'; …; frame-ancestors 'none'`), ainsi que `nosniff`, `Referrer-Policy: no-referrer` et `X-Frame-Options: DENY`. La page est en `no-store`. Rien n'a été assoupli : le build du portail n'a ni script ni style en ligne.
- **Cloisonnement** : chaque application ne sert que son répertoire, sous son préfixe. Une requête hors de ce préfixe reçoit `404`, même si elle a été routée par erreur, et jamais la page de l'autre application. Seuls `GET` et `HEAD` sont acceptés.
- **Même origine, une conséquence assumée** : les deux applications partagent l'origine, donc le `localStorage`. Ni l'une ni l'autre n'y met de jeton (§ 6, ADR-0036). Seules les préférences de thème y sont, sous des clés distinctes.
- **Déploiement** :
  - l'image Compose construit le portail dans l'étape `ui` (son propre lockfile, `npm ci`) et le copie dans `/usr/local/share/openbastion/user-portal/` ;
  - `deploy/docker-compose` passe `USER_PORTAL_DIR` à la Gateway ;
  - la prévisualisation Base44 ne sert pas le portail : son serveur Vite est celui de l'Admin UI (renversable).
- **Tests** :
  - 4 tests unitaires de la Gateway : en-têtes et routes ; rien hors du répertoire ni du préfixe ; répertoire refusé, chemin relatif compris ; chaque application servie seulement quand elle est donnée, et à son propre montage ;
  - le parcours Compose vérifie `/portal/` sur la pile réelle ;
  - 6 mutations, 6 tuées. Celle qui retirait l'exigence d'un chemin absolu avait d'abord survécu ; un test avec un build réel sous un chemin relatif la tue maintenant.
- **Test de navigateur** (refermé le 5 décembre 2026, ADR-0162 incrément 3) : `TestScreenFlow_VNCInAHeadlessBrowser` parcourt aussi le portail servi par la Gateway sous `/portal/`, dans un Chrome sans tête, sous la même politique. Il couvre la connexion, « Mes sessions » et l'écran VNC.

### UP-04 — livré le 4 décembre 2026

- **Historique** : `GET /me/sessions` (ADR-0161), les plus récentes d'abord, filtrable par état et paginé par `next`. Chaque session donne son compte (avec son nom quand le catalogue le connaît), son protocole, son état, son échéance (le temps restant si elle est active, la date limite de décision si elle attend) et sa justification. Le contrat ne donne pas de date de début : la durée affichée est ce qui reste, rien d'autre (§ 9).
- **Page rejetée entière** : session d'un autre demandeur, état inconnu, session répétée, échéance illisible, type faux, plus de sessions que demandé. Une page suivante hors contrat masque aussi les précédentes.
- **Connexion SSH** (`POST /sessions/{id}/connect`, ADR-0011) :
  - proposée pour les seules sessions SSH actives ;
  - le portail affiche la commande `ssh -p <port> <hôte>` et le ticket à usage unique (§ 6) ;
  - le ticket n'est écrit nulle part ;
  - il disparaît à son échéance, quand on le masque, quand la session est terminée ou quand on quitte la page.
  - Une réponse qui n'est pas un ticket SSH lisible (attachement d'écran, autre protocole, adresse qui n'est pas `hôte:port`, ticket vide) n'affiche rien.
- **Terminaison** (`DELETE /sessions/{id}`, ADR-0017) :
  - après une confirmation qui nomme le compte et dit que les connexions ouvertes seront coupées ;
  - `503` : le portail dit que la session reste ouverte et ne la montre pas terminée ;
  - `409` : la liste est relue.
- **Une requête par clic** : un verrou posé avant le premier `await`, et aucune mutation rejouée d'elle-même après une réponse ambiguë (§ 6). Les refus sont dits dans les mots du portail, `Retry-After` compris pour `429`.
- **Écran** (RDP, VNC) : pas de bouton de connexion ; il vient avec UP-05 (livré le 5 décembre 2026, plus bas). Les créations de session viennent avec UP-03 (renversable).
- **Tests** : 66 tests Vitest, dont 35 pour UP-04. 24 mutations, 24 tuées. Cinq avaient d'abord survécu, faute de cas qui les distinguent :
  - un protocole autre que SSH ;
  - une adresse lâche ;
  - un ticket vide ;
  - deux clics dans le même tick ;
  - une erreur `500` dont le texte serait relayé.

### UP-03 — livré le 4 décembre 2026

- **Demande** (`POST /sessions`) :
  - sur un compte du catalogue (`GET /me/accounts`) seulement ;
  - le protocole envoyé est celui du compte ;
  - la justification fait au moins 10 caractères, une fois les espaces retirés ;
  - la durée est un entier de 1 à 480 minutes ;
  - la référence d'approbation n'est demandée, et envoyée, que si le compte l'exige.
  - Le formulaire aide, et ne décide rien : politique, approbateur N+1, format de la référence et bornes sont ceux du Broker (ADR-0067, ADR-0138).
- **Réponse** : accordée (avec son échéance), en attente de décision (avec sa date limite), ou refusée d'emblée. Chaque refus est dit dans les mots du portail. `429` distingue le débit (`Retry-After`) du plafond de demandes en attente.
- **Une requête par clic, jamais rejouée** (§ 6). Quand la réponse ne permet pas de savoir si la demande est enregistrée, le portail le dit et relit la liste au lieu de renvoyer. C'est le cas d'une absence de réponse, d'une erreur `5xx` autre que `503`, ou d'un `2xx` qui n'est pas une session de l'appelant sur ce compte. `503` dit « non acceptée », comme le contrat le garantit.
- **Suivi** : « Mes demandes » (`GET /me/sessions`), en attente, refusées ou toutes. Les étapes de chaque demande sont tirées de ce que l'API rend : demande enregistrée (sans date, le contrat n'en donne pas), dérogation d'urgence s'il y a lieu, décision avec `decidedAt`, attente jusqu'à l'échéance, puis active, échue ou terminée. Un refus sans `decidedAt` est dit « refusé à la création ». Aucune date n'est inventée (§ 9).
- **Hors du portail** (renversable) : la dérogation d'urgence (« break-glass »), et la saisie d'un identifiant hors catalogue. Ces deux cas restent dans l'Admin UI.
- **Contrat de lecture** : `ticket` (128 caractères au plus) et `decidedAt` (date lisible) sont vérifiés sur chaque page de `GET /me/sessions`.
- **Tests** : 97 tests Vitest, dont 31 pour UP-03. 27 mutations, 27 tuées. Trois avaient d'abord survécu, faute de cas : une référence trop longue, une date de décision illisible, le formulaire masqué quand le catalogue est tronqué.

### UP-06, approbations — livré le 4 décembre 2026

- **Liste** : `GET /sessions?status=pending_approval` (ADR-0012, ADR-0138), une page de 100 au plus. Pour chaque demande : son compte, son demandeur, son protocole, sa justification, sa référence, son échéance de décision et son type (ordinaire ou urgence). « Tronquée » est dit quand le Broker a coupé à 100.
- **Ouverte à tous** (§ 5) : qui peut décider, c'est le serveur qui le dit, par une liste vide, jamais par un rôle lu dans le jeton. La rubrique ne transforme pas le portail en Admin UI : seules approuver et rejeter sont proposées.
- **Page rejetée entière** : demande qui n'est pas en attente, demande de l'appelant lui-même (le Broker ne la sert jamais, le portail la refuse aussi), demandeur vide, doublon, plus de 100 lignes, `truncated` qui n'est pas un booléen.
- **Décision** (`POST /sessions/{id}/approve` ou `/reject`, sans corps) :
  - après une confirmation qui nomme le compte et dit ce qui suit : la session devient active tout de suite, ou la demande est refusée définitivement ;
  - une requête par clic, jamais rejouée.
- **Réponse vérifiée** : elle doit porter la même demande, dans l'état attendu (`active` ou `denied`). Sinon, et pour une absence de réponse ou une erreur `5xx` autre que `503`, le portail dit qu'il ne sait pas si la décision a été prise et relit la liste. `409` et `404` relisent aussi la liste ; `403`, `429` et `503` la laissent, la demande restant à décider.
- **Tests** :
  - 125 tests Vitest, dont 28 pour les approbations ; 23 mutations, 23 tuées ;
  - le délai des requêtes asynchrones des tests passe à 5 s, celui d'un test à 20 s : un échec intermittent est apparu sur une machine chargée, sans pouvoir être reproduit sur demande.

### UP-05, écran — livré le 5 décembre 2026 (ADR-0162, incrément 2)

- **« Ouvrir l'écran »** pour une session RDP ou VNC active de « Mes sessions ». Une session dont le protocole n'est ni SSH ni un écran n'a pas de bouton de connexion.
- **Une requête par clic** : `POST /sessions/{id}/connect`, sans corps (le profil d'écran du compte s'applique, ADR-0132). C'est le seul appel du portail fait avec `credentials: "same-origin"`, pour que le navigateur garde le cookie `HttpOnly` d'attachement ; tous les autres restent en `omit`. La page ne lit jamais ce cookie.
- **Réponse vérifiée** (`ScreenAttach`) : exactement `protocol`, `attach`, `expiresAt` ; le protocole de la session ; le chemin `/sessions/{id}/screen` de cette session, identifiant décodé une fois. Sinon, rien ne s'ouvre et le portail le dit.
- **L'écran** est `ScreenView` de `@openbastion/screen`, dans les mots du portail (`text.screen`), avec son propre sens des codes de fin : une cause côté compte renvoie à l'administrateur du compte, et un code inconnu n'est jamais affiché tel quel.
- **Rien ne se rouvre de soi-même** : « Rouvrir l'écran » est un nouveau clic et un nouveau `connect`. Terminer la session ferme son écran ; ouvrir un écran retire un ticket SSH affiché.
- **Pas de collage de secret** (ADR-0133), même si le proxy offre sa clé : il exige une clé de sécurité, que le portail ne prend pas en charge.
- **Tests** : 139 tests Vitest, dont 14 pour l'écran ; 16 mutations, 16 tuées. Deux avaient d'abord survécu (un protocole ni SSH ni écran ; un ticket SSH laissé affiché) ; deux autres étaient équivalentes et ont été retirées, dont la clé React du composant, que la fermeture préalable rendait inutile.
- **Navigateur réel** (ADR-0162, incrément 3) : le portail, servi par la Gateway, ouvre l'écran VNC sur les services réels. Le test vérifie la première image, une touche reçue par la cible, et la fin dite dans les mots du portail. Il vérifie aussi que la page ne garde ni cookie lisible, ni jeton, ni rattachement. Contre-épreuve : un portail qui envoie son `connect` en `omit` ne reçoit pas le cookie, la Gateway refuse le socket, et le test échoue.
- **Limite** : quand l'écran prend fin, la liste n'est pas relue d'elle-même ; elle montre la session « Active » jusqu'à « Actualiser ». « Ouvrir l'écran » sur une session déjà terminée reçoit `409`, et le portail le dit.

### UP-05, transferts — livré le 6 décembre 2026 (ADR-0170, incrément 2)

- Le panneau du ticket SSH donne les commandes `sftp`, `scp` (dans les deux sens) et `rsync`, sur l'hôte et le port du ticket. Il dit qu'un ticket ne sert qu'une connexion, et ce qui est gardé d'un transfert, avant le premier.
- Aucun nouveau chemin de données : ni la Gateway ni le navigateur ne portent un fichier. Le client SFTP, scp ou rsync de l'utilisateur passe par le proxy SSH (ADR-0038, ADR-0082).
- Sous un écran RDP ou VNC, une ligne dit qu'il n'y a pas de transfert par un écran.

## Conséquences

- (+) Les parcours d'administration et de self-service sont isolés, tout en partageant un socle frontend contrôlé.
- (+) L'arborescence devient explicite et stable ; chaque dossier a une responsabilité identifiée.
- (+) Les contrats publics restent la seule source de vérité des données consommées par les applications.
- (+) Le portail ne devient pas un chemin alternatif d'accès aux secrets ou aux services internes.
- (+) Les packages partagés peuvent évoluer indépendamment des domaines métier, sans dépendance circulaire entre applications.
- (+) La livraison progressive permet de ne proposer que les capacités réellement disponibles et autorisées.
- (−) La maintenance d'un socle partagé demande des règles de versionnement, de compatibilité et des tests de consommation par les deux applications.
- (−) La séparation des builds implique de traiter explicitement la configuration Gateway, les chemins de base et les artefacts statiques.
- (−) Les parcours complets dépendent de contrats API qui ne sont pas tous disponibles aujourd'hui.
- (−) La gestion des workspaces et lockfiles n'est pas résolue par cette ADR et doit être traitée sans casser la reproductibilité de l'ADR-0036.
- (−) WCAG 2.2 AA est une cible de conception ; un audit manuel reste nécessaire.

## Alternatives envisagées

- **Ajouter le portail comme section de `admin-ui`** : écarté, car les publics, permissions, navigation et cycles d'évolution sont différents.
- **Dupliquer tous les composants, tokens, icônes et clients API** : écarté, car cela créerait des divergences et des correctifs de sécurité à appliquer plusieurs fois.
- **Créer un package métier commun aux deux applications** : écarté ; seules les primitives UI, tokens, icônes, utilitaires et contrats publics sont partagés. Les fonctionnalités restent dans leur application.
- **Faire communiquer directement le portail avec les services backend** : refusé, car cela contournerait Gateway, l'autorisation, l'audit et les frontières de confiance.
- **Exposer les secrets ou identifiants de cible au navigateur pour simplifier la connexion** : refusé, en contradiction avec l'ADR-0003 et le principe PAM.
- **Créer immédiatement une application frontend universelle unique** : écarté au profit de deux applications indépendantes, avec packages partagés explicites.

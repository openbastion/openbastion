# OpenBastion — Direction artistique, architecture prototype et UX flows

> Proposition de conception pour les deux prototypes isolés dans `web/ui-prototype/apps/`. Ce document est une spécification de prototype, pas un ADR ni une modification des applications de production.

## 1. Trois directions graphiques

### A. Enterprise Minimal

- **Palette** : surfaces claires neutres, graphite/slate, bleu produit pour les actions, couleurs sémantiques sobres ; dark mode graphite et bleu nuit.
- **Typographie** : Inter ou police système pour l'UI, monospace réservé aux IDs, hôtes, commandes et valeurs techniques.
- **Navigation** : sidebar claire et compacte, topbar contextuelle, breadcrumbs, sections clairement nommées.
- **Composants** : tables denses, filtres explicites, cards fonctionnelles, panneaux latéraux, formulaires en étapes courtes.
- **Densité** : moyenne/haute pour l'Admin UI, moyenne/faible pour le Portal.
- **Avantages** : confiance, lisibilité, faible fatigue, excellente densité d'information.
- **Inconvénients** : risque d'être trop classique et de manquer de personnalité.

### B. Modern Cybersecurity

- **Palette** : graphite et bleu nuit, cyan/teal lumineux, accent ambre pour les actions à risque ; dark mode dominant.
- **Typographie** : sans-serif moderne et monospace plus visible.
- **Navigation** : rail sombre, contexte de sécurité visible, états de posture et activité live.
- **Composants** : cartes de risque, timelines, graphes de relations, états de session, indicateurs de santé.
- **Densité** : moyenne ; hiérarchie basée sur le risque et l'urgence.
- **Avantages** : identité cyber marquée, sensation de contrôle, visualisation de la posture.
- **Inconvénients** : peut devenir un « hacker dashboard » ; trop de cyan, de glow ou de rouge nuit à la hiérarchie et au contraste.

### C. Premium Developer Platform

- **Palette** : graphite/ardoise, surfaces froides, indigo ou bleu profond, accent cyan utilisé avec parcimonie ; light mode neutre et dark mode soigné.
- **Typographie** : Inter/équivalent pour la navigation, IBM Plex Mono pour les informations techniques et les workspaces.
- **Navigation** : command palette, raccourcis clavier, recherche globale, onglets de travail, panneaux redimensionnables.
- **Composants** : data grids, terminal intégré, split panes, détails contextuels, timeline d'événements, inspecteurs latéraux.
- **Densité** : élevée dans l'Admin UI et le workspace ; progressive dans le Portal.
- **Avantages** : productivité, efficacité opérateur, très bon modèle mental pour DevOps/SRE/DBA.
- **Inconvénients** : peut être intimidant pour les utilisateurs non techniques ; nécessite une excellente hiérarchie.

## 2. Direction recommandée — OpenBastion « Calm Control »

**Choix : hybride A + C, avec les signaux de sécurité de B.**

Le produit doit être perçu comme un outil de contrôle fiable, pas comme un tableau de bord cyber spectaculaire.

- Base Enterprise Minimal pour toutes les pages de gouvernance.
- Interaction Premium Developer Platform dans les sessions, l'inventaire et l'investigation.
- Codes de risque Cybersecurity uniquement pour les signaux qui justifient une action.
- Light mode par défaut pour les interfaces d'administration et d'accès quotidien ; dark mode excellent et complet pour les sessions, terminaux et préférences.
- Pas de sidebar navy arbitraire : la navigation utilise les tokens de surface et de bordure ; les accents sont réservés aux sélections et actions.
- Couleurs sémantiques : succès, avertissement, danger et information ; ne jamais exprimer un état par la couleur seule.
- Marque : symbole géométrique de bastion/enceinte et de bouclier, simple à lire à 16 px, sans cadenas générique ni effet lumineux.

### Foundations initiales

| Fondation | Proposition |
|---|---|
| Typography | Inter/équivalent UI ; IBM Plex Mono pour code, IDs, hostnames et métriques |
| Spacing | échelle 4/8 px ; grands espacements réservés aux transitions de page |
| Radius | 6 px contrôle, 10 px carte, 14 px overlay ; éviter les surfaces excessivement arrondies |
| Elevation | bordures d'abord ; ombres discrètes pour popovers, menus et dialogs |
| Grid | Admin 12 colonnes avec largeur de lecture contrôlée ; Portal 12 colonnes fluides |
| Density | comfortable / compact dans l'Admin ; comfortable dans le Portal |
| Motion | 120–180 ms pour feedback ; pas d'animation fonctionnelle obligatoire ; reduced motion |
| Breakpoints | 360 / 520 / 760 / 1024 / 1280 / 1440 px, adaptés aux contenus |
| Light/Dark | tokens sémantiques, pas de couleurs hardcodées dans les pages |
| Focus | anneau visible, contraste WCAG, ordre de focus prévisible |

## 3. Architecture proposée dans le périmètre prototype

### 3.1 Principe

Deux applications distinctes, deux modèles de navigation, deux personas et deux densités. Un seul Design System OpenBastion. Les apps restent des prototypes de présentation et de parcours ; elles ne deviennent pas des applications de production concurrentes.

```text
web/ui-prototype/
  package.json                 # scripts racine / workspaces
  package-lock.json
  apps/
    admin-ui/
      index.html
      vite.config.ts
      src/
        app/                    # bootstrap, router, shell, navigation
        pages/                  # dashboard, infrastructure, IAM, governance, sessions, audit, ops
        features/               # flows métier composables
        demo/                   # état de démonstration, persona, scénarios
    user-portal/
      index.html
      vite.config.ts
      src/
        app/                    # bootstrap, router, portal shell
        pages/                  # home, catalogue, sessions, requests, profile
        workspaces/             # terminal, desktop, database, web
        features/               # favorites, connection, requests, notifications
        demo/
  packages/
    ui/                         # wrappers et composants propres au prototype
    design-tokens/              # tokens sémantiques, themes, density
    icons/                      # façade Lucide React et alias sémantiques
    api-client/                 # ports/adapters ; mock-only par défaut
    auth/                       # identité de démonstration, contexte de capacités
    types/                      # modèles UI et contrats de démonstration
    fixtures/                   # datasets, scénarios, états alternatifs
    utils/                      # formatage, dates, filtres, accessibilité
  research/
    screenshots/
    01-audit-existant.md
    02-benchmark-concurrentiel.md
    03-design-system-architecture-flows.md
```

Le `src/` historique reste une archive de référence tant que les nouveaux prototypes ne couvrent pas les parcours retenus. Les captures historiques restent inchangées.

### 3.2 Responsabilités

| Élément | Responsabilité | À ne pas faire |
|---|---|---|
| `apps/admin-ui` | Gouvernance, configuration, identité, politiques, supervision, audit, opérations | Afficher un catalogue personnel ou les préférences utilisateur comme navigation principale |
| `apps/user-portal` | Trouver une ressource, demander un accès, démarrer/reprendre une session, profil | Exposer l'administration des politiques, des connecteurs ou des tenants |
| `packages/ui` | Composition de composants et patterns partagés | Dupliquer les primitives déjà dans `@openbastion/ui` |
| `packages/design-tokens` | Tokens sémantiques et thèmes | Définir des couleurs locales dans les pages |
| `packages/icons` | Façade Lucide React et alias sémantiques pour les deux applications | Multiplier les jeux d'icônes ou styles de trait |
| `packages/api-client` | Contrats d'accès aux données, adaptateurs mock et états de réponse | Simuler un succès serveur ou stocker des secrets dans le navigateur |
| `packages/auth` | Persona de démonstration, capabilities UI, états de connexion | Se substituer à Keycloak, Gateway ou au backend d'autorisation |
| `packages/types` | View models et contrats typés | Inventer des capacités backend non disponibles |
| `packages/fixtures` | Données cohérentes et scénarios alternatifs | Être confondu avec des données de production |

### 3.3 Choix technologiques

| Technologie proposée | État dans le dépôt | Décision prototype |
|---|---|---|
| React / TypeScript / Vite | Déjà utilisés partout | Conserver les versions compatibles avec le dépôt |
| Tailwind CSS 4 | Déjà utilisé par Admin UI et User Portal | Conserver ; tokens sémantiques partagés |
| Radix UI | Déjà utilisé et encapsulé dans `@openbastion/ui` | Réutiliser les composants communs ; ne pas réimplémenter dialogs/menus |
| TanStack Table | Non identifié dans les manifests inspectés | Différer ; tables HTML sémantiques et responsive dans le premier prototype ; adopter TanStack Table quand tri multi-colonnes, colonnes configurables, virtualisation et sélection groupée seront implémentés |
| TanStack Query | Non identifié dans les manifests inspectés | Ne pas ajouter tant que le prototype reste mock-only ; évaluer lors d'une vraie couche serveur avec cache/refetch |
| React Hook Form + Zod | Non identifiés dans les manifests inspectés | Formulaires simples avec primitives partagées ; ajouter si formulaires dynamiques/schema-driven deviennent nombreux |
| Lucide React | Ajouté au prototype (`lucide-react` 1.96.0) ; les packages production `@openbastion/icons` restent source-only dans ce checkout | Utiliser une seule famille d'icônes Lucide avec alias sémantiques communs Admin/Portal ; réévaluer l'alignement avec les icônes de marque en intégration |
| Apache ECharts | Non identifié ; `@openbastion/ui` exporte `Chart` | Le dashboard initial utilise des barres CSS interactives ; réutiliser `Chart` ou ECharts lorsque les séries temporelles, zoom et drill-down avancés le justifieront |
| xterm.js | Présent dans le User Portal de production ; pas encore intégré au nouveau prototype | Le terminal reste un mock interactif ; réutiliser xterm.js lors de l'intégration réelle du Session Broker |
| Storybook | Non identifié | Démarrer avec une page Design System / component gallery dans le prototype ; Storybook ensuite si le catalogue de composants le justifie |
| Playwright | Ajouté au prototype en plus de la suite production | Tests E2E Admin/Portal, captures et audits Axe partagés dans `tests/e2e/` |
| React Router | Déjà utilisé par les deux apps de production | Conserver la navigation URL et les deep links |
| i18n | Admin : i18next ; Portal : couche `text` maison | Converger sur une approche cohérente sans régression FR/EN ; ne pas mélanger des chaînes non traduites |

### 3.4 Routing et navigation

- Admin UI : une seule déclaration de destinations et de sous-vues, source de vérité pour sidebar, breadcrumbs, command palette, raccourcis et routes.
- User Portal : navigation réduite et orientée tâche ; pages de détail accessibles par URL partageable ; workspace de session conservé au-dessus des pages.
- Routes unknown → 404 ; accès interdit → 403 explicite ; erreur technique → état récupérable avec correlation ID si disponible.
- Filtres, recherche et pagination significatifs dans `searchParams`, pas seulement dans l'état local.

### 3.5 Authentification, autorisation et données

- Les prototypes utilisent un mode démo local explicite ; aucune donnée de démo ne se présente comme donnée réelle.
- L'authentification de production reste OIDC/Keycloak via les applications existantes.
- Les tokens ne sont pas stockés dans `localStorage` ou `sessionStorage`.
- Les capabilities contrôlent l'affichage et l'expérience seulement ; le backend valide chaque lecture et mutation.
- Les erreurs 401/403/404/409/429/5xx ont des messages et actions de récupération spécifiques.
- Une action mutation à résultat ambigu ne doit pas être rejouée automatiquement.
- Les secrets ne sont jamais affichés en clair ; le prototype utilise des valeurs fictives masquées.
- Les fonctions de clipboard, upload/download, impression, takeover et shadowing sont montrées comme simulées ou indisponibles, sauf preuve backend réelle.

### 3.6 State management

- État d'interface local dans les composants ou reducers de feature.
- État partagé limité au shell (thème, densité, notifications, workspace ouvert, identité de démo).
- Données serveur : adapter/API typed, sans cache sophistiqué dans la première passe ; TanStack Query peut être introduit si les cas de cache, polling et invalidation le justifient.
- Les filtres persistants vivent dans l'URL ; les préférences non sensibles dans le stockage local ; aucun token/secret dans le stockage navigateur.

### 3.7 Sécurité frontend

- React escaping par défaut ; pas de `dangerouslySetInnerHTML` avec données non fiables.
- CSP stricte à définir dans l'application de production ; aucune dépendance au prototype pour l'appliquer.
- Validation URL et schémas de retour API ; protection SSRF côté backend uniquement.
- CSRF traité par le mode de session/cookie de production et les protections Gateway ; UI ne prétend pas s'en protéger seule.
- Clipboard et transferts contrôlés par les politiques serveur, avec avertissements et historique.
- Isolation par session et par tenant ; aucun identifiant deviné ne doit révéler l'existence d'une ressource.
- Journalisation UI des actions sensibles sans contenu secret.

## 4. Architecture fonctionnelle des deux applications

### 4.1 Admin UI — navigation cible

1. **Overview** : santé globale, sessions actives, demandes à traiter, alertes critiques, connecteurs/gateways, tendances et drill-down.
2. **Infrastructure** : Assets, Asset Groups, Gateways, Connectors, Networks, Environments, Tags, Protocols, Discovery.
3. **Identity & Access** : Users, Groups, Roles, Permissions, Identity Providers, Authentication Policies, MFA, Access Policies, Service Accounts.
4. **Access Governance** : Requests, Approvals, Workflows, Temporary Access, JIT, Access Reviews, Emergency Access, Policy Simulator.
5. **Sessions** : Active, History, Monitoring, Recordings, Replay, Policies, Alerts, Command Reviews.
6. **Security & Audit** : Audit Explorer, Authentication Events, Access Events, Command History, Security Alerts, Compliance, SIEM.
7. **Platform Operations** : System Health, Connector/Gateway Health, Integrations, API Tokens, Webhooks, Notifications, Diagnostics, Settings.

L'Admin UI privilégie la densité, les tableaux, les vues sauvegardées, les détails latéraux, la corrélation et la traçabilité.

### 4.2 User Portal — navigation cible

1. **Home** : recherche, favoris, récents, demandes en attente, notifications et raccourcis.
2. **Resources** : catalogue en grille/liste, filtres, tags, protocoles, environnement, disponibilité.
3. **Connection** : protocole, méthode, justification, MFA/approval si requis, état de connexion.
4. **Workspace** : onglets multi-sessions, SSH, RDP/VNC, DB, web ; reconnecter, redimensionner, terminer ; actions clipboard/transferts selon politique.
5. **Requests** : créer, suivre, consulter historique, expiration et approbateurs.
6. **My Workspace** : sessions, favoris, activité, notifications, profil, sécurité et préférences.

Le portail privilégie une recherche visible, des cartes de ressources lisibles et un accès rapide ; il ne montre pas les paramètres d'administration.

## 5. UX flows — Admin (10 parcours)

| # | Persona / objectif | Prérequis | Étapes et écrans | États / erreurs | Permissions | Résultat attendu |
|---:|---|---|---|---|---|---|
| A1 Ajouter une ressource | Admin infrastructure ; onboarder une cible | Rôle infrastructure, gateway disponible | Infrastructure → Assets → Add → type/protocole → endpoint → credential mode → policy → review | Draft, validation, duplicate, gateway unavailable, forbidden, save confirmed | `assets.create`, `gateways.read`, `vault.*` selon mode | Ressource créée uniquement après réponse API ; détails et audit accessibles |
| A2 Configurer un connecteur | Admin plateforme ; relier AD/LDAP/Entra | Connectivité et secret de service provisionné | Operations → Connectors → Add → provider → endpoints/TLS → credentials masked → test → enable | Test success/failure, TLS error, timeout, invalid credentials, disabled | `connectors.manage`, `secrets.write` | Connecteur actif et état de santé observable ; secret jamais réaffiché |
| A3 Ajouter un utilisateur | Admin IAM ; provisionner un utilisateur | Source d'identité ou création locale permise | Identity → Users → Invite/Create → identité → groupes/tenant → rôles → review | Pending invite, duplicate, source sync error, forbidden | `users.create`, `groups.read`, `roles.assign` | Utilisateur créé/invité, rôle effectif visible, action auditée |
| A4 Configurer un IdP | Admin IAM ; activer SSO | Métadonnées/certificats IdP disponibles | Identity → Providers → Add → OIDC/SAML → metadata/claims → mapping groupes → test login → enable | Invalid metadata, cert expiry, claim mismatch, callback failure | `identityProviders.manage` | Test de fédération confirmé ; aucun secret dans les logs UI |
| A5 Créer une politique | Admin sécurité ; appliquer least privilege | Assets, identities et actions existants | Access → Policies → Create → subject → resource scope → actions → conditions → precedence → simulate → publish | Conflict, invalid condition, shadowed rule, no-match, forbidden | `policies.create`, `policies.publish` | Politique versionnée, simulation explicative et audit |
| A6 Accorder un accès temporaire | Admin / owner ; grant limité | Demande/justification et politique | Governance → Request → inspect → approve → duration/scope → MFA step-up → confirm | Pending, approved, rejected, expired, revoked, conflict | `access.grant`, `sessions.approve` | Grant à durée bornée, expiration et révocation traçables |
| A7 Examiner une demande | Approver ; prendre une décision | Demande affectée à l'approbateur | Governance → Inbox → detail → requester/resource/risk/ticket → policy explanation → approve/reject | Missing justification, ticket invalid, already decided, unavailable | `requests.review` | Décision attribuée, raison et horodatage persistés |
| A8 Surveiller une session | Opérateur sécurité ; observer ou terminer | Session active et capability de supervision | Sessions → Active → inspect → telemetry/events → observe → terminate si autorisé | Connecting, live, stale, recording unavailable, termination conflict | `sessions.read`, `sessions.observe`, `sessions.terminate` | Session contrôlée ; aucune prise de contrôle sans consentement et preuve |
| A9 Rechercher un audit | Auditeur ; établir une preuve | Accès audit et période connue | Audit → Explorer → filters/correlation → event detail → related session → export | Empty, partial data, retention expired, export failed | `audit.read`, `audit.export` | Résultats corrélés et export signé/traçable si backend le confirme |
| A10 Diagnostiquer une connexion échouée | SRE / opérateur ; trouver le point de rupture | Session ou correlation ID | Operations → Diagnostics → search → auth/policy/gateway/proxy/target timeline → recommended action | Auth denied, policy denied, connector down, proxy timeout, target unreachable, unknown | `diagnostics.read`, actions spécifiques pour retry | Cause localisée sans exposer credential ; action corrective et preuve d'audit |

## 6. UX flows — User Portal (10 parcours)

| # | Persona / objectif | Prérequis | Étapes et écrans | États / erreurs | Permissions | Résultat attendu |
|---:|---|---|---|---|---|---|
| U1 Se connecter | Employé / prestataire ; ouvrir son espace | Compte/IdP valide | Login → identifier provider → OIDC → MFA/passkey si requis → home | Loading, MFA required, expired, locked, provider unavailable | AuthN et policy backend | Session authentifiée ; retour à l'URL demandée |
| U2 Rechercher une ressource | Opérateur ; retrouver une cible | Accès au catalogue | Home search → résultats → filtres protocole/env/tag → détail | Empty, unavailable, access denied, stale | `resources.list` côté serveur | Ressources réellement accessibles seulement ; pas de fuite d'existence |
| U3 Ajouter un favori | Utilisateur ; épingler une ressource | Ressource visible | Catalogue → étoile → Favorites | Added/removed, offline, conflict | Préférence utilisateur ou endpoint favori | Favori persistant et accessible depuis Home |
| U4 Démarrer SSH | Développeur/ops ; ouvrir un terminal | Grant valide, SSH autorisé | Resource detail → Connect → justification/ticket → approval/MFA si nécessaire → workspace terminal | Pending approval, connecting, live, denied, expired, proxy unavailable | `sessions.create/connect` et policy backend | Terminal attaché via ticket à usage unique ; aucun mot de passe exposé |
| U5 Démarrer RDP | Support/ops ; ouvrir un bureau | Grant valide, RDP autorisé | Resource detail → Connect → method → MFA/approval → workspace desktop | Connecting, NLA/target failure, reconnect, session expired | `sessions.create/connect`, policy et redirections | Screen attaché au proxy ; clipboard/transfert selon policy |
| U6 Gérer plusieurs sessions | Opérateur ; passer d'une session à l'autre | Plusieurs sessions autorisées | Workspace → tabs → switch → split/resize → reconnect/close/terminate | Max tabs, background recording, disconnected, session ended | Chaque session autorisée indépendamment | Sessions isolées et attribuées au bon utilisateur ; fin explicite |
| U7 Demander un accès | Utilisateur ; demander une ressource temporaire | Ressource connue mais grant manquant | Catalog → Request access → justification/ticket/durée → submit | Validation, pending, rejected, expired, duplicate | `requests.create` | Demande traçable avec durée et justification |
| U8 Consulter une demande | Utilisateur ; suivre une demande | Demande existante | Requests → detail → timeline/approver/reason/expiry | Pending, approved, rejected, cancelled, expired | `requests.read:self` | Statut et prochaines étapes compréhensibles |
| U9 Reprendre une session | Utilisateur ; reprendre une session existante | Session encore active et réattachable | Home/Recent → session → Resume → verify grant/attach | Reattachable, expired, revoked, already attached, unavailable | `sessions.resume` | Nouvelle attache validée côté serveur ; aucune réutilisation aveugle d'un ancien ticket |
| U10 Consulter son activité | Utilisateur ; vérifier ses actions | Authentification valide | Profile/Activity → filtres → détail d'événement | Empty, partial retention, unavailable | `activity.read:self` | Historique personnel lisible sans exposer les actions d'autres utilisateurs |

## 7. Critères d'acceptation transverses

- Une action critique affiche prérequis, portée, durée et conséquence avant confirmation.
- Les erreurs distinguent refus de politique, authentification expirée, conflit, limitation, indisponibilité du proxy et erreur cible.
- Un état `pending` n'est jamais présenté comme `success`.
- Les dashboards et listes affichent la date de fraîcheur des données et la provenance (démo/API).
- Les tables ont tri, filtre, pagination, empty state et navigation clavier ; sur mobile, elles deviennent des cartes structurées, pas des tables écrasées.
- Les overlays gèrent focus initial, focus trap, Escape, restitution du focus et description accessible.
- WCAG 2.2 AA : contraste, focus non masqué, taille des cibles, erreurs associées aux champs, labels, annonces d'état, zoom 200 %, reduced motion.
- Toutes les routes ont loading, empty, error, forbidden et stale/offline lorsque pertinent.
- Les captures Playwright couvrent desktop 1440, laptop 1280, tablet 768, mobile 390 et petit mobile 320.



### Note de routage du prototype

Le UI Lab est servi comme multi-page Vite sous `/prototype/`. Les deux applications utilisent `HashRouter` afin de conserver des deep links fiables sous le préfixe de preview, sans réécriture serveur ni risque que les routes Admin/Portal retombent sur la page hub. Les applications de production gardent leurs `BrowserRouter` et leurs `basename` dédiés.

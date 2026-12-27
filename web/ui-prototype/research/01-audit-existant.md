# OpenBastion — Audit de l'existant UI/UX

> Audit statique et exploratoire réalisé le 27 décembre 2026 dans InstaBox. Périmètre de modification : `web/ui-prototype/` uniquement. Les applications de production ont été inspectées en lecture seule.

## 1. Méthode et niveau de preuve

- **CODE_ONLY** : capacité ou écran repéré dans le code, sans preuve de fonctionnement de bout en bout.
- **DOCUMENTED** : comportement décrit dans la documentation du dépôt ou les contrats.
- **VERIFIED** : route chargée ou comportement effectivement observé pendant cette campagne.
- **PARTIAL** : une partie du parcours existe, mais il manque une intégration, une étape ou une preuve.
- **UNKNOWN** : le périmètre examiné ne permet pas de conclure.

Les 22 routes du prototype historique ont été ouvertes avec Chromium et capturées en 1440 × 1000. Les deux applications de production ont été ouvertes sur leur écran d'authentification. Aucun compte de production n'a été utilisé pour cette campagne. Casvisor a été démarré localement pour examiner son point d'entrée Web ; seule la page de connexion a été observée, pas ses fonctions authentifiées.

Captures : `research/screenshots/current/` (22 routes), `research/screenshots/production/` (Admin UI, User Portal, Casvisor login).

## 2. Architecture du prototype historique

| Axe | Constat | Preuve |
|---|---|---|
| Framework | React 19.3.1 | `package.json`, `src/main.tsx` |
| Langage | TypeScript 7.0.2 | `tsconfig.json`, `.tsx` |
| Build/dev | Vite 8.4.0, scripts `dev`, `build` | `vite.config.ts`, `package.json` |
| UI | Primitives locales ; aucune bibliothèque UI tierce | `src/design/ui.tsx` |
| Icônes | SVG React dessinés dans le dépôt | `src/design/icons.tsx` |
| Styles | CSS classique et variables CSS, sans Tailwind | `src/styles.css`, `src/design/*.css` |
| Thèmes | Clair/sombre, persistés en `localStorage` | `src/App.tsx`, `src/design/tokens.css` |
| Densité | Comfortable/compact, persistée localement | `src/App.tsx` |
| État | Hooks React (`useState`, `useEffect`, `useRef`, `useCallback`) ; pas de store externe | `src/App.tsx`, `src/screens/` |
| Routing | Routeur maison basé sur `location.hash`, pas React Router | `src/routes.ts`, `src/App.tsx` |
| Formulaires | Éléments HTML contrôlés et validations locales | `src/screens/` |
| Tables | Tables HTML et composants locaux | `src/screens/`, `src/design/ui.tsx` |
| Graphiques | SVG/CSS et données locales ; pas de moteur de charts externe | `src/fixtures/governance.ts`, `OverviewScreen.tsx` |
| Permissions | Rôles et autorisations illustrés par simulateurs ; pas de garde d'accès applicative | `TenantModelScreen.tsx`, `TenantIsolationScreen.tsx` |
| i18n | Textes essentiellement codés en français ; pas de framework i18n | `src/` |
| Responsive | CSS responsive et tiroir mobile | `src/design/*.css`, `App.tsx` |
| Erreurs | États simulés sur certains écrans ; client API réel limité à l'inspection | `src/api/live.ts`, `LiveInspectionPanel.tsx` |
| Notifications | Callouts, alertes et feedback local ; pas de système global de toasts | `src/design/ui.tsx` |
| Composants | `Button`, `Badge`, `Callout`, `Input`, `Select`, `Textarea`, `Switch`, `Surface`, `TabList`, `Progress`, `Modal` | `src/design/ui.tsx` |
| Tests | Aucun script `test` dans le package du prototype | `package.json` |
| Sécurité API | Token de l'onglet « API réelle » gardé en mémoire ; `credentials: omit`, `cache: no-store` | `src/api/live.ts` |

### Dépendances absentes du prototype historique

Pas de Tailwind, Radix UI, TanStack Table, TanStack Query, React Hook Form, Zod, ECharts, Lucide, xterm.js, Storybook ou Playwright dans son manifeste. Ces absences ne sont pas des défauts en soi : les applications de production et les packages communs possèdent déjà plusieurs de ces capacités.

## 3. Inventaire exhaustif des 22 routes du prototype historique

Les rôles ci-dessous sont les personas visés par l'écran, pas des permissions réellement appliquées par le prototype. Les interactions de simulation ne sont pas des mutations backend.

| # | Écran / route | Module et persona | Objectif / fonctionnalités | Composants et actions | Entrées / validations | États, permissions et preuves |
|---:|---|---|---|---|---|---|
| 01 | Sessions — `#/sessions` | Supervision / Admin, opérateur, auditeur | Rechercher et filtrer les sessions par utilisateur, cible, IP, ID, état, protocole, gateway, latence, durée ; inspecter, observer, terminer | Table, filtres, badges, actions de ligne, navigation vers inspection | Recherche et filtres ; confirmation de terminaison | Fixtures locales ; états et actions simulés ; aucune permission serveur ; capture `01-sessions.png` |
| 02 | Inspection — `#/inspection` | Supervision / Admin, sécurité, auditeur | Examiner une session en 5 onglets : résumé/télémétrie, flux, politiques, activité/audit, API réelle | Drawer, onglets, timeline, détails, navigation session précédente/suivante | Identifiant session ; login explicite pour l'API réelle | API réelle limitée à GET session, compte, recording et video events ; token mémoire ; 401/403/404/503 affichés ; pas de mutation ; `02-inspection.png` |
| 03 | Barre d'outils RDP — `#/barre-ecran` | Opérateur | Comprendre l'espace d'écran distant et ses commandes | HUD, onglets d'écran, panneaux affichage/saisie/redirections, épingler, fermer/terminer | Paramètres d'affichage et redirections simulés | Métriques indisponibles explicitement signalées ; pas de flux RDP réel ; `03-toolbar.png` |
| 04 | Supervision / Shadowing — `#/supervision` | Opérateur et utilisateur bénéficiaire | Distinguer observation, contrôle partagé/exclusif, consentement et restitution | Timeline de demande, bannière, panneaux d'état, actions de décision | Motif, ticket, durée, Step-Up MFA et consentement simulés | Le contrôle réel reste désactivé tant que les preuves RDP/VNC et d'attribution ne sont pas validées ; `04-shadowing.png` |
| 05 | Politique presse-papiers — `#/presse-papiers` | Admin sécurité | Montrer les règles DLP par sens et les restrictions | Switches, badges, historique, callouts | Mode bidirectionnel/upload/download/désactivé ; envoi/copie de démonstration | État effectif fictif ; aucune interception réelle ; `05-clipboard.png` |
| 06 | Transferts — `#/transferts` | Opérateur, auditeur | Illustrer le cycle de vie d'un transfert | Liste, progression, confirmation/annulation | Action locale de lancement/annulation | Refus, annulation et résultat inconnu ; ne prétend jamais une confirmation serveur ; `06-transfers.png` |
| 07 | Replay — `#/replay` | Auditeur, analyste SOC | Parcourir un enregistrement et ses événements | Player simulé, timeline, marqueurs, recherche | Play/pause, vitesse 0,5×–4×, saut par marqueur | Lacunes d'enregistrement signalées ; jeu d'événements local ; `07-replay.png` |
| 08 | Step-Up MFA — `#/step-up-mfa` | Utilisateur, opérateur | Montrer une vérification renforcée | Formulaire MFA, compte à rebours, feedback | TOTP de démonstration `123456`, FIDO2/WebAuthn illustré | 3 essais, expiration et refus simulés ; aucun enrôlement réel ; `08-step-up.png` |
| 09 | Approbation — `#/approbation` | Approbateur | Examiner et décider une demande de connexion | Cartes de demande, actions approuver/rejeter, confirmation | Décision et motif de rejet | 403/409/429/503 simulés ; aucune mutation backend ; `09-approval.png` |
| 10 | Vue d'ensemble — `#/vue-ensemble` | Admin, responsable opérations | Résumer KPIs, activité et charge gateway | Cartes KPI, graphique d'activité, flux d'événements | Navigation vers inventaire/sessions | Données statiques/fixtures ; pas de rafraîchissement temps réel ; `10-overview.png` |
| 11 | Inventaire — `#/inventaire` | Admin infrastructure | Voir cibles, pools et passerelles ; filtrer et lancer des actions | Table, filtres, badges, détail | Famille, recherche, test connectivité, maintenance, ouverture de session avec motif/identité/durée/Step-Up | Actions simulées ; validation locale ; `11-inventory.png` |
| 12 | Utilisateurs & groupes — `#/utilisateurs` | Admin IAM | Examiner utilisateurs, groupes, quotas et affectations | Onglets, table, matrice, drawer | Sélection utilisateur/groupe | Droits affichés comme fixtures ; pas de provisioning réel ; `12-identities.png` |
| 13 | Politiques — `#/politiques` | Admin sécurité | Comprendre MFA, DLP, shadowing, enregistrement, horaires et réseau | Cartes de règles, table, simulateur d'évaluation | Sujet, cible, action | Explication de décision locale ; pas d'ABAC backend ; `13-policies.png` |
| 14 | Journal d'audit — `#/journal-audit` | Auditeur, SOC, admin | Rechercher, corréler et inspecter des événements | Table, filtres, détail structuré, corrélation | Période, type, acteur, résultat, cible ; export de démonstration | UTC ISO 8601 ; export simulé ; pas de SIEM ni export réel ; `14-audit.png` |
| 15 | Portail — `#/portail` | Utilisateur final | Retrouver ses ressources et accès récents | Catalogue en cartes, favoris, filtres, activité | Recherche, Tout/Favoris/Actifs/familles | Favoris locaux ; disponibilité issue des fixtures ; `15-portal.png` |
| 16 | Demandes d'accès — `#/demandes-acces` | Demandeur | Soumettre et suivre une demande | Formulaire, historique, détail | Ressource, durée, ticket, justification obligatoire | Validation locale ; demande simulée sans POST backend ; `16-requests.png` |
| 17 | Profil & WebAuthn — `#/profil` | Utilisateur final | Gérer préférences, clés MFA et profil | Formulaire profil, préférences RDP, wizard WebAuthn | Préférences et enrôlement de démonstration | SSO et enrôlement fictifs ; `17-profile.png` |
| 18 | Nexus SSH — `#/nexus-ssh` | Utilisateur technique | Hub SSH et espace terminal/SFTP | Dossiers, favoris, grille/liste, terminal multi-onglets, split, broadcast, snippets, tunnels, SFTP | Hôte rapide, nouvel hôte, clé, commandes, tunnel, fichiers | Données/commandes simulées ; ne se connecte pas à un serveur ; `18-nexus-ssh.png` |
| 19 | Nexus RDP — `#/nexus-rdp` | Utilisateur technique | Hub RDP et expérience desktop | Dossiers, favoris, connexion ad hoc, tunnels, réveil, identifiants, HUD, plein écran, presse-papiers, fichiers distants, redirections, reconnexion | Adresse, profil, options de session | Maquette locale, pas de flux RDP réel ; `19-nexus-rdp.png` |
| 20 | Modèle Multi-Tenant — `#/multi-tenant` | Global Admin, Tenant Admin, architecte sécurité | Simuler cycle de vie contexte, membership, rôles et actions | Simulateur principal/tenant/rôle/ressource/action, matrice d'accès | Tenant, principal, état membership, action | Refus fail-closed simulés ; Global Admin sans accès implicite aux données tenant ; pas d'autorisation backend ; `20-tenant-model.png` |
| 21 | Isolation inter-tenant — `#/isolation-tenant` | Architecte sécurité, auditeur | Simuler attaques inter-tenant et vérifier les invariants d'isolation | Scénarios, résultat ALLOW/DENY, historique local | Contexte, membership, ressource cible, 8 scénarios négatifs | Fixtures locales ; ne prouve pas l'isolation réelle des services, caches, objets ou workers ; `21-tenant-isolation.png` |
| 22 | Readiness Shadow/Takeover — `#/readiness-shadow-takeover` | SRE, sécurité, release manager | Décrire les préconditions et preuves d'exploitation | Sélecteur de panne, checklist, matrice de preuves | Choix du scénario normal/Audit/Recorder/Redis/Proxy/Expiry/Replica | Fail closed attendu ; pas d'appel réel ; les fonctions Shadow/Takeover restent désactivées ; `22-ops-readiness.png` |

### États et overlays du prototype historique

- Drawer d'inspection, modales natives `<dialog>`, confirmations, onglets, navigation mobile modale, tiroir latéral, HUD RDP.
- États d'approbation et d'erreurs HTTP simulés ; résultats d'évaluation de politique ; expiration MFA ; refus de transfert ; perte de segment au replay ; contexte tenant absent/expiré/révoqué ; défaillances Audit/Recorder/Redis/Proxy/réplique.
- Chargements et états vides ne sont pas homogènes : les écrans à fixtures apparaissent généralement immédiatement ; les états réseau détaillés existent surtout dans l'onglet API réelle et ne couvrent pas toutes les pages.
- Aucun système global de notifications, aucune command palette, aucun routeur imbriqué, aucun contrôle d'autorisation réel par rôle dans le prototype historique.

## 4. Applications de production — architecture observée en lecture seule

### 4.1 Admin UI

**Stack** : React 19.3.1, TypeScript 7.0.2, Vite 8.4.0, React Router 8.5.3, Tailwind CSS 4.3.5, Radix UI, i18next/react-i18next, packages OpenBastion locaux, Vitest/Testing Library, Playwright.

**Navigation** : source unique `web/admin-ui/src/app/navigation.ts`, BrowserRouter et `basename` Vite. Sept destinations principales et 25 vues/sous-routes déclarées :

| Destination | Route | Vues |
|---|---|---|
| Overview | `/overview` | Vue d'ensemble |
| Accounts / Access | `/access` | resources, accounts, policies, requests, hierarchy, users |
| Sessions | `/sessions` | live, mine, history, recordings, alerts, reviews, commands |
| Infrastructure | `/infrastructure` | Inventaire et gestion infrastructure |
| Audit & compliance | `/audit` | journal, reports, evidence, retention |
| Security posture | `/security` | Centre de sécurité |
| Settings | `/settings` | general, security, identities, integrations, notifications |

Écrans transverses : Login, OIDC callback, second factor, recovery, activation, trusted device et approbation de login. L'inspection de session peut être ouverte via `?inspect=<sessionId>`.

**Modules code présents** : `pages/accounts`, `audit`, `infrastructure`, `overview`, `policies`, `screen`, `security`, `sessions`, `settings`, `login`.

**Permissions** : capabilities lues via `GET /auth/me/capabilities`, déclarées dans la navigation et vérifiées par `CapabilityGate` / `ViewGate`. Le backend reste l'autorité ; le masquage ou désactivation UI n'est pas une barrière de sécurité.

**Données et erreurs** : client API dédié ; jeton conservé en mémoire ; `RouteBoundary`, états NotFound et CapabilityGate ; états de capacités `loading/ready/unavailable` ; erreurs HTTP explicites.

### 4.2 User Portal

**Stack** : React 19.3.1, TypeScript 7.0.2, Vite 8.4.0, React Router 8.5.3, Tailwind CSS 4.3.5, Radix UI, packages OpenBastion partagés, xterm.js (`@xterm/xterm` 6.1.0-beta.340) et addons, Vitest/Testing Library/axe-core.

**Routes principales** : `/`, `/resources`, `/requests`, `/sessions`, `/approvals`, `/activity`, `/notifications`, `/security`, `/profile`.

**Routes détaillées et techniques** : `/resources/:resourceId`, `/requests/:requestId`, `/security/mfa`, `/security/devices`, `/sessions/:sessionId`, `/sessions/:sessionId/terminal` (feature flag), `/sessions/:sessionId/sftp` (feature flag), `/sessions/:sessionId/workbench`, `/oidc/callback`.

**Remote access réellement présent dans le code** :

- SSH : `TerminalView`, `TerminalPane`, `TerminalWorkspace`, onglets multi-sessions, panes, snippets, recherche, confirmation du collage, terminaison et reconnexion contrôlée.
- RDP/VNC : `ScreenWorkspace` + `@openbastion/screen`, multi-écrans (limite 4), attache à usage unique, ticket d'attachement, reconnexion, terminaison, notifications persistantes de shadow/takeover si feature flag activé.
- SFTP : `SFTPExplorer` et API dédiée, contrôlée par feature flag.
- SQL/NoSQL : `WorkbenchView` et package `@openbastion/workbench`.
- Les actions sensibles reposent sur des réponses API validées ; une réponse ambiguë n'est pas rejouée automatiquement.

**Identité et sécurité** : login, OIDC, MFA/passkeys, devices, recovery codes, token en mémoire, cookies same-origin selon les flux, demandes d'attachement à usage unique. La navigation utilisateur ne confère pas d'accès : le serveur valide chaque action.

## 5. Inventaire des composants UI réellement disponibles

| Famille | Prototype historique | Production `@openbastion/ui` / apps |
|---|---|---|
| Navigation | Rail, topbar, breadcrumb, mobile drawer | AppShell, AppSidebar, AppHeader, breadcrumbs, navigation, command palette, mobile navigation |
| Recherche | Champs et filtres locaux | Recherche métier, command palette, filtres et vues sauvegardées |
| Data display | Tables HTML, cards, badges, KPI, timelines simples | Table, Card, Badge, Chart, Skeleton, Pagination, stats, details, vues métier |
| Formulaires | Input, Select, Textarea, Switch, contrôles HTML | Form, FormField, Input, Select, Checkbox, RadioGroup, InputOTP, Slider, Calendar |
| Overlays | Dialog natif, drawer d'inspection local | Radix Dialog, AlertDialog, Sheet, Drawer, Popover, DropdownMenu, ContextMenu, Tooltip, HoverCard |
| Feedback | Callout, progression, badges, états simulés | Alert, Toast, Toaster, Sonner, Skeleton, Progress, feedback package |
| Sessions | HUD, replay, terminal Nexus et RDP Nexus simulés | ScreenView, xterm terminal, SFTP, workbench SQL/NoSQL, replay vidéo/commandes, supervision |
| Icônes | SVG maison | `@openbastion/icons`, système d'icônes React/SVG propre au produit |
| Thème | CSS variables, clair/sombre | `AppThemeProvider`, tokens partagés, thème/densité |
| Accessibilité | Skip link, focus visible, dialog natif, clavier onglets, reduced motion | Tests d'accessibilité, primitives Radix, navigation clavier, axe-core côté portail |

Éléments absents ou non identifiés comme composants dédiés : drag-and-drop généraliste, arbre hiérarchique générique, grid à virtualisation, ECharts, TanStack Table, TanStack Query, React Hook Form et Zod. Ils restent des besoins à évaluer, pas des manques automatiquement bloquants.

## 6. Inventaire fonctionnel par domaine

| Domaine | Prototype historique | Production | Maturité observée |
|---|---|---|---|
| IAM | Maquettes utilisateurs/groupes, profil, MFA, tenant | Login/OIDC/MFA, users/groups, capabilities, identity settings | Prototype : simulation ; production : code et tests présents |
| Infrastructure | Inventaire cibles/pools/gateways | Infrastructure UI et pages comptes/ressources | Code présent ; détails à vérifier en environnement authentifié |
| Remote Access | Nexus SSH/RDP simulés, replay et HUD | SSH terminal, RDP/VNC ScreenView, SFTP, workbench | Code présent, flags/contrats limitent certaines fonctions |
| PAM | Demandes, approbation, secrets/identités simulés | Comptes, injection de secrets, accès, approbations, hiérarchie | Plusieurs parcours production couverts par code/tests |
| Security & Audit | Audit explorer, règles, événements et commandes fixtures | Audit journal, reports, evidence, retention, session recordings, command reviews, alerts | Code présent ; preuve backend distincte nécessaire |
| Operations | Dashboard et readiness drills | Overview, infrastructure, settings, diagnostics | Partiel ; monitoring temps réel à valider |
| Multi-tenant | Simulateurs TEN-01/TEN-02 | Architecture et capabilities existantes, isolation réelle à démontrer | Prototype non probant ; ne pas exposer une promesse de sécurité non prouvée |

## 7. Écarts et recommandations

1. Le prototype historique mélange Admin et Portail dans une seule navigation, alors que la production sépare déjà les applications.
2. Il possède 22 écrans, mais un routeur maison, des composants et des tokens propres qui ne sont pas le Design System partagé.
3. Les Nexus SSH/RDP sont de bonnes références d'interaction, mais leurs fixtures ne doivent pas être confondues avec le vrai workspace du User Portal.
4. Le User Portal de production possède déjà des fonctions de session avancées qui doivent être conservées comme référence fonctionnelle.
5. L'Admin UI de production a déjà un AppShell et un modèle de capabilities : ne pas les recréer dans le produit ; les prototypes doivent tester des directions et des compositions, pas remplacer leur source de vérité.
6. Les prototypes doivent afficher les états loading/empty/error/forbidden/stale/offline et la provenance des données sur chaque écran concerné.
7. Les prototypes doivent distinguer systématiquement « démo locale », « données de démonstration » et « réponse API confirmée ».
8. Les permissions ne sont jamais simulées comme un contrôle de sécurité réel : toute opération sensible doit être refusée côté backend si le contrat ou la capacité ne le permet pas.

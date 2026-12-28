# OpenBastion UI Lab — état d'implémentation

> État du prototype après la première campagne de conception et d'interactions. Toutes les fonctions sont locales et simulées.

## Applications et parcours livrés

### Admin UI

| Domaine | Écrans / interactions | Statut prototype |
|---|---|---|
| Dashboard | KPI, période 24 h/7 j/30 j, activité, drill-down vers sessions, demandes, santé connecteurs | PARTIAL — données statiques locales |
| Infrastructure / Assets | Inventaire, recherche, filtre environnement, ajout local | PARTIAL — pas de persistance/backend |
| Connectors | Liste, ajout de connecteur, test simulé | PARTIAL — aucun réseau contacté |
| Identity / Users | Liste, invitation locale, rôles de démonstration | PARTIAL — pas de provisioning |
| Identity Providers | Brouillon OIDC/SAML/LDAP, validation URL locale | PARTIAL — aucun handshake IdP |
| Access Policies | Simulateur principal/ressource/action avec explication ALLOW/DENY | PARTIAL — règles locales, pas d'ABAC serveur |
| Governance / Requests | File, revue, approbation/refus avec motif, statut local | PARTIAL — aucun workflow backend |
| Active Sessions | Liste, inspection lecture seule, terminaison simulée | PARTIAL — aucun proxy/session réelle |
| Security / Audit | Recherche, filtres, détail d'événement fixture | PARTIAL — aucun journal signé réel ni export SIEM |
| Operations / Diagnostics | Timeline AuthN → Authorization → Gateway → Proxy → Target simulée | PARTIAL — pas de diagnostic réseau réel |
| Identity / Groups | Recherche, filtre, inspection du groupe, source, owner, membres, assets et niveau de risque | PARTIAL — fixtures locales, aucune synchro annuaire |
| Identity / Roles & permissions | Sélection de rôle, portée, membres, matrice des permissions et catégories | PARTIAL — RBAC illustratif, aucune autorisation serveur |
| Governance / Access Reviews | Campagne Q4, filtres, confirmation et révocation avec justification obligatoire | PARTIAL — décisions conservées uniquement en état React |
| Governance / Emergency Access | Parcours break-glass, ressource, durée, justification/ticket, activation et clôture simulées, revue post-usage | PARTIAL — aucune élévation ou expiration backend |
| Sessions / Recordings & replay | Recherche, inspection, métadonnées, timeline indexée et contrôles de lecture/navigation simulés | PARTIAL — aucun média vidéo/terminal réel ni stockage consulté |
| Infrastructure / Networks | Inventaire des zones, CIDR, environnement, ressources, contrôle, recherche, sélection et export local | PARTIAL — fixtures, aucun contrôle réseau réel |
| Infrastructure / Gateways | Instances, régions, protocoles, sessions, santé et inspection | PARTIAL — aucune télémétrie proxy réelle |
| Sessions / Policies | Politiques par portée, durée, enregistrement et garde-fous clipboard/transfert | PARTIAL — règles illustratives, aucun enforcement |
| Security / Compliance Reports | Catalogue SOC 2 / ISO, périodes, état, filtres, sélection et export local | PARTIAL — preuves fictives, aucun export conformité réel |
| Operations / Integrations | Destinations SIEM, ITSM, webhooks, état et test visuel | PARTIAL — aucun endpoint externe contacté |
| Operations / Settings | Paramètres globaux, contrôles MFA/chiffrement/clipboard/transfert et changements locaux | PARTIAL — aucune configuration de sécurité réelle modifiée |

### User Portal

| Domaine | Écrans / interactions | Statut prototype |
|---|---|---|
| Home | Favoris, sessions récentes, demandes en attente, ressources récentes | PARTIAL — fixtures |
| Resource Catalog | Recherche globale, filtres protocole/environnement/favoris, grille/liste | PARTIAL — fixtures |
| Resource Detail | Endpoint, protocole, environnement, groupe, tags, disponibilité, sécurité | PARTIAL — fiche locale |
| Favorites | Ajout/retrait local et persistance d'état React | PARTIAL — pas de synchronisation serveur |
| Connection | Sélection ressource/protocole/méthode, lancement simulé | PARTIAL — pas de broker/proxy |
| Session Workspace | SSH terminal mock, aperçu RDP/VNC, SQL mock, plusieurs sessions/onglets, reprise et fin | PARTIAL — aucun flux distant |
| Access Requests | Justification obligatoire, durée, suivi de statut local | PARTIAL — pas de workflow réel |
| Personal Workspace | Sessions, activité, notifications, profil, préférences, MFA illustré | PARTIAL — pas de gestion d'identité réelle |
| Internationalisation | Bascule FR/EN des principaux libellés et écrans | PARTIAL — dictionnaire limité, pas encore i18next complet |

## Fondations partagées

- Tokens de design issus de `web/packages/design-tokens`.
- Shell Admin et primitives depuis `web/packages/ui`.
- Types, fixtures, utilitaires, personas et adaptateur API mock-only partagés.
- Palette claire/sombre, navigation clavier native, focus visible, layout responsive et `prefers-reduced-motion`.
- Lucide React 1.96.0 avec alias sémantiques partagés Admin/Portal.

## Validation exécutée

- `npm run typecheck` : OK.
- `npm run build` : OK.
- `npm run test:e2e` : 23 tests Playwright réussis, dont 8 tests de gouvernance/operations et des nouveaux modules Networks, Gateways, Session Policies, Reports, Integrations et Settings.
- Axe : zéro violation sur les onze routes Admin approfondies (Groups, Roles, Access Reviews, Emergency Access, Recordings, Networks, Gateways, Session Policies, Reports, Integrations, Settings), pour les tags WCAG 2.0 A/AA, WCAG 2.1 A/AA et WCAG 2.2 AA.
- Axe : tags WCAG 2.0 A/AA, WCAG 2.1 A/AA et WCAG 2.2 AA sur le dashboard Admin, l'accueil Portal en clair et l'accueil Portal en sombre : zéro violation dans les tests exécutés.
- Responsive : assertions de largeur à 390 px sur les deux applications et à 320 px sur Admin : OK ; les six nouveaux modules ont aussi été vérifiés à 390 px sans débordement horizontal.
- Parcours vérifiés : ajout asset, recherche globale, création utilisateur, connecteur, IdP, policy simulator, approbation, inspection/fin de session, diagnostics, groupes, rôles, revue des accès, break-glass, recherche et timeline d'enregistrements, réseaux, gateways, politiques de session, rapports, intégrations, paramètres de sécurité, SSH, RDP, multi-session, reprise, demande d'accès, fiche ressource, notifications, langue et thème.

Ces résultats ne remplacent pas un audit manuel lecteur d'écran, clavier complet, zoom 200/400 %, contrastes sur tous les états, navigateurs et tailles d'écran.

## Priorités suivantes

| Priorité | Travail | Pourquoi |
|---|---|---|
| P0 | Renforcer les parcours User Portal : login démo explicite, MFA step-up, catalogue/favoris/récents et états de connexion | Cohérence du parcours opérateur de bout en bout |
| P0 | Améliorer le workspace : onglets, raccourcis, redimensionnement, états de reconnexion, vues RDP/VNC et DB plus détaillées | Expérience utilisateur centrale du PAM |
| P0 | Finaliser la navigation mobile et les tests clavier/focus des overlays | Accessibilité et usage opérationnel |
| P1 | Tables avancées (TanStack Table), filtres URL, colonnes, pagination et actions groupées | Inventaires/audit à grande échelle |
| P1 | Graphiques interactifs (ECharts), widgets configurables et états de chargement | Exploitation et drill-down |
| P1 | i18next complet FR/EN, formatage régional et textes accessibles | Cohérence bilingue |
| P1 | Storybook pour les composants propres au prototype et exemples d'états | Gouvernance design system |
| P2 | Axe sur toutes les routes, axe dark mode, tests zoom, Safari/Firefox et snapshots visuels | Couverture de qualité élargie |
| P2 | Code splitting / chargement différé ; les entrées Admin et Portal sont séparées, le plus gros chunk legacy est à ~305 kB (aucun warning de chunk supérieur à 500 kB) | Performance de chargement |

## Non-objectifs de cette phase

Aucune implémentation backend, autorisation réelle, authentification réelle, secret, credential injection, rotation, enregistrement vidéo/terminal, clipboard, transfert, réseau ou session distante n'est activée par le prototype. Les fonctions RDP/VNC input, shadowing/takeover et restitution réelle restent hors service tant que leurs preuves end-to-end ne sont pas obtenues dans le projet principal.

# Audit UX/UI — Admin UI et User Portal

**Statut** Audit livré le 20 décembre 2026 sur la branche `ux-audit-report`. Il complète
[`audit-refonte-admin-ui.md`](audit-refonte-admin-ui.md) (novembre 2026, qui portait sur la
navigation adressable de l'Admin UI) et ne le remplace pas : il couvre **les deux applications** et
ne traite que ce qui n'était pas déjà décidé ou livré.

## 0. Méthode, périmètre, limites

| Élément | Ce qui a été fait |
|---|---|
| Code lu | `web/admin-ui/src`, `web/user-portal/src`, `web/packages/{ui,design-tokens,auth-ui,icons}` |
| Documents | `docs/ui/audit-refonte-admin-ui.md`, `docs/ui/proposition-ui-ux/proposition.md` et ses spécifications d'écran, `docs/ui/reference-screens/`, `AGENTS.md`, ADR-0131, ADR-0137, ADR-0166, ADR-0167, ADR-0194 |
| Exécution | Pile `deploy/base44/docker-compose.yml` complète, compte de développement `operator` |
| Captures | Admin UI : connexion, Vue d'ensemble, Accès privilégiés (Comptes), Sessions (En direct), Audit & conformité (Journal), Sécurité, Infrastructure, Paramètres, puis Vue d'ensemble à 1440, 768 et 375 px |
| Non fait | Parcours de bout en bout de chaque action (création de session, décision d'approbation, rejeu) : l'audit juge les écrans rendus et le code, pas chaque écriture. Les contrastes ont été mesurés dans le navigateur sur les textes de la Vue d'ensemble (rapport calculé sur les couleurs calculées, thème clair et thème sombre) ; pour les autres écrans, `make ui-tokens-test` les vérifie par calcul sur les jetons. |

## 1. Ce que sont les deux applications, mesuré

| Élément | Admin UI | User Portal |
|---|---|---|
| Destinations de premier niveau | 7 (`overview`, `access`, `sessions`, `infrastructure`, `audit`, `security`, `settings`) | 7 (`home`, `resources`, `requests`, `sessions`, `approvals`, `activity`, `profile`) |
| Sous-routes | 20 (onglets adressables) | 2 (terminal, explorateur SFTP) |
| Fichiers TS/TSX hors tests | 105 (24 719 lignes avec les tests) | 44 (9 983 lignes avec les tests) |
| Fichiers de tests | 69 | 22 |
| Routeur | `react-router` 8.5.3, `basename` = `BASE_URL` | `react-router` 8.5.3, `basename` = `/portal` |
| Coque | `@openbastion/ui` : `AppShell`, `AppSidebar`, `AppHeader`, `AppNavigation`, `AppCommandPalette`, `AppMobileNavigation` | les mêmes composants, sans `AppHeader` |
| Design system | `@openbastion/ui` (87 fichiers), jetons `--ob-*` (386 déclarations), thème Tailwind `@theme inline` | identiques |

**Ce qui est déjà au niveau et ne doit pas être refait** : palette et typographie de la planche de
référence (ADR-0194), jetons sémantiques avec thème sombre, primitives accessibles (Radix),
navigation adressable avec gardes de capacité (ADR-0137), états de chargement, vide et erreur par
carte plutôt que par écran, et l'interdiction tenue de simuler une capacité absente — chaque carte
sans source dit ce qui manque au lieu d'afficher zéro. Les phases « design system » et « navigation »
de la demande sont donc livrées ; l'audit ne les rouvre pas.

## 2. Constats

Chaque constat est vérifié dans le code ou dans l'écran rendu. « Preuve » donne le fichier et, quand
il y en a une, la capture.

| # | Sévérité | Constat | Preuve |
|---|---|---|---|
| **C1** | **Bloquant** | **Le portail n'a aucune navigation sous 761 px.** `AppSidebar` devient un tiroir `invisible` + hors écran, que seul un ancêtre `.mobile-navigation-open` ouvre. `PortalShell` ne passe ni `mobileOpen`, ni bouton de menu, ni en-tête : sur un téléphone, les sept destinations sont inaccessibles. | `packages/ui/src/shell/AppSidebar.tsx` (classes `[@media(max-width:760px)]:invisible`), `user-portal/src/app/PortalShell.tsx` (aucun `mobileOpen`) |
| **C2** | **Bloquant** | **Le portail n'est pas visible dans la prévisualisation Base44.** Le proxy du serveur de dev ne relaie que les chemins d'API ; le portail est servi par la Gateway sur le port 8080, que la prévisualisation n'expose pas. L'application que la demande veut améliorer n'était donc ni montrable ni vérifiable. | `admin-ui/vite.config.ts` (`apiPaths`), `deploy/base44/docker-compose.yml` (portail sur 8080) |
| **C3** | **Élevé** | **L'Admin UI n'a pas de `h1`.** Le titre de page est un `h2`, au même niveau que les titres de groupes de la navigation : l'outline des titres est plat, et le portail, lui, rend un `h1` par écran. Incohérence entre les deux applications sur un point que les lecteurs d'écran utilisent pour se repérer. | `admin-ui/src/shared/ui/AdminPage.tsx` (`<h2>`), `packages/ui/src/shell/AppNavigation.tsx` (`<h2>` de groupe), `user-portal/src/pages/*/…` (`<h1>`) |
| **C4** | Moyen | **Les états 403 et 404 n'ont pas de titre.** `AppForbiddenPage` et `AppNotFoundPage` rendent un `<strong>` dans une alerte : un écran de refus n'a aucun titre de niveau titre, alors qu'il remplace la page. | `packages/ui/src/feedback/AppStatusPages.tsx` |
| **C5** | Moyen | **Le portail connecté n'affiche pas les mentions AGPL.** L'Admin UI les porte dans le pied de la coque (`LegalNotice`) ; le portail ne les montre qu'avant connexion. | `admin-ui/src/app/AppShell.tsx` (`footer`), `user-portal/src/app/PortalShell.tsx` (pas de `footer`) |
| **C6** | Faible | **Les raccourcis annoncent 1–6 alors qu'il y a sept destinations** : Paramètres n'a pas de raccourci, et le texte du dialogue de préférences dit « 1–6 ». | `admin-ui/src/app/AppShell.tsx` (`destinationCount: 6`), `OperatorPreferencesDialog.tsx` |
| **C7** | Faible | **Dette de migration** : `user-portal/src/app/portal.css` (91 lignes) est encore en CSS historique, hors migration ADR-0167 (Tailwind). Aucun défaut visible, mais deux vocabulaires de style coexistent. | `user-portal/src/app/portal.css` |
| **C8** | Faible | **Pas de fil d'Ariane ni de recherche globale dans le portail**, alors que l'Admin UI en a : c'est un choix défendable (le portail n'a que deux niveaux), mais l'écart n'est écrit nulle part. | `PortalShell.tsx` |
| **C9** | **Élevé** | **L'introduction de la Vue d'ensemble est illisible en thème clair** : la phrase de tête est rendue comme un *hint* (`text-fg-tertiary`, `#94a3b8`) sur un fond clair, soit **2,39:1** mesuré dans le navigateur — sous le seuil AA de 4,5:1. Les autres écrans rendent leur introduction comme sous-titre de page (`text-fg-secondary`), à **5,7:1**. En thème sombre, la même phrase atteint 6,56:1 : le défaut ne concerne que le clair. | `admin-ui/src/pages/overview/Overview.tsx` (`hints={[t("overview.hint")]}`), `packages/ui/src/lib/page-classes.ts` (`hintClass`, `pageSubtitleClass`) |

Aucun bouton mort n'a été relevé sur les écrans capturés : les actions sans capacité sont désactivées
avec leur explication (ADR-0131), et les cartes sans contrat public disent ce qui manque.

## 3. Backlog priorisé

| Rang | Élément | Pourquoi | Réversible |
|---|---|---|---|
| **P0** | C1 — navigation mobile du portail | Sans elle, le portail est inutilisable sur téléphone ; la demande l'exige explicitement | Oui : retrait de l'en-tête et du tiroir |
| **P0** | C2 — portail visible dans la prévisualisation | Condition pour voir et vérifier la moitié de la demande | Oui : entrée de proxy retirée |
| **P1** | C3 — un `h1` par écran dans l'Admin UI | Structure de titres correcte, cohérence avec le portail | Oui : retour au `h2` |
| **P1** | C9 — contraste de l'introduction de la Vue d'ensemble | 2,39:1 en clair : un texte que l'opérateur ne lit pas confortablement | Oui : retour au *hint* |
| **P2** | C4 — titres des états 403/404 | Un refus doit s'annoncer | Oui |
| **P2** | C5 — mentions AGPL du portail connecté | Obligation AGPL §13 et cohérence entre les deux coques | Oui |
| **P3** | C6 — septième raccourci | Confort clavier | Oui |
| **P3** | C7 — `portal.css` en utilitaires Tailwind | Une seule façon d'écrire le style | Oui, écran par écran |
| **P3** | C8 — documenter l'écart de navigation entre les deux applications | Évite de le « corriger » par erreur | Document seul |

Livré dans cet incrément : **P0 (C1, C2)** et **P1 (C3, C9)**. Les autres restent ouverts et sont
consignés ici pour les incréments suivants.

## 4. Hors périmètre, et pourquoi

La demande cite des modules qui n'ont pas de contrat serveur — identités, connecteurs, réseaux,
Kubernetes, bases de données, découverte, workflows, tâches planifiées, organisations, locataires,
clés d'API. La règle du dépôt (ADR-0131, proposition UI/UX § 0) interdit d'en afficher une entrée
grisée ou une donnée d'exemple : une capacité absente ne s'annonce pas. Les ajouter demande d'abord
un ADR et une route publique par module, pas un écran.

## 5. Vérification de l'incrément

Voir la section « Vérification » de la pull request : `make ui-test`, `make ui-build`, captures de
l'Admin UI et du portail aux largeurs 1440, 768 et 375 px, thème clair et sombre, et lecture du
journal de la console.

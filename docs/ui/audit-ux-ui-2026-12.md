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
| Captures | Admin UI : connexion, Vue d'ensemble, Accès privilégiés (Comptes), Sessions (En direct), Audit & conformité (Journal), Sécurité, Infrastructure, Paramètres, puis Vue d'ensemble à 1440, 768 et 375 px. Portail : connexion, les sept destinations à 375 px en thème clair et sombre, tiroir de navigation ouvert et fermé, liste d'identité du profil |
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
| **C7** | Faible | **Dette de migration** : `user-portal/src/app/portal.css` (91 lignes) est encore en CSS historique, hors migration ADR-0167 (Tailwind). Aucun défaut visible, mais deux vocabulaires de style coexistent. **Livré** (incrément 4) : la feuille est remplacée par `app/portal-classes.ts`, chrome de navigation compris, et deux gardes neuves le tiennent. | `user-portal/src/app/portal.css` (supprimé) |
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

Livré dans l'incrément 1 : **P0 (C1, C2)** et **P1 (C3, C9)**. Incrément 3 : **P2 (C4, C5)** et
**P3 (C6)**, les titres des refus, le pied légal du portail et le septième raccourci. Incrément 4 :
**P3 (C7)**, la migration de `portal.css` vers les utilitaires Tailwind, écran par écran, rendu
mesuré identique. **C8** est tranché ci-dessous. Le backlog de cet audit est vide.

### C8 — l'écart de navigation entre les deux applications est un choix, pas un oubli

L'Admin UI porte un fil d'Ariane et une recherche globale (`Ctrl`/`⌘` + `K`) ; le portail n'a ni
l'un ni l'autre. Décision : **garder l'écart**. Le portail n'a que deux niveaux (une destination,
puis l'écran d'une session) : un fil d'Ariane y répéterait le titre de la page. Et la palette de
l'Admin UI ouvre des commandes d'administration — créer un compte, changer une politique, chercher
une session par identifiant — qui n'ont pas cours dans un portail dont les capacités sont celles de
l'utilisateur final. Ce que le portail garde : la navigation adressable, la barre de titre sur
téléphone et le lien d'évitement. Si une recherche globale y est un jour demandée, elle partira d'un
besoin propre (retrouver une ressource, une session) et non d'une copie de celle de l'Admin UI.

## 4. Hors périmètre, et pourquoi

La demande cite des modules qui n'ont pas de contrat serveur — identités, connecteurs, réseaux,
Kubernetes, bases de données, découverte, workflows, tâches planifiées, organisations, locataires,
clés d'API. La règle du dépôt (ADR-0131, proposition UI/UX § 0) interdit d'en afficher une entrée
grisée ou une donnée d'exemple : une capacité absente ne s'annonce pas. Les ajouter demande d'abord
un ADR et une route publique par module, pas un écran.

## 5. Vérification des incréments

**Incrément 1** (navigation mobile du portail, portail relayé, un seul `h1` par écran, introduction
lisible) : voir la section « Vérification » de la pull request — tests des deux applications,
constructions, neuf écrans connectés de l'Admin UI et le portail aux largeurs 1440, 768 et 375 px,
thème clair et sombre, journal de la console.

**Incrément 3** (titres des refus, pied légal du portail, septième raccourci) :

| Ce qui est vérifié | Comment | Résultat |
|---|---|---|
| Un refus 403 porte un titre de niveau titre | Compte `auditor`, `access/accounts` ouvert dans le navigateur | un seul `h1`, « Accès refusé », dans l'alerte `data-status="403"` |
| Un 404 porte un titre de niveau titre | Adresse inconnue ouverte dans le navigateur | un seul `h1`, « Page introuvable » |
| Le portail connecté porte les mentions AGPL | Compte `operator`, pied de la coque | `contentinfo` « Informations légales » : la ligne AGPL et deux liens (code source, licence), troisième élément de la grille de la coque |
| Ce pied est lisible et ne déborde pas | Contraste calculé sur les styles calculés, 375 px | 6,2:1 (AA) ; `scrollWidth` = `clientWidth` = 375 |
| Septième raccourci | `preferences.test.tsx` | `Alt+Maj+7` atteint Paramètres ; le dialogue annonce `1–7` |
| Suites et constructions | `npm test` et `npm run build` des deux applications | Admin UI 70 fichiers / 550 tests, portail 22 fichiers / 335 tests, deux constructions réussies |

Le pied légal portait le jeton `text-fg-tertiary`, celui de C9 : **2,4:1** en thème clair. Il passe au
jeton secondaire dans le composant partagé, donc dans les deux applications.

**Incrément 4** (styles du portail en utilitaires Tailwind, C7) :

| Ce qui est vérifié | Comment | Résultat |
|---|---|---|
| Aucune feuille propre au portail | `make ui-test`, lecture des sources | gardes des sélecteurs morts et des variables vertes ; aucun `portal.css` ; portail 23 fichiers / 339 tests, Admin UI 70 fichiers / 550 tests |
| Le rendu est celui d'avant | styles calculés dans le navigateur à 375 px, comparés aux déclarations de l'ancienne feuille | accueil : `grid`, `row-gap: 16px`, `max-width: 768px`, `padding: 20px 24px` ; identité : écarts `16px/8px`, `margin: 0`, `dt` à 600 — les valeurs de `portal.css`. Seule exception, voulue : les colonnes de la liste d'identité peuvent se réduire (défaut du profil, ci-dessous) |
| Les sept destinations rendent à 375 px, clair et sombre | navigateur, compte `operator`, quatorze parcours par le tiroir, captures | un seul `h1` par écran, `scrollWidth` = `clientWidth` = 375 partout, 0 erreur console ; le tiroir se referme à chaque choix |
| Le tiroir mobile au clavier | navigateur à 375 px, compte `operator` | ouverture : focus sur « Accueil » (`aria-current="page"`), `role="dialog"`, `aria-modal="true"`, contenu `inert` ; Tab depuis « Se déconnecter » revient à « Accueil », Maj+Tab depuis « Accueil » va à « Se déconnecter », sur 10 contrôles ; Échap referme le tiroir (transform hors écran) et rend le focus au bouton de la barre, `aria-expanded="false"` |
| Le chrome de navigation dans un module | `portal-navigation.test.ts`, `portal-surfaces.test.ts` | 4 tests neufs ; contre-épreuves : frontière décalée de 761 à 760 px, classe remise dans `PortalShell.tsx`, colonnes de l'ancienne grille — chacune fait échouer une garde |
| Le contraste du tiroir | styles calculés, thème clair puis sombre | destination courante 7,07:1, « Thème » 6,43:1 puis 7,51:1, « Se déconnecter » 6,43:1 puis 6,48:1, tous des jetons `--ob-color-chrome-*` |
| Suites et constructions | `make ui-test`, `make ui-build` | les deux vertes (Admin UI 70 fichiers / 550 tests, portail 23 / 339) |

Le focus initial du tiroir ne suivait pas dans le navigateur : la transition de `visibility` du tiroir
le maintenait masqué au moment où l'effet le demandait, et le navigateur refuse un focus sur un
élément `visibility: hidden` (le test jsdom, qui ne calcule pas la visibilité, passait). Le délai de
visibilité ne porte plus que sur la fermeture : la sortie glisse toujours avant que le tiroir ne
disparaisse (vérifié : `visible` juste après la fermeture, `hidden` après 400 ms).

### Ce que la migration a changé dans l'architecture (ADR-0167)

- **Un seul module pour la mise en page du portail.** `web/user-portal/src/app/portal-classes.ts`
  porte chaque règle `.portal-*` de l'ancienne feuille comme une chaîne exportée, déclaration pour
  déclaration (famille 44). `portal.css` et son import disparaissent avec elle.
- **Les valeurs qui diffèrent d'un pas Tailwind s'écrivent telles qu'elles étaient.** Le poids 600 de
  `font-semibold` n'est pas `--ob-font-weight-semibold` (650) : c'est `font-[600]` ; `align-items:
  start`, `end` et `align-content: start` s'écrivent en propriétés, les utilitaires correspondants ne
  les rendant pas.
- **Le chrome de navigation vit dans le même module.** Le lien d'évitement, la barre du téléphone,
  le bouton qui ouvre le tiroir et le fil qu'elle porte y sont écrits ; `PortalShell.tsx` ne garde
  aucune classe écrite sur place. La barre n'existe que sous 761 px, la largeur où la barre latérale
  partagée cesse d'être un tiroir (`AppSidebar`, `max-width: 760px`) : `portal-navigation.test.ts`
  tient la paire ensemble et refuse une classe littérale dans la coque.
- **Les tests visent des `data-slot`, pas des classes** (décision 3 de l'ADR-0167) :
  `resource-card-foot`, `resume-grid`, `terminal-body` et `terminal-main` remplacent les sélecteurs
  de l'ancienne feuille.
- **Les gardes existantes suivent** : `portal-surfaces.test.ts` exige le rembourrage des deux
  classes de mise en page et une liste d'identité qui tient dans la page à 375 px ;
  `styles-dead-selectors` et `css-variables-defined` restent vertes sans la feuille supprimée.

**Le débordement du profil, trouvé par la vérification.** L'incrément 4 avait annoncé les sept
écrans à `scrollWidth` = `clientWidth` = 375 ; la mesure refaite ici donne **391 px sur « Mon
profil »**, soit 16 px de débordement, en clair comme en sombre. La liste d'identité était une
grille `max-content 1fr` : ses longues étiquettes (« Application d'authentification ») et ses
badges, qui ne se coupent pas, poussaient la surface au-delà du bord droit. Les deux colonnes
peuvent désormais se réduire — `minmax(0, max-content)` pour l'étiquette, `minmax(auto, 1fr)` pour
la valeur, qui garde le minimum dont ses badges ont besoin. Mesuré dans le navigateur : 0 px sur les
sept écrans, dans les deux thèmes, et la grille large garde ses deux colonnes. Une garde de
`portal-surfaces.test.ts` le tient ; elle échoue sur l'ancienne grille.

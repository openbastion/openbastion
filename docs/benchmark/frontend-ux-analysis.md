# Analyse frontend et UX

> Statut : **analyse à relire**. Périmètre : l'Admin UI (`web/admin-ui`), le User Portal (`web/user-portal`) et les paquets partagés (`web/packages/{design-tokens,ui,icons,auth-ui,screen}`), comparés aux interfaces des neuf dépôts de l'[analyse](repository-analysis.md).
> Règle de provenance : on retient des **motifs d'usage** (ce que l'écran permet), jamais un rendu. Aucune interface n'est reproduite à l'identique, aucun asset n'est repris (voir [licences](license-compliance.md), section 6).

## 1. Les piles frontend en présence

| | Pile | Système de design | Thèmes | i18n | Accessibilité observée | CSP / jeton |
|---|---|---|---|---|---|---|
| **OpenBastion** | React 19, Vite, TS, Tailwind 4 (thème = tokens), Radix, react-router 8 | `@openbastion/design-tokens` (`--ob-*`, ~134 couleurs sémantiques), `ui` (~45 composants, shell, palette), `icons` (~150), `auth-ui`, `screen` | clair, sombre, densité compacte, `forced-colors`, mouvement réduit ; accent par application (`data-portal`) | fr, en (deux apps) | axe-core (portail), script de contrastes, Playwright | CSP stricte, jeton en mémoire |
| Orion Belt | React 19, Vite, TanStack Query | CSS maison (`theme.css`, 1 108 lignes) | sombre par défaut, clair | aucune | moyenne, aucun test | jeton en `localStorage` et dans l'URL |
| Casvisor | React 19, Vite, Tailwind 3, shadcn/Radix | variables HSL, palette de graphiques sûre pour les daltonismes | clair, sombre, système | 10 langues | ~61 `aria-label`, Radix | Origin vérifié |
| Vauban | Askama (rendu serveur), HTMX, Alpine, Tailwind runtime | palette unique `vauban`, sans tokens sémantiques | classe `dark` | attribut `lang` seulement | ~168 `aria-*` | `'unsafe-eval'` imposé par Tailwind runtime |
| BastionOS | React 19, TanStack Query, sans bibliothèque UI | tokens CSS, 7 thèmes, 2 habillages (« console », « classique ») | dont contraste élevé | fr, en | ~790 `aria-*` | CSP sans `unsafe-inline` |
| Werbot | SvelteKit 3, Svelte 5 | « miso-ui », 47 composants, rampes OKLCH | clair seulement | infrastructure, anglais seul | moyenne | CSP à empreintes de script, cookie `__Host-` |
| RustGuac | HTML/JS sans framework | 8 thèmes + thèmes TOML | | aucune | faible | `unsafe-inline` |
| Warpgate | Svelte 5, Bootstrap 5.3 | variables Bootstrap | clair, sombre, auto | aucune | faible (règles a11y désactivées) | en-têtes de sécurité testés |
| JumpServer | Core : gabarits Django (Bootstrap 3) ; SPA Lina et Luna dans d'autres dépôts | tokens pour les pages d'authentification | clair, sombre, auto | gettext | non jugeable ici | |
| OneTerm | Vue 2.6 (fin de vie), Ant Design Vue 1 + element-ui | variables LESS | pas de sombre | en, zh, zh-TW | quasi nulle | dépendances vulnérables |

**Lecture.** OpenBastion a déjà le socle le plus solide du lot : un paquet de tokens unique dont Tailwind tire tout son thème (ADR-0166), des composants partagés par les deux applications, deux langues, des gardes de contraste et une CSP stricte. Seul BastionOS s'en approche sur l'accessibilité et la CSP. Ce qui manque n'est pas un socle mais **des motifs d'écran** et quelques familles de tokens et de composants.

## 2. Benchmark par écran

Colonnes : meilleures références (motif retenu), état d'OpenBastion, recommandation, priorité (alignée sur la [matrice](feature-comparison-matrix.md)).

| Écran | Références et motif | OpenBastion aujourd'hui | Recommandation | Prio |
|---|---|---|---|---|
| Tableau de bord | Werbot : cartes qui chargent et se relancent **indépendamment**. Vauban « Bastion Watch » : vue passive poussée, globale ou personnelle. BastionOS : widget « à faire » (approbations en attente, actifs que personne ne peut ouvrir, comptes sans secret) | `/overview` ; plusieurs chiffres viennent de calculs côté client (ADR-0118 proposé) | Tuiles à état propre (chargement, erreur, réessai), alimentées seulement par des contrats vérifiés (ADR-0121) ; tuile « à faire » ; pas de graphique sans source serveur | P2 |
| Topologie | Aucun dépôt n'a de vraie topologie ; Casvisor, OneTerm et JumpServer ont un **arbre** d'actifs avec compteurs | `/infrastructure` : seul le nombre de ressources est réel | Pas de topologie : un arbre et des groupes (F21) d'abord ; la topologie suppose des agents (ADR-0102) | P2 |
| Actifs, ressources | Casvisor `AssetTree` : recherche qui garde les ancêtres visibles, compteurs, glisser-déposer pour l'admin. RustGuac : facettes. BastionOS « Mon accès » : une ligne par actif, un bouton par méthode d'accès | liste plate de comptes (`/access`, onglet Comptes) | Arbre filtrable et facettes par tag, protocole et état ; dans le portail, une ligne par ressource avec ses méthodes d'accès autorisées | P1 (F21) |
| Terminal web | BastionOS : `@xterm/headless` et rendu React sous CSP stricte, onglets, scission 1/2/4. OneTerm : acquittement de flux tous les 64 Kio. Werbot : codes de fermeture WebSocket mappés à une action (4001 → step-up puis reconnexion) | xterm 6 sous drapeau, portail seulement (ADR-0201) | Codes de fermeture → actions explicites ; onglets ; pas de diffusion de saisie (voir matrice, section 4) | P2 |
| Bureau distant | Casvisor `ConnectionChrome` : un toast par état de connexion, écran d'échec avec réessai. Warpgate : canvas partagé entre session et relecture | espace écran avec HUD, jusqu'à 4 sessions (ADR-0197), `@openbastion/screen` partagé (ADR-0162) | Déjà au niveau ; ajouter l'écran d'échec explicite et réutiliser le même rendu pour la relecture | P3 |
| Moniteur de sessions | Werbot : terminaison par tiroir à **motif obligatoire**. Warpgate : vue en direct sans trou (instantané fusionné avec le flux) | onglet « live » simulé (`Sessions.tsx:484`) | Liste réelle (F10), tiroir de détail existant (ADR-0198), terminaison avec motif, vue en direct par ADR-0205 | P0 |
| Relecture | Casvisor : liste de commandes cliquable, saut des silences. Warpgate, RustGuac : carte d'activité. Werbot : bannière d'intégrité. BastionOS : la recherche ouvre la relecture au moment trouvé | relecture avec marqueurs (ADR-0111), recherche bornée (ADR-0080) | Barre de lecture commune (vitesse, saut des silences, carte d'activité), panneau de commandes, bannière d'intégrité (F05), lien profond depuis la recherche | P1 (F09, F05) |
| Explorateur d'audit | Werbot : filtres dans l'URL, `?id=` ouvre un tiroir. Warpgate : défilement infini virtualisé, badges typés, différences de configuration. BastionOS : bouton « vérifier la chaîne » | onglet Journal simulé, route absente | Table virtualisée à état d'URL, tiroir d'événement, différences de configuration, vérification de chaîne réservée (ADR-0119 : la vérification complète reste à `admin-cli`) | P0 (F08) |
| Identifiants (coffre) | Vauban : fragments d'état d'épinglage explicites (non vérifié, discordance, discordance stockée, absente). Warpgate : `SecretRefInput` | comptes, épinglages, politiques par compte | Machine à états d'épinglage visible (un composant), jamais de champ qui révèle le secret | P1 |
| Utilisateurs et rôles | Warpgate : `PermissionGate`, rôles d'administration en matrice. Orion Belt : éditeur de droits groupé et « accès effectif » | aucun écran (création par la CLI) | Écrans utilisateurs, groupes et rôles quand F22 existe ; vue d'accès effectif (F14) | P1 |
| Demandes d'accès | Orion Belt : catalogue en libre-service tiré de l'historique de l'utilisateur ; champ de ticket validé par le format de la politique. Werbot : tiroir avec votes et badge de risque | `/requests` avec chronologie (portail) | Signaux de risque et votes visibles ; « redemander », « renouveler » | P1 (F16) |
| Approbations | BastionOS : **boîte unique**, ce qui expire d'abord en tête avec compte à rebours, approbation en un clic, refus motivé | `/approvals` (portail) | Une boîte pour sessions, commandes en revue (F11) et étapes de workflow (F16) | P1 |
| MFA | Werbot : dialogue de step-up global qui **rejoue** l'appel ; confirmation SSH par code de correspondance. Warpgate : approbation hors bande à portée choisie | `auth-ui` : 2FA, enrôlement WebAuthn en 4 étapes (ADR-0200), approbation par nombre (ADR-0179) | Dialogue de step-up qui rejoue l'action (ADR-0134 lie déjà le step-up à l'action) | P2 |
| Historique, activité | BastionOS : vue d'ensemble d'audit (barres par jour, acteurs, derniers échecs en clair) | `/activity` (portail), rapport d'activité (ADR-0160) | Vue d'ensemble alimentée par le rapport existant | P2 |
| Notifications | Orion Belt : cloche, préférences par utilisateur dans une politique d'admin, modèles | webhooks, Slack, Teams pour les alertes | Centre de notifications quand F38 existe | P2 |
| Multi-tenant | BastionOS : RLS, sélecteur d'organisation | sélecteur d'espace = coquille UI | Retirer la coquille ou la badger simulée (ADR-0164) tant qu'aucun ADR ne porte le multi-tenant | P0 (hygiène) |
| Rapports | Orion Belt : SOC 2, ISO 27001, PCI en CSV/PDF ; Casvisor : planification et envoi | un rapport JSON | Export CSV/PDF signé (F18) | P2 |
| Recherche | Orion Belt et BastionOS : palette qui cherche navigation, ressources et sessions ; BastionOS : connexion directe `compte@cible`, et Ctrl+K laissé au shell distant | palette de navigation (`AppCommandPalette`) | Fournisseurs de résultats (ressources, sessions, comptes) dans la palette existante ; ne pas capturer Ctrl+K dans un terminal | P2 |
| Responsive | Werbot : rail de 64 px + colonne de contexte dès 1 024 px | `AppMobileNavigation` existe | Rien à reprendre | — |
| Thèmes | BastionOS : contraste élevé explicite ; Casvisor : palette de graphiques sûre pour les daltonismes | clair, sombre, `forced-colors` | Ajouter une palette de données (section 4.1) | P1 |

## 3. Architecture de l'information proposée

La navigation reste déclarée en un seul endroit (`web/admin-ui/src/app/navigation.ts`, ADR-0137) et filtrée par les capacités (ADR-0131). Les ajouts ci-dessous ne créent **aucune nouvelle destination de premier niveau** : ils remplissent des vues existantes, ou en ajoutent sous une destination existante.

```mermaid
flowchart LR
    subgraph Admin["Admin UI (/ui/)"]
        OV["/overview<br/>tuiles verifiees, a faire"]
        AC["/access<br/>ressources (arbre, tags) - comptes - politiques (conditions, simulation) - demandes - hierarchie - workflows*"]
        SE["/sessions<br/>actives (reelles) - mes sessions - historique - enregistrements (integrite) - alertes - revues - commandes en revue*"]
        IN["/infrastructure<br/>groupes et etat mesure*"]
        AU["/audit<br/>journal (reel) - rapports (CSV/PDF)* - preuves - retention - puits SIEM*"]
        PO["/security<br/>posture, constats de comptes*"]
        ST["/settings<br/>identites (utilisateurs, groupes, roles)* - integrations - notifications"]
    end
    subgraph Portal["User Portal (/portal/)"]
        PH["accueil<br/>reprise, favoris"]
        PR["ressources<br/>une ligne, ses methodes d'acces"]
        PQ["demandes<br/>risque, votes, renouveler*"]
        PA["approbations<br/>boite unique, comptes a rebours*"]
        PS["sessions"]
        PY["activite, profil"]
    end
```

\* : vue nouvelle ou rendue réelle, liée à une capacité du [catalogue](feature-comparison-matrix.md). Aucune ne s'affiche tant que son contrat d'API n'est pas livré (ADR-0130, ADR-0195).

## 4. Système de design unifié : ce qu'il faut ajouter

Le socle existe et reste unique pour les deux applications (ADR-0166, ADR-0168, ADR-0194, ADR-0216). Les propositions sont des **extensions additives** du paquet `@openbastion/design-tokens` et de `@openbastion/ui` ; aucune ne remplace un token ou un composant existant.

### 4.1 Tokens

| Famille proposée | Contenu | Pourquoi | Origine du motif |
|---|---|---|---|
| `--ob-color-data-categorical-{1..8}` | 8 teintes distinctes en clair et en sombre, vérifiées par le script de contrastes et par une simulation de deutéranopie, protanopie et tritanopie | aujourd'hui les graphiques puisent dans les bleus de marque (`foundation.css:78`) ; une série de plus de deux couleurs se confond | Casvisor |
| `--ob-color-data-sequential-*`, `--ob-color-data-diverging-*` | rampes pour cartes d'activité et densités | carte d'activité du lecteur (F09), heures d'accès (tableau de bord) | Warpgate, Vauban |
| `--ob-color-state-session-{pending,active,observed,ended,terminated,expired}` | alias sémantiques sur les tokens `status-*` existants | un même état de session doit avoir la même couleur partout (liste, tiroir, relecture) | — |
| `--ob-color-state-integrity-{verified,failed,unverifiable}` | alias sur `status-success/danger/warning` | bannière d'intégrité (F05), chaîne d'audit (F06) | Werbot, BastionOS |
| `--ob-color-state-pin-{pinned,unverified,mismatch}` | idem | machine à états d'épinglage | Vauban |
| `--ob-color-risk-{low,medium,high,critical}` | 4 niveaux, jamais portés par la couleur seule (icône et texte) | signaux de risque (F20), classes de commande (F11) | Orion Belt, Werbot |

Chaque alias pointe vers un token existant. Le contraste se vérifie par le script en place ; un nouveau token qui échoue au seuil bloque la construction.

### 4.2 Composants à ajouter à `@openbastion/ui`

| Composant | Rôle | États obligatoires | Remplace |
|---|---|---|---|
| `DataTable` à état d'URL | tri, filtres, pagination et sélection lus et écrits dans l'URL ; virtualisation au-delà de 200 lignes | chargement (squelette), vide, erreur avec réessai, refusé (403), simulé (badge) | tables écrites page par page |
| `FilterBar` | puces de filtre retirables, lien copiable | aucun filtre, filtres invalides ignorés et signalés | |
| `EntityDrawer` | tiroir ouvert par `?id=`, focus piégé, retour au déclencheur | introuvable, refusé | généralise le tiroir d'ADR-0198 |
| `IndependentTile` | tuile de tableau de bord avec son propre cycle de requête | chargement, erreur avec réessai, source indisponible | |
| `ApprovalCard` | élément de la boîte d'approbations avec compte à rebours accessible (annonce `aria-live` polie à 60 s et à 10 s) | expiré, déjà décidé (409), décision en cours | |
| `IntegrityBanner` | résultat de vérification d'un enregistrement ou d'une archive | vérifié, échec (avec motif), non vérifiable (ancien format) | |
| `PinState` | état d'épinglage d'une clé d'hôte ou d'un certificat, avec empreinte en `IBM Plex Mono` | épinglé, non vérifié, discordance | |
| `PlayerToolbar` | lecture, vitesse, saut des silences, carte d'activité, panneau de commandes | sans index de commandes, segment manquant | à partager entre texte et écran |
| `TreeView` | arbre virtualisé, recherche qui garde les ancêtres, compteurs | | |
| `ReasonDialog` | action destructive avec motif obligatoire (terminer, refuser, geler) | motif trop court, action refusée | `AppConfirmDialog` pour ces cas |
| `StepUpDialog` | step-up MFA qui rejoue l'action d'origine après succès | annulé, échec, verrouillé | |

Les composants existants de `feedback/` (`AppCapabilityButton`, `AppLoadingState`, `AppStatusPages`) restent la base : le bouton à capacité est l'équivalent d'OpenBastion du `PermissionGate` de Warpgate, et **reste un confort d'affichage**, jamais une autorisation (ADR-0131).

### 4.3 Règles d'état communes

Tout écran de données a cinq états explicites, testés : **chargement**, **vide** (avec l'action suivante), **erreur** (message public sans détail interne, ADR-0042, avec réessai), **refusé** (403 : ce que l'utilisateur peut demander), **simulé** (badge, et absent de la construction de production selon ADR-0195). Le lot montre l'effet inverse : pages BastionOS visibles sans backend, sondage chaque seconde chez Warpgate, cartes OneTerm masquées par nom de rôle côté client.

## 5. Accessibilité

Cible : WCAG 2.2 AA dans les deux applications, déjà outillée (axe-core, contrastes, Playwright). À ajouter avec les nouveaux composants :
- **comptes à rebours** : annonces `aria-live` limitées, sans annonce à chaque seconde ;
- **terminal** : nom accessible, et Ctrl+K laissé au shell quand le terminal a le focus ;
- **carte d'activité** : un équivalent texte (table résumée) et un rôle `img` avec étiquette ;
- **arbre** : motif `tree` d'ARIA, navigation par flèches, `aria-level` et `aria-setsize` ;
- **couleurs de risque et d'intégrité** : jamais seules (icône et texte) ;
- tests axe du portail étendus à l'Admin UI pour chaque nouvel écran.

## 6. Ce qu'il ne faut pas reprendre

| Motif vu | Où | Pourquoi |
|---|---|---|
| Jeton en `localStorage` ou dans l'URL | Orion Belt | lisible par toute XSS, journalisé par les proxys |
| Tailwind exécuté dans le navigateur | Vauban | impose `'unsafe-eval'` |
| Règles d'accessibilité désactivées dans le linter | Warpgate | masque des défauts au lieu de les corriger |
| Accès d'administration masqué par nom de rôle côté client | OneTerm | l'UI n'est pas une autorisation |
| Pages de fonctionnalités sans backend dans la construction publique | BastionOS | contraire à ADR-0195 |
| Deux bibliothèques UI mêlées, framework en fin de vie | OneTerm | dette immédiate |
| Sondage à la seconde d'une page de détail | Warpgate | charge inutile ; préférer le flux existant (SSE ou WebSocket de la Gateway) |
| Diffusion de saisie vers plusieurs terminaux | BastionOS, OneTerm | erreur humaine multipliée ; seulement avec contrôle de politique par cible, et par ADR |

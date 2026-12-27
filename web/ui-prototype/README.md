# Maquette interactive de l'Admin UI (ADR-0195)

Prototype navigable pour valider les parcours sensibles **avant** toute implémentation définitive :
sessions, tiroir d'inspection, barre d'outils RDP, supervision/shadowing, presse-papiers,
transferts, replay, step-up MFA, approbation de connexion.

- **Jamais livré en production** (ADR-0195) : aucune image ne l'embarque, la Gateway ne le sert pas.
- **Données simulées par défaut** : toutes les fixtures sont isolées dans `src/fixtures/` et un
  bandeau « Données simulées » est présent sur chaque écran. **Seul** l'onglet « API réelle » du
  tiroir d'inspection interroge l'API publique réelle, sur un geste explicite : connexion par
  `POST /auth/login` (jeton conservé **en mémoire uniquement**, jamais dans le stockage du
  navigateur), puis `GET /sessions/{id}`, `GET /vault/accounts/{id}`,
  `GET /sessions/{id}/recording` et, pour VNC/RDP, `GET /sessions/{id}/recording/video/events`.
  Chaque lecture d'enregistrement est auditée côté serveur ; aucun succès n'est annoncé sans réponse
  de l'API, et un refus (401/403/404/503) est affiché tel quel.
- Aucune action simulée ne déclenche de fausse opération backend ; l'interface n'annonce jamais un
  succès avant une confirmation serveur (transfert : résultat inconnu sans accusé).

## Écrans (22)

| # | Écran | Route | Ce qui est pilotable |
| --- | --- | --- | --- |
| 1 | Sessions : liste et filtres | `#/sessions` | Recherche (utilisateur, cible, IP, `session_id`), filtres état/protocole/passerelle/latence/durée/fenêtre, colonnes durée, latence/FPS (« Indisponible » si non fourni), état, actions Observer / Prendre la main / Inspecter / Terminer |
| 2 | Sessions : tiroir d'inspection | `#/inspection` | En-tête monospace avec copie de l'identifiant, 5 onglets (Résumé & télémétrie, Contrôle & flux, Sécurité & politiques, Activité & audit, API réelle), identités duales, télémétrie et redirections effectives, pied d'action fixe, session précédente/suivante, terminer (confirmation) |
| 3 | Sessions : barre d'outils RDP | `#/barre-ecran` | HUD replié après 3 s, épingler, états de connexion explicites, panneaux Affichage (ajustement/plein écran)/Saisie/Redirections avec état effectif, métriques proxy ou « Indisponible », onglets d'écran, fermer/terminer |
| 4 | Sessions : supervision et shadowing | `#/supervision` | Observation (Shadow), contrôle partagé ou exclusif avec motif, ticket, durée et Step-Up MFA → consentement → intervention active, bannière persistante côté utilisateur, reprise du contrôle, refus/expiration/fin |
| 5 | Sessions : politiques presse-papiers | `#/presse-papiers` | Mode DLP (bidirectionnel, upload, download, désactivé), bascules par sens, autres contrôles DLP avec état effectif, sens bloqué + motif, envoi/copie simulés, bornes et historique |
| 6 | Sessions : transferts | `#/transferts` | Transfert animé qui ne prétend jamais une confirmation serveur, annulation, refus simulé, résultat inconnu |
| 7 | Sessions : replay | `#/replay` | Lecture/pause, vitesse 0,5× à 4×, timeline, saut par marqueur, segment absent signalé, recherche d'événements |
| 8 | Sécurité : demande de step-up MFA | `#/step-up-mfa` | Compte à rebours, code de démonstration `123456`, refus après 3 essais, expiration, TOTP ou FIDO2/WebAuthn |
| 9 | Sécurité : approbation de connexion | `#/approbation` | Approuver/Rejeter avec confirmation dans la carte, états 403/409/429/503 simulés |
| 10 | Pilotage : vue d'ensemble | `#/vue-ensemble` | 4 KPIs, courbe d'activité illustrée, charge des passerelles, flux d'événements critiques |
| 11 | Pilotage : inventaire des cibles & passerelles | `#/inventaire` | Filtres par famille et recherche, états, test de connectivité, mode maintenance, ouverture de session admin (motif, identité, durée, Step-Up) |
| 12 | Pilotage : utilisateurs & groupes | `#/utilisateurs` | Vues Utilisateurs / Groupes, quotas, matrice d'affectation, tiroir avec droits effectifs et sessions récentes |
| 13 | Pilotage : politiques & sécurité | `#/politiques` | Blocs MFA, DLP, shadowing, enregistrement, horaires/réseau ; simulateur d'évaluation explicatif ; table des règles |
| 14 | Pilotage : journal d'audit | `#/journal-audit` | Filtres période/type/acteur/résultat/cible, tableau UTC ISO 8601, détail structuré, filtre par corrélation, exports simulés |
| 15 | Portail : mes accès | `#/portail` | Reprise rapide, filtres (Tout/Favoris/Actifs/familles), cartes de cibles avec état et latence, favoris locaux, activité récente |
| 16 | Compte : profil & WebAuthn | `#/profil` | Identité, disponibilité, déconnexion SSO confirmée, préférences RDP, clés MFA, assistant WebAuthn en 4 étapes |
| 17 | Sessions : Nexus SSH | `#/nexus-ssh` | Hub SSH (dossiers, épinglés, recherche, grille/liste, connexion rapide, nouvel hôte, trousseau de clés, ssh-agent), terminal multiplexé (onglets, split, broadcast, snippets, tunnels), SFTP et commandes simulées |
| 18 | Sessions : Nexus RDP | `#/nexus-rdp` | Hub RDP (dossiers, épinglés, recherche, adresse ad hoc, tunnels, réveil, identifiants), session avec HUD (télémétrie, plein écran, clavier, presse-papiers, fichiers distants, redirections, reconnexion) |
| 19 | Portail : demandes d’accès | `#/demandes-acces` | Formulaire avec ressource du catalogue, durée, ticket, justification obligatoire, validation locale et historique de demandes simulé ; aucune soumission backend |

Les écrans 20 à 22 couvrent les chantiers TEN-01, TEN-02 et OPS-01 (voir ci-dessus). Les écrans 17 et 18 sont les maquettes Nexus SSH et Nexus RDP, portées depuis les prototypes
autonomes `web/nexus-ssh-prototype` et `web/nexus-rdp-prototype` (supprimés du dépôt) vers le design
system Atelier : mêmes parcours et données simulées, sans Tailwind ni `lucide-react`, thèmes clair et
sombre. Comme le reste de la maquette, leurs actions restent fictives et ne touchent aucun service.

## Direction visuelle — « Atelier »

Identité et design system **propres à la maquette**, sans dépendance à `@openbastion/ui`,
`@openbastion/design-tokens` ni `@openbastion/icons` (aucun paquet partagé, aucun Tailwind) :

- **Palette** : charte graphique du produit (ADR-0194) — clair « navy / blue » (fond `#F4F7FB`,
  surface `#FFFFFF`, bordure `#E2E8F0`, texte `#0B1F3B`, accent `#0B5ED7`) et sombre « minuit / cyan »
  (fond `#0B1726`, surface `#101F32`, surface secondaire `#162A42`, bordure `#26405E`, texte
  `#EAF2FC`, accent `#00D1FF`). Jetons sémantiques dans `src/design/tokens.css` (`--bg`, `--surface`,
  `--ink`, `--accent`, `--ok`, `--warn`, `--danger`, `--info`, rayons, ombres, durées).
- **Typographie** : Inter pour l'interface, IBM Plex Mono pour les identifiants, hôtes, ports,
  tickets et commandes ; fontes embarquées dans `src/design/fonts/` (OFL 1.1). Chiffres de chapitre
  `01`–`18`.
- **Navigation repensée** : rail « sommaire » numéroté et groupé (Parcours — Sessions / Sécurité,
  Pilotage — Admin UI, Portail & compte), tiroir plein écran sous 1100 px, barre supérieure avec fil
  d'ariane, thème et densité, et lien « chapitre précédent / suivant » en pied de page. Routes par
  ancre (`#/…`), partageables.
- **Primitives** : `src/design/ui.tsx` (Button, Badge, Callout, champs, Switch, Surface, TabList,
  Progress, Modal natif `<dialog>` pour modale, tiroir et alerte) et `src/design/icons.tsx`.
- **Micro-animations** : entrée d'écran, apparition échelonnée des panneaux, point « en direct »
  pulsé, barre de progression animée, transitions de boutons et de dialogues. Tout est neutralisé
  sous `prefers-reduced-motion`.
- **Accessibilité** : lien d'évitement, focus visible, dialogues natifs (piège de focus et `Échap`),
  onglets au clavier (flèches, Origine/Fin), libellés associés, `aria-current`, `role="status"`.

Les feuilles sont chargées dans l'ordre par `src/styles.css` : `design/tokens.css`,
`design/base.css`, `design/components.css`, `design/screens.css`, puis les feuilles dédiées
`design/nexus-ssh.css` et `design/nexus-rdp.css`.

## Lancer

Dans le sandbox Base44 (voir `deploy/base44/docker-compose.yml`, service `ui-prototype`) :

```sh
docker compose -f deploy/base44/docker-compose.yml up -d web ui-prototype
```

- Entrée unique de la prévisualisation : `http://localhost:3000/prototype/` (relais Vite de l'Admin UI).
- Port propre du projet : `http://localhost:3100/prototype/` (`http://localhost:3100/` redirige).
- `BASE44_PREVIEW_MODE=1` est le seul drapeau qui change la configuration Vite (base `/prototype/`,
  hôtes autorisés et relais des chemins `/auth`, `/sessions`, `/vault` vers la Gateway pour l'onglet
  « API réelle ») ; sans lui, le comportement est la configuration d'origine.
- Comptes de démonstration du sandbox : `operator` (session et compte cibles, pas les
  enregistrements) et `auditor` (enregistrements et événements vidéo, pas la session) — voir
  `deploy/base44/seed.sh`.

Hors sandbox :

```sh
npm ci
npm run dev      # http://localhost:3100/
npm run build    # vérification de types puis dist/
```

## Inspection aux résolutions

Mise en page vérifiée à 1440 × 900, 1280 × 800, 768 × 1024, 375 × 812 et 320 px de large (aucun
défilement horizontal). Sous 760 px, la liste des sessions passe en cartes ; le tiroir devient plein
écran ; les formulaires et le HUD passent en colonne. Thèmes clair et sombre, densité compacte et
confortable, 0 erreur console.

## Gouvernance Multi-Tenant et readiness — chantiers TEN-01 / TEN-02 / OPS-01

Trois parcours de cadrage ont été ajoutés à l'Atelier, sans modifier les applications de production ni les contrats API :

- **Modèle Multi-Tenant** (`#/multi-tenant`) : objets tenant / membership / principal, cycle de vie du contexte, matrice des rôles Global Admin / Tenant Admin / Operator / Auditor / Requester / Approver et décisions restant à formaliser. Aucun sélecteur de tenant ni changement de contexte n'est simulé.
- **Isolation inter-tenant** (`#/isolation-tenant`) : simulateur local de décisions sur sessions, secrets, audit, approbations et replay ; cas de contexte absent/expiré/invalide ; matrice de tests négatifs à exécuter côté services. Les résultats ne prouvent pas l'isolation réelle.
- **Readiness Shadow / Takeover** (`#/readiness-shadow-takeover`) : checklist de prérequis, exercices de défaillance et matrice des preuves RDP/VNC réelles pour ADR-0205/0206. Les cases sont une revue locale et ne constituent pas une preuve ; les flags restent désactivés et les modes Shared/Exclusive indisponibles.

Ces vues sont des supports de conception et de validation UX. Elles ne créent pas de tenant, n'accordent aucun droit, ne font aucune requête réseau et ne peuvent pas lever un blocage de mise en service. Les critères de production restent ceux du [backlog Lot 5](../../docs/ui/proposition-ui-ux/phase-5-lot-5-backlog.md). Le détail de l'incrément est décrit dans le [rapport Phase 6 — TEN-01 / TEN-02 / OPS-01](../../docs/ui/proposition-ui-ux/phase-6-tenancy-isolation-ops-prototype.md).

## Cycle de vie

Supprimé, ou conservé hors des images de production, une fois les parcours validés par le
propriétaire (ADR-0195). Il ne fait partie ni de `make ui-test`, ni de `make ui-build`, ni des
contrats publics.

## Validation UX — Phase 5, Lot 1

Les cinq parcours issus de la revue Phase 4 (sessions, inspection, audit, demandes d'accès et approbations) ont été contrôlés dans Chromium aux largeurs 1440, 1280, 768, 375 et 320 px. Les 25 combinaisons ne présentent pas de débordement horizontal. Le détail de l'Audit Explorer a également été testé avec un identifiant de corrélation non segmentable de 160 caractères. Voir [`docs/ui/proposition-ui-ux/phase-5-lot-1-validation.md`](../../docs/ui/proposition-ui-ux/phase-5-lot-1-validation.md) pour le protocole et les résultats détaillés.

## Variantes responsive — Phase 5, Lot 2

Le prototype distingue désormais les familles de viewport au-delà du simple contrôle de débordement :

- **Desktop (≥ 1100 px)** : rail de navigation persistant, tableaux détaillés et surfaces larges.
- **Tablette (760–1099 px)** : navigation en tiroir, contenu resserré et filtres sur deux colonnes.
- **Mobile large / petite tablette (521–759 px)** : navigation en tiroir, cartes de sessions et d'audit, formulaires et décisions réorganisés.
- **Mobile (≤ 520 px)** : filtres en une colonne, actions empilées, onglets d'inspection sur une rangée défilante localement.
- **Très petit mobile (≤ 380 px)** : marges et modales resserrées, pied de modale et navigation de chapitre en colonne.

L'Audit Explorer présente un tableau sur desktop/tablette et des cartes d'événements sélectionnables sur mobile. Les deux vues partagent les mêmes filtres, sélection et détail ; le tableau n'est pas simplement réduit à une largeur illisible. Le rapport [`phase-5-lot-2-responsive.md`](../../docs/ui/proposition-ui-ux/phase-5-lot-2-responsive.md) décrit les choix et la matrice de vérification.

## Interactions et workflows — Phase 5, Lot 3

Le Lot 3 ajoute des transitions explicites et des retours vérifiables aux parcours du prototype :

- **Sessions** : états de relecture locale, confirmation de fin de session, feedback global après fermeture du tiroir ; les états de verrouillage/fin sont locaux et ne prétendent pas interrompre un flux réel.
- **Inspection / shadowing** : observation uniquement en lecture seule. La prise en main partagée/exclusive reste désactivée tant que les prérequis ADR-0206 (canal d'entrée RDP/VNC, attribution des entrées/enregistrements aux identités réelles, bandeau persistant et consentement explicite, restitution E2E) ne sont pas validés. Le step-up et les choix de consentement sont explicitement simulés.
- **Demandes d'accès** : saisie, revue, confirmation d'un brouillon local, modification/réinitialisation et détail de l'historique fictif.
- **Approbations** : confirmation obligatoire, motif de rejet, historique local, et scénarios 403/409/429/503 sans mutation trompeuse de l'état serveur.
- **Audit** : sélection cohérente avec les filtres, masquage du détail hors filtre, copie avec fallback explicite et export annoncé comme simulé sans fichier.

Le rapport [`phase-5-lot-3-interactions.md`](../../docs/ui/proposition-ui-ux/phase-5-lot-3-interactions.md) décrit les états, garde-fous et vérifications automatisées Chromium.

## Accessibilité et UX de sécurité — Phase 5, Lot 4

La navigation mobile est modale au clavier : focus initial, boucle `Tab` / `Maj+Tab`, fermeture `Échap` et restitution du focus. Le titre du document suit la route ; les commandes de prise en main restent désactivées et leur motif ADR-0206 est annoncé aux technologies d'assistance. Les états désactivés sont plus lisibles et `prefers-reduced-motion` reste pris en charge. La validation Chromium a réussi 20 assertions, dont les dialogues natifs. Voir [`phase-5-lot-4-accessibilite-securite.md`](../../docs/ui/proposition-ui-ux/phase-5-lot-4-accessibilite-securite.md) pour les résultats et limites.

## Phase 5 — synthèse et backlog de production (Lot 5)

La Phase 5 du prototype est clôturée. Le prototype reste une référence de parcours et d'interactions, pas la source de vérité fonctionnelle. La synthèse cartographie les écrans Admin UI/User Portal déjà livrés, les contrats existants et les limites de mise en service ADR-0205/0206. Le backlog priorise le modèle Multi-Tenant et l'isolation inter-tenant avant toute interface de sélection du tenant. Voir [`synthèse Lot 5`](../../docs/ui/proposition-ui-ux/phase-5-lot-5-synthese.md) et [`backlog d'implémentation`](../../docs/ui/proposition-ui-ux/phase-5-lot-5-backlog.md).

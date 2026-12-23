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

## Écrans (9)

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

## Direction visuelle — « Atelier »

Identité et design system **propres à la maquette**, sans dépendance à `@openbastion/ui`,
`@openbastion/design-tokens` ni `@openbastion/icons` (aucun paquet partagé, aucun Tailwind) :

- **Palette** : papier chaud, encre et cuivre en thème clair ; ardoise de minuit et ambre en thème
  sombre. Jetons sémantiques dans `src/design/tokens.css` (`--bg`, `--surface`, `--ink`, `--accent`,
  `--ok`, `--warn`, `--danger`, `--info`, rayons, ombres, durées).
- **Typographie** : titres serif (pile système), texte sans-serif, données et identifiants en
  monospace tabulaire ; chiffres de chapitre `01`–`09`.
- **Navigation repensée** : rail « sommaire » numéroté et groupé (Parcours — Sessions / Sécurité),
  tiroir plein écran sous 1100 px, barre supérieure avec fil d'ariane, thème et densité, et lien
  « chapitre précédent / suivant » en pied de page. Routes par ancre (`#/…`), partageables.
- **Primitives** : `src/design/ui.tsx` (Button, Badge, Callout, champs, Switch, Surface, TabList,
  Progress, Modal natif `<dialog>` pour modale, tiroir et alerte) et `src/design/icons.tsx`.
- **Micro-animations** : entrée d'écran, apparition échelonnée des panneaux, point « en direct »
  pulsé, barre de progression animée, transitions de boutons et de dialogues. Tout est neutralisé
  sous `prefers-reduced-motion`.
- **Accessibilité** : lien d'évitement, focus visible, dialogues natifs (piège de focus et `Échap`),
  onglets au clavier (flèches, Origine/Fin), libellés associés, `aria-current`, `role="status"`.

Les feuilles sont chargées dans l'ordre par `src/styles.css` : `design/tokens.css`,
`design/base.css`, `design/components.css`, `design/screens.css`.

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

## Cycle de vie

Supprimé, ou conservé hors des images de production, une fois les parcours validés par le
propriétaire (ADR-0195). Il ne fait partie ni de `make ui-test`, ni de `make ui-build`, ni des
contrats publics.

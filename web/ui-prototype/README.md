# Maquette interactive de l'Admin UI (ADR-0195)

Prototype navigable pour valider les parcours sensibles **avant** toute implémentation définitive :
sessions, tiroir d'inspection, barre d'outils RDP, supervision/shadowing, presse-papiers,
transferts, replay, step-up MFA, approbation de connexion.

- **Jamais livré en production** (ADR-0195) : aucune image ne l'embarque, la Gateway ne le sert pas.
- **Aucun appel réseau, aucun jeton, aucune donnée réelle** : toutes les fixtures sont isolées dans
  `src/fixtures/` et un bandeau « Données simulées » est présent sur chaque écran.
- Aucune action simulée ne déclenche de fausse opération backend ; l'interface n'annonce jamais un
  succès avant une confirmation serveur (transfert : résultat inconnu sans accusé).

## Écrans (9)

| # | Écran | Route | Ce qui est pilotable |
| --- | --- | --- | --- |
| 1 | Sessions : liste et filtres | `#/sessions` | Filtres protocole/texte/fenêtre, actualisation datée, `Entrée` ou « Inspecter » |
| 2 | Sessions : tiroir d'inspection | `#/inspection` | Ouverture/fermeture (`Échap`, bouton), 4 onglets, session précédente/suivante, terminer (confirmation) |
| 3 | Sessions : barre d'outils RDP | `#/barre-ecran` | HUD replié après 3 s, épingler, panneaux Affichage/Saisie/Presse-papiers, onglets d'écran, fermer/terminer |
| 4 | Sessions : supervision et shadowing | `#/supervision` | Step-up MFA → attente de consentement → observation / refusée / expirée / fin ; prise en main indisponible |
| 5 | Sessions : politiques presse-papiers | `#/presse-papiers` | Bascules par sens, sens bloqué + motif, envoi/copie simulés, bornes et historique |
| 6 | Sessions : transferts | `#/transferts` | Transfert animé qui ne prétend jamais une confirmation serveur, refus simulé |
| 7 | Sessions : replay | `#/replay` | Lecture/pause, timeline, saut par marqueur, recherche d'événements |
| 8 | Sécurité : demande de step-up MFA | `#/step-up-mfa` | Compte à rebours, code de démonstration `123456`, refus après 3 essais, expiration |
| 9 | Sécurité : approbation de connexion | `#/approbation` | Approuver/Rejeter avec confirmation dans la carte, états 403/409/429/503 simulés |

## Direction visuelle

Tokens et styles de `@openbastion/design-tokens` (même ordre de feuilles que l'Admin UI), icônes et
composants de `@openbastion/icons` et `@openbastion/ui` (shell, navigation, primitives). Thème
clair/sombre et densité compacte/confortable basculent dans l'en-tête. Navigation clavier, focus
visible, `prefers-reduced-motion` respecté (transfert, HUD).

## Lancer

Dans le sandbox Base44 (voir `deploy/base44/docker-compose.yml`, service `ui-prototype`) :

```sh
docker compose -f deploy/base44/docker-compose.yml up -d web ui-prototype
```

- Entrée unique de la prévisualisation : `http://localhost:3000/prototype/` (relais Vite de l'Admin UI).
- Port propre du projet : `http://localhost:3100/prototype/` (`http://localhost:3100/` redirige).
- `BASE44_PREVIEW_MODE=1` est le seul drapeau qui change la configuration Vite (base `/prototype/` et
  hôtes autorisés) ; sans lui, le comportement est la configuration d'origine.

Hors sandbox :

```sh
(cd ../packages/icons && npm ci && npm run build)
npm ci
npm run dev      # http://localhost:3100/
npm run build    # vérification de types puis dist/
```

## Inspection aux résolutions

Mise en page vérifiée à 1440 × 900, 768 × 1024, 375 × 812 et 320 px de large (aucun défilement
horizontal). Les tableaux défilent dans leur propre conteneur ; les formulaires et le HUD passent
en colonne sous 760 px.

## Cycle de vie

Supprimé, ou conservé hors des images de production, une fois les parcours validés par le
propriétaire (ADR-0195). Il ne fait partie ni de `make ui-test`, ni de `make ui-build`, ni des
contrats publics.

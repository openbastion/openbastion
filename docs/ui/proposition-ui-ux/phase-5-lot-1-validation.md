# Phase 5 — Lot 1 : audit qualité des parcours UX

**Statut : validé — 27 décembre 2026**

**Périmètre :** prototype `web/ui-prototype/` uniquement. Aucun changement dans l'Admin UI ou le User Portal de production, aucun contrat API modifié.

## Parcours contrôlés

| Parcours | Route prototype | Résultat |
| --- | --- | --- |
| Sessions en direct | `#/sessions` | Conforme sur les 5 largeurs testées |
| Inspection et replay / tiroir d'inspection | `#/inspection` | Conforme sur les 5 largeurs testées |
| Audit Explorer | `#/journal-audit` | Conforme après correction du débordement à 320 px |
| Demandes d'accès | `#/demandes-acces` | Écran dédié ajouté ; formulaire local validé |
| Approval Inbox | `#/approbation` | Conforme sur les 5 largeurs testées |

## Méthode de validation responsive

Tests exécutés dans Chromium Headless 154 sur des viewports réels de **1440, 1280, 768, 375 et 320 px**. Les cinq parcours ont été chargés dans le navigateur à chacune des largeurs, soit 25 combinaisons. Le test compare `document.documentElement.scrollWidth` à `window.innerWidth` afin de détecter un débordement horizontal de page.

**Résultat : 25/25 combinaisons sans débordement horizontal de page.** Les largeurs document inférieures de 15 px au viewport sur certains résultats correspondent à la largeur de la barre de défilement verticale ; elles ne constituent pas un débordement.

### Audit Explorer — cas limite

Le champ de corrélation du détail a été remplacé dans le navigateur par une valeur artificielle non segmentable de 165 caractères (`corr-` + 160 caractères). Résultats :

| Viewport | Largeur du champ | Débordement de page | Tableau |
| ---: | ---: | --- | --- |
| 1440 px | 763 px | Non | Sans défilement nécessaire |
| 1280 px | 649 px | Non | Défilement horizontal interne |
| 768 px | 492 px | Non | Défilement horizontal interne |
| 375 px | 283 px | Non | Défilement horizontal interne |
| 320 px | 228 px | Non | Défilement horizontal interne |

Le test à 320 px a révélé un débordement de 10 px provoqué par le bouton « Voir tous les événements de cette corrélation », dont le libellé restait sur une seule ligne. Le bouton accepte désormais le retour à la ligne sur les très petits écrans. Les contraintes `min-width: 0` sur les éléments de l'en-tête et du contenu évitent également qu'un enfant flex réintroduise une largeur intrinsèque excessive. Le tableau conserve son défilement horizontal dans son conteneur dédié ; la page, elle, ne défile pas horizontalement.

## Demandes d'accès — contrôle fonctionnel

- Sélection d'une ressource du catalogue et d'une durée.
- Champ de ticket facultatif dans la maquette.
- Justification obligatoire, avec minimum de 12 caractères et maximum de 1 000.
- Labels associés aux champs et annonce de résultat via `role="status"`.
- Soumission simulée testée dans Chromium avec une justification valide : le formulaire affiche « Demande de démonstration préparée » et précise qu'aucune requête n'a été envoyée au serveur.
- Aucun accès n'est accordé ; aucune donnée n'est persistée et aucune API de création n'est appelée par cet écran.

L'historique affiché reste une fixture de démonstration. Les contrôles d'éligibilité, de politique, de ticket, d'approbation, de durée et d'autorisation devront être appliqués côté serveur dans le produit réel.

## Modifications du prototype

- `web/ui-prototype/src/screens/AccessRequestsScreen.tsx` : écran dédié de demande d'accès.
- `web/ui-prototype/src/routes.ts` et `src/App.tsx` : route et branchement de l'écran.
- `web/ui-prototype/src/design/screens.css` : adaptation responsive du formulaire et correction du débordement de l'Audit Explorer.
- `web/ui-prototype/README.md` : inventaire mis à jour à 19 écrans.

## Vérifications techniques

- `npm ci` : 27 paquets installés ; audit npm sans vulnérabilité signalée.
- `npm run build` : TypeScript et Vite réussis.
- `git diff --check` : réussi.
- Aucun paquet ajouté ; aucun fichier de production ni contrat API modifié.

## Limites et décision

Cette validation couvre le rendu responsive, les débordements horizontaux, le cas limite d'identifiant d'audit et la soumission locale du nouveau formulaire. Elle ne constitue pas un audit WCAG complet, un test de navigateur mobile natif, ni une validation d'intégration backend. Les données restent fictives et les actions de la maquette ne doivent pas être interprétées comme des opérations réelles.

**Décision : Lot 1 terminé.** Les cinq parcours sont techniquement validés sur la matrice responsive retenue. Les deux écarts identifiés (absence de l'écran Access Requests et débordement Audit Explorer à 320 px) sont corrigés dans le prototype.

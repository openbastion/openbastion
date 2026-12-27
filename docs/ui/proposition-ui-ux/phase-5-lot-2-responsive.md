# Phase 5 — Lot 2 : variantes responsive et harmonisation des parcours

**Statut : terminé — 27 décembre 2026**

**Périmètre :** prototype `web/ui-prototype/` uniquement. Aucun changement dans l'Admin UI ou le User Portal de production, aucun contrat API modifié, aucune dépendance ajoutée.

## Objectif

Passer d'une validation d'absence de débordement (Lot 1) à des variantes de présentation adaptées aux familles d'écrans. Les parcours Admin UI (Sessions, Inspection, Audit Explorer, Approval Inbox) et User Portal (Demandes d'accès) restent distincts ; les composants et fixtures du prototype ne deviennent pas des contrats de production.

## Variantes de viewport

| Famille | Largeur CSS | Comportement |
| --- | ---: | --- |
| Desktop | ≥ 1100 px | Rail persistant, tables détaillées, surfaces larges |
| Tablette | 760–1099 px | Navigation en tiroir, contenu resserré, filtres sur deux colonnes |
| Mobile large / petite tablette | 521–759 px | Cartes de sessions et d'audit, filtres sur deux colonnes, décisions et formulaires réorganisés |
| Mobile | ≤ 520 px | Filtres en une colonne, actions adaptées au toucher, onglets d'inspection défilants localement |
| Très petit mobile | ≤ 380 px | Marges et modales resserrées, pieds de modale et navigation de chapitre en colonne |

## Adaptations par parcours

### Sessions en direct — Admin UI

- La table desktop reste la vue de référence sur grand écran.
- La liste compacte existante reste utilisée sur mobile ; les actions sont réorganisées en grille et l'action d'inspection occupe la largeur disponible.
- Les filtres passent de plusieurs colonnes à deux colonnes sur tablette/mobile large, puis à une colonne sur téléphone.

### Inspection et replay — Admin UI

- Les cinq onglets d'inspection restent sur une seule rangée sur petit écran.
- Le défilement horizontal est confiné à la barre d'onglets et utilise le scroll-snap ; la page ne s'élargit pas.
- La zone de copie et de pagination se répartit sur la largeur disponible ; les pieds de modale passent en colonne sous 380 px.

### Audit Explorer — Admin UI

- Le tableau complet reste affiché à partir de 760 px.
- Sous 760 px, le tableau large est remplacé par une liste de cartes sélectionnables présentant horodatage, type, acteur, cible, IP source, résultat et corrélation.
- Les cartes utilisent le même état de sélection que le tableau ; le panneau de détail et le filtre par corrélation restent communs.
- Les filtres et les valeurs longues conservent leurs contraintes de largeur.

### Demandes d'accès — User Portal

- Les champs durée et ticket passent en colonne unique sur téléphone.
- Le bouton de préparation occupe la largeur disponible sur les écrans étroits.
- Les éléments d'historique empilent leurs informations et leur action Détails.
- La soumission reste strictement locale et n'accorde aucun accès.

### Approval Inbox — Admin UI

- L'en-tête et les badges de chaque demande s'empilent sur mobile.
- La zone de confirmation réorganise ses actions en grille puis en colonne sur téléphone.
- Les libellés longs peuvent revenir à la ligne au lieu d'imposer une largeur minimale.

## Vérification

Chromium Headless, avec émulation des largeurs CSS via le protocole DevTools :

| Viewport | Sessions | Inspection | Audit | Demandes | Approbations |
| ---: | --- | --- | --- | --- | --- |
| 1440 px | OK | OK | OK | OK | OK |
| 1280 px | OK | OK | OK | OK | OK |
| 768 px | OK | OK | OK | OK | OK |
| 375 px | OK | OK | OK | OK | OK |
| 320 px | OK | OK | OK | OK | OK |

**Résultat : 25/25 chargements sans débordement horizontal au niveau de la page.** La largeur `documentElement.scrollWidth` est inférieure de 15 px au viewport sur ces mesures, ce qui correspond à la barre de défilement verticale ; aucun contenu ne dépasse le viewport. Les tableaux conservent leur défilement interne lorsque leur vue desktop est active.

La visibilité des variantes Audit a également été vérifiée : table visible à 768 px et au-dessus, cartes visibles à 375 et 320 px.

Vérifications techniques :

- `npm ci` : 27 paquets installés, 0 vulnérabilité signalée.
- `npm run build` : TypeScript et Vite réussis.
- `git diff --check` : réussi.
- Aucun paquet ajouté et aucune API modifiée.

## Limites

Cette passe valide les adaptations de mise en page et les routes dans Chromium émulé. Elle ne constitue pas un test sur appareils mobiles physiques, un audit WCAG complet, une validation de lecteur d'écran, ni une validation d'intégration backend. Les données et actions du prototype restent simulées ; le comportement réel dépendra des contrats et autorisations serveur.

**Décision : Lot 2 terminé.** Les cinq parcours disposent de variantes responsive différenciées et la matrice retenue ne présente pas de débordement horizontal de page.

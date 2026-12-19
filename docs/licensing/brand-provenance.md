# Provenance des fichiers de marque

Fichiers concernés : `web/packages/design-tokens/brand/` ([règles d'usage](../../web/packages/design-tokens/brand/README.md), [ADR-0216](../adr/0216-les-fichiers-de-marque-et-les-icones-des-applications-viennent-du-paquet-de-tokens.md)).

| Élément | Origine | Licence |
|---|---|---|
| Symbole (bouclier coché sur tuile) et ses variantes, icônes d'onglet et d'écran d'accueil, copie publiée par `@openbastion/icons` (`assets/logo/`) | Création du projet ; tracés repris d'`AppBrandMark` (`web/packages/ui/src/shell/AppBrandMark.tsx`) | AGPL-3.0-only, comme le dépôt |
| Nom « OpenBastion » des logotypes (`openbastion-lockup*.svg`, `openbastion-stacked*.svg`) | Composé en Inter 4.1, graisse 650 (police variable `InterVariable.woff2` du paquet de tokens), puis converti en tracés | Contours dérivés d'Inter : SIL Open Font License 1.1, voir `THIRD_PARTY_NOTICES.md` (section Inter) |
| Couleurs | Palette de la charte, `web/packages/design-tokens/foundation.css` (ADR-0194) | — |

- Aucun fichier de police, aucune image matricielle tierce et aucun élément d'une autre marque n'est inclus.
- L'OFL 1.1 autorise l'usage d'une police dans un logo et la diffusion de contours qui en dérivent. Elle ne s'applique pas au document produit, qui n'est pas une « Font Software » modifiée.
- Les rendus `favicon.ico` (16, 32 et 48 px) et `apple-touch-icon.png` (180 px) sont générés depuis les SVG du projet.
- Le nom et le logo désignent le projet OpenBastion. La licence du code ne donne aucun droit sur la marque au-delà de la désignation du projet.

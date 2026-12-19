# Fichiers de marque OpenBastion

La marque du produit est le **bouclier coché sur tuile d'accent** que montrent la barre latérale, l'en-tête et la carte de connexion des deux applications (`AppBrandMark`, `web/packages/ui/src/shell/AppBrandMark.tsx`). Ce dossier en donne les fichiers pour tout ce qui n'est pas l'interface : README, documentation, présentations, icônes d'onglet ([ADR-0216](../../../../docs/adr/0216-les-fichiers-de-marque-et-les-icones-des-applications-viennent-du-paquet-de-tokens.md)).

Les tracés du bouclier et de la coche sont **ceux d'`AppBrandMark`**, à l'identique : `web/admin-ui/src/app/app-icons.test.ts` refuse un fichier dont les tracés divergent, ou qui porte une couleur hors de la charte (`foundation.css`).

## Fichiers

| Fichier | Contenu | Fond prévu |
|---|---|---|
| `openbastion-symbol.svg` | Symbole : tuile bleue `#0B5ED7`, bouclier blanc | Clair ou sombre |
| `openbastion-symbol-dark.svg` | Symbole : tuile cyan `#00D1FF`, bouclier navy | Sombre |
| `openbastion-symbol-small.svg` | Symbole redessiné pour 16 à 32 px : trait épaissi (2,5 au lieu de 1,9), tuile plus arrondie | Clair ou sombre |
| `openbastion-mark.svg` | Bouclier seul, trait navy `#0B1F3B`, sans tuile | Clair |
| `openbastion-mark-white.svg` | Bouclier seul, trait blanc | Sombre ou photo |
| `openbastion-lockup.svg` | Logotype horizontal : symbole + « OpenBastion » navy | Clair |
| `openbastion-lockup-dark.svg` | Logotype horizontal : symbole cyan + texte `#EAF2FC` | Sombre (`#0B1726`, navy) |
| `openbastion-lockup-white.svg` | Logotype horizontal blanc, coche en bleu de tuile | Bleu `#0B5ED7` ou photo |
| `openbastion-stacked*.svg` | Logotype empilé (symbole au-dessus du nom), mêmes trois variantes | Idem |
| `app-icons/favicon.svg` | Icône d'onglet (copie du symbole petite taille) | — |
| `app-icons/favicon.ico` | Icône d'onglet 16, 32 et 48 px | — |
| `app-icons/apple-touch-icon.png` | Icône d'écran d'accueil 180 × 180 px | — |

`@openbastion/icons` publie le symbole clair et le symbole sombre sous `assets/logo/{light,dark}/openbastion-symbol.svg` : ce sont des copies de `openbastion-symbol{,-dark}.svg`, avec `width` et `height` à 512, et le même test les contrôle.

`app-icons/` est le `publicDir` de Vite de l'Admin UI et du User Portal : ses fichiers sont copiés tels quels à la racine de `dist/` et servis par la Gateway sous `/ui/` et `/portal/`. Pas de manifeste web : la politique de la Gateway n'a pas de `manifest-src`, et elle n'est pas assouplie pour lui.

## Règles d'usage

- **Zone de protection** : autour du symbole ou du logotype, un vide égal au quart de la hauteur de la tuile (64 sur une tuile de 256). Rien n'y entre : texte, bord de page, autre logo.
- **Tailles minimales** : symbole 16 px (avec `openbastion-symbol-small.svg` en dessous de 48 px) ; logotype horizontal 120 px de large ; logotype empilé 64 px de large. En dessous, le symbole seul.
- **Fonds** : la variante claire sur fond clair, `-dark` sur les fonds sombres de la charte, `-white` sur le bleu de la marque ou une photo. Contraste du nom sur son fond : 4,5:1 au moins.
- **Ne pas** : recolorer hors des variantes ci-dessus, déformer ou incliner, ajouter ombre, contour, dégradé ou effet, changer les proportions entre symbole et nom, recomposer le nom avec une autre police, poser la variante claire sur un fond chargé.

## Provenance et licence

- Le symbole est une création du projet, distribuée sous AGPL-3.0-only comme le reste du dépôt.
- Le nom « OpenBastion » des logotypes est composé en **Inter** (graisse 650) puis **converti en tracés** : aucun fichier de police n'est embarqué. Inter est sous SIL Open Font License 1.1, qui autorise cet usage ; source et texte de licence : `THIRD_PARTY_NOTICES.md` (section Inter) et `docs/licensing/brand-provenance.md`.
- Les fichiers sont produits par un script qui n'est pas dans le dépôt : à chaque changement du symbole dans `AppBrandMark.tsx`, ils doivent être refaits (le test cité plus haut le signale).
- Le nom et le logo désignent le projet OpenBastion. La licence du code ne donne aucun droit sur la marque au-delà de la désignation du projet.

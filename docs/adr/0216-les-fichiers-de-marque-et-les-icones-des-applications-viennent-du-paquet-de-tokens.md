# ADR-0216 — Les fichiers de marque et les icônes des applications viennent du paquet de tokens

**Statut** `Accepté` · 19 décembre 2026, à la demande du propriétaire le même jour : « On garde le logo actuel », puis « Met à jour le logo du dépôt principal » (logo du README, favicon des deux applications, dossier des fichiers de marque, suppression du doublon `BrandMark`).

**Contexte** — La marque que montrent les deux applications est le bouclier coché sur tuile d'accent d'`AppBrandMark` (`web/packages/ui/src/shell/AppBrandMark.tsx`). Elle n'existait nulle part ailleurs :

- l'Admin UI et le User Portal n'avaient pas d'icône d'onglet : leur `index.html` n'en déclare aucune, et le navigateur demandait `/favicon.ico` à la racine, hors de `/ui/` et `/portal/` ;
- le README du dépôt s'ouvrait sur un titre sans logo ;
- aucun fichier SVG de la marque n'existait pour un usage hors interface (documentation, présentation, site) ;
- l'Admin UI gardait une copie du composant (`web/admin-ui/src/shared/BrandMark.tsx`), aux tracés identiques, passée explicitement à `AppSidebarBrand` alors que celui-ci affiche `AppBrandMark` par défaut ;
- le symbole de la planche Figma (`web/packages/icons/assets/logo/`, bouclier en couches et cadenas) n'est utilisé par aucune application.

Le site de documentation (`openbastion.github.io`) a déjà décliné cette marque en fichiers. Les contraintes en jeu : la politique stricte de la Gateway (ADR-0036, `img-src 'self' data:`, pas de `manifest-src`), les deux applications qui ne s'importent jamais l'une l'autre (ADR-0075), le paquet de tokens source canonique de la charte, avec ses polices (ADR-0194), et la provenance de tout actif importé (politique de licence).

**Décision**

1. **Les fichiers de marque vivent dans `web/packages/design-tokens/brand/`**, à côté des polices de la charte : symbole (clair, sombre, petite taille), bouclier seul (navy, blanc), logotypes horizontal et empilé (clair, sombre, blanc). Leur `README.md` donne les règles d'usage : zone de protection, tailles minimales, fonds, interdits. Il donne aussi la provenance.
2. **Le dessin est celui d'`AppBrandMark`**, à l'identique : chaque SVG commence par ses deux tracés (bouclier, coche), et n'emploie que des couleurs de `foundation.css` (`#0B5ED7`, `#0B1F3B`, `#00D1FF`, `#EAF2FC`) et le blanc. Le nom « OpenBastion » est composé en Inter 650 converti en tracés : aucun `<text>`, aucune police embarquée, aucune image, aucun lien.
3. **Les icônes des applications sont `brand/app-icons/`** : `favicon.svg`, `favicon.ico` (16, 32 et 48 px) et `apple-touch-icon.png` (180 px). Ce dossier est le `publicDir` de Vite pour l'Admin UI et pour le User Portal. Vite copie les fichiers à la racine de `dist/` et préfixe les liens d'`index.html` par la base : `/ui/favicon.svg`, `/portal/favicon.svg`. La Gateway les sert comme fichiers, sous la même politique. Il n'y a qu'une source, et aucune application n'importe l'autre.
4. **Pas de manifeste web.** La politique de la Gateway n'a pas de `manifest-src` : un `site.webmanifest` serait bloqué. Il n'est pas ajouté, et la politique n'est pas assouplie pour lui.
5. **Le doublon `BrandMark` est supprimé** : l'Admin UI laisse `AppSidebarBrand` afficher `AppBrandMark`. Le rendu ne change pas : mêmes tracés, même classe, même `aria-hidden`.
6. **Le README du dépôt s'ouvre sur le logotype**, en variante claire ou sombre selon le thème GitHub (`<picture>` et `prefers-color-scheme`), servi depuis `brand/`.

**Conséquences**

- (+) Mesuré :
  - `web/admin-ui/src/app/app-icons.test.ts` (4 tests) vérifie :
    - qu'`index.html` déclare les trois icônes, sans manifeste ;
    - que `publicDir` est le dossier de marque et que chaque fichier référencé y existe ;
    - que les 12 SVG commencent par les tracés d'`AppBrandMark` ;
    - que leurs couleurs sont celles de `foundation.css` ;
    - que l'ICO est un vrai ICO et le PNG un PNG de 180 × 180.
  - `web/user-portal/src/app/app-icons.test.ts` (2 tests) fait de même pour le portail, sans importer l'Admin UI.
  - Contre-épreuves, toutes rouges : touch icon retirée, manifeste ajouté, tracé de la coche décalé de 0,1, couleur hors charte, `publicDir` changé.
  - Dans Chromium, sous la même politique, les trois icônes se chargent dans les deux applications : SVG, ICO 48 px, PNG 180 px.
  - `TestUI_TheAppIconsAreServedAsImagesUnderTheStrictPolicy` (Gateway) sert les vrais fichiers sous `/ui/` et `/portal/` et vérifie trois choses :
    - le type (`image/svg+xml`, `image/…`, `image/png`) ;
    - la politique stricte inchangée ;
    - jamais la page à la place de l'icône.
  - `make ui-test ui-build` passe. `dist/index.html` porte `href="/ui/favicon.svg"` et `href="/portal/favicon.svg"`.
- (−) Limites :
  - Les fichiers sont produits par un script hors dépôt. Si `AppBrandMark` change, les tests passent au rouge, mais il faut refaire les fichiers à la main.
  - Le symbole petite taille (`favicon.svg`) épaissit le trait (2,5 au lieu de 1,9) : c'est un dessin dérivé, pas une copie exacte du rendu à 36 px.
  - Le symbole de la planche Figma restait publié par `@openbastion/icons` (`./assets/*`) : voir la mise à jour ci-dessous.
  - Le README est lu sur GitHub. Un autre lecteur Markdown peut ignorer `<picture>` et n'afficher que la variante claire.
  - Le site de documentation garde sa propre copie des fichiers (`docs/public/brand/`), qu'il faut aligner à la main.
  - Choix réversible : retirer `publicDir`, les trois liens et le dossier rend l'état antérieur.

**Mise à jour du 19 décembre 2026** — À la demande du propriétaire (« Met à jour l'ancien symbole Figma du paquet d'icônes »), `@openbastion/icons` publie désormais la marque du produit sous ses chemins existants : `assets/logo/light/openbastion-symbol.svg` est le symbole clair (tuile bleue), `assets/logo/dark/openbastion-symbol.svg` le symbole sombre (tuile cyan). Ce sont des copies de `brand/openbastion-symbol{,-dark}.svg`, avec `width` et `height` à 512 comme les fichiers remplacés.

- Les chemins publiés ne changent pas, et aucun consommateur du dépôt ne lisait ces fichiers. Le dessin, en revanche, n'est plus celui de la planche.
- `web/admin-ui/src/app/app-icons.test.ts` les contrôle comme les fichiers de marque : les tracés d'`AppBrandMark`, et seulement les couleurs de la charte. Contre-épreuve : avec l'ancien symbole, deux tests sont rouges.
- `npm run audit:icons` : 282 fichiers, 0 erreur. L'avertissement « Similar geometry » entre les variantes claire et sombre existait déjà, comme pour chaque icône.

**Mise à jour du 19 décembre 2026, planches extraites** — À la demande du propriétaire, les 54 calques « Symbole » des 35 planches de `docs/ui/reference-screens/` portent eux aussi la marque du produit, à la place du symbole de la planche.

- Le remplacement est fait par `scripts/reference-screens-brand-mark.py`, qui est une étape de l'extraction (README des planches). La marque est centrée sur l'ancien dessin :
  - en couleur, la tuile bleue sur fond clair comme sur fond sombre, et la tuile cyan seulement pour l'exemple « Couleur · sombre » de la planche d'identité ;
  - en dessous de 48 px, le dessin petite taille ;
  - en mono, le bouclier seul, navy ou blanc.
- C'est le seul écart volontaire entre ces planches et le fichier Figma, qui garde l'ancien symbole. Le reste de chaque cadre est l'extraction Figma.
- `app-icons.test.ts` vérifie deux choses : chaque calque « Symbole » porte les tracés d'`AppBrandMark`, et aucun calque de l'ancien symbole ne reste. Contre-épreuves, toutes rouges : planche d'origine remise, tracé de la coche décalé.
- Le script est idempotent : une seconde passe ne change rien. L'emprise est calculée depuis les tracés ; elle s'écarte au plus de 0,0002 px de celle que mesure Chromium.

**Alternatives envisagées**

- **Un dossier `public/` par application** : deux copies des mêmes fichiers, qui divergeraient. Écarté.
- **Les fichiers sous `docs/brand/`** : ce dossier est copié par le site de documentation, où `/brand/` est déjà un chemin statique, et les applications n'ont pas à construire depuis `docs/`. Écarté.
- **Le paquet `@openbastion/icons`** : il porte les icônes d'interface et leur provenance Lucide, et sa sortie se construit (`tsup`). La marque relève de la charte, comme les polices. Écarté.
- **Un favicon en `data:` dans `index.html`** : la politique l'admet (`img-src data:`), mais pas pour l'ICO ni la touch icon, et la page n'aurait plus de source unique. Écarté.
- **Ajouter `manifest-src 'self'` pour une application installable** : élargit la politique pour un besoin que personne n'a exprimé. Écarté ; ce serait une décision à part.

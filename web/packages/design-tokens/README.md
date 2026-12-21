# @openbastion/design-tokens

Source CSS canonique de la charte OpenBastion Infrastructure (ADR-0073 et ADR-0075).

- Trois feuilles, chargées dans cet ordre par l'Admin UI et le User Portal (ADR-0167) :
  1. `foundation.css` : tokens primitifs et sémantiques, thèmes clair/sombre, défauts des éléments ;
  2. `primitives.css` : plus aucune classe `ob-*` ; seulement les règles qu'un utilitaire ne porte pas (descendants d'une primitive, couleurs forcées), sélectionnées par `[data-slot="…"]` ;
  3. l'entrée Tailwind de l'application (`src/app/tailwind.css`), à la place des primitives migrées ;
  4. `styles.css` : les motifs d'application et le shell, qui atteignent une primitive par `[data-slot="…"]`.
- Aucune règle morte : `web/admin-ui/src/shared/styles-dead-selectors.test.ts` (lancé par `make ui-test`) refuse dans `styles.css` et `primitives.css` tout sélecteur dont une classe n'est rendue par aucune source de l'Admin UI, du portail ou des packages partagés ; une classe composée (`` `state--${tone}` ``) est couverte par son préfixe (ADR-0167, famille 10). Retirer un composant retire aussi ses règles.
- Aucun stylesheet applicatif global parallèle ne doit être ajouté : les styles partagés sont centralisés ici ; le portail n'ajoute que ses utilitaires de mise en page, dans `web/user-portal/src/app/portal-classes.ts` (ADR-0167, famille 44).
- Les composants consomment les tokens sémantiques `--ob-color-*`, jamais les primitives.
- `tailwind.css` est le thème Tailwind (ADR-0166) : `@theme inline { --*: initial; … }`, chaque valeur un `var(--ob-…)`. Une application l'importe après `tailwindcss/utilities.css`, sans la préflight ni le thème de Tailwind ; `bg-red-500` n'y produit rien. Noms : couleurs par rôle (`surface`, `fg`, `accent`, `danger`, `login-*`…), espacements `1`…`12` et `mfa-*`, tailles `xs`…`3xl`, rayons, ombres ; points de rupture égaux à `--ob-breakpoint-*`. Il définit aussi l'utilitaire `inherit-font` (`font: inherit` sans la taille, la graisse ni l'interligne, ADR-0167).
- Le package ne contient aucun JavaScript exécuté dans le navigateur et aucune dépendance tierce : Tailwind est une dépendance de développement des applications.
- `npm run check:contrast` vérifie les paires de contraste opaques définies par la charte avec Node.js uniquement.
- `make ui-tokens-test` exécute aussi `scripts/check-app-colors.mjs`, qui interdit les couleurs littérales hors du package de tokens dans l'Admin UI, les primitives partagées, `@openbastion/auth-ui` et les icônes React, et `scripts/check-tailwind-theme.mjs`, qui refuse dans le thème Tailwind toute valeur qui n'est pas un token défini.
- `brand/` porte les fichiers de la marque (symbole, logotypes, variantes sombre et blanche) et, dans `brand/app-icons/`, les icônes d'onglet et d'écran d'accueil que l'Admin UI et le User Portal prennent comme `publicDir` de Vite (ADR-0216). Règles d'usage et provenance : [`brand/README.md`](brand/README.md).

Le package est privé au monorepo et distribué sous AGPL-3.0-only.

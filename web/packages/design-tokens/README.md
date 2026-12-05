# @openbastion/design-tokens

Source CSS canonique de la charte OpenBastion Infrastructure (ADR-0073 et ADR-0075).

- `styles.css` est la feuille de style canonique : tokens primitifs et sémantiques, thèmes clair/sombre, primitives UI partagées et styles de shell.
- Admin UI et User Portal importent uniquement `@openbastion/design-tokens/styles.css`. Aucun stylesheet applicatif global parallèle ne doit être ajouté : les styles partagés sont centralisés ici.
- Les composants consomment les tokens sémantiques `--ob-color-*`, jamais les primitives.
- `tailwind.css` est le thème Tailwind (ADR-0166) : `@theme inline { --*: initial; … }`, chaque valeur un `var(--ob-…)`. Une application l'importe après `tailwindcss/utilities.css`, sans la préflight ni le thème de Tailwind ; `bg-red-500` n'y produit rien. Noms : couleurs par rôle (`surface`, `fg`, `accent`, `danger`, `login-*`…), espacements `1`…`12` et `mfa-*`, tailles `xs`…`3xl`, rayons, ombres ; points de rupture égaux à `--ob-breakpoint-*`.
- Le package ne contient aucun JavaScript exécuté dans le navigateur et aucune dépendance tierce : Tailwind est une dépendance de développement des applications.
- `npm run check:contrast` vérifie les paires de contraste opaques définies par la charte avec Node.js uniquement.
- `make ui-tokens-test` exécute aussi `scripts/check-app-colors.mjs`, qui interdit les couleurs littérales hors du package de tokens dans l'Admin UI, les primitives partagées, `@openbastion/auth-ui` et les icônes React, et `scripts/check-tailwind-theme.mjs`, qui refuse dans le thème Tailwind toute valeur qui n'est pas un token défini.

Le package est privé au monorepo et distribué sous AGPL-3.0-only.

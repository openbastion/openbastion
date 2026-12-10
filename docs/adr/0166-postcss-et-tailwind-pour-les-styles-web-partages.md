# ADR-0166 — Tailwind, par PostCSS, sert les styles web ; son thème est exclusivement celui des design tokens

**Statut** `Accepté` · 5 décembre 2026 · mis en œuvre dans la même pull request, à la demande explicite du propriétaire du 5 décembre 2026 (« Le `@openbastion/design-tokens` doit se baser sur le design system de tailwindcss, postcss […] utiliser les variables de couleurs, les espacements et les typographies définis dans le design tokens »), puis « Migre toutes les classes ob-* vers les classes tailwindcss ». Accepté par Bony Kiss le 10 décembre 2026 (« Oui, ADR-0166 et ADR-0167 acceptés »).

**Contexte**

- `web/packages/design-tokens/styles.css` (5 655 lignes avant ce changement) est la seule feuille de l'Admin UI et du User Portal. Elle porte les tokens `--ob-*` (primitifs et sémantiques, thèmes clair et sombre) et 165 classes `ob-*`, utilisées 420 fois dans 106 fichiers. Les tests d'intégration Go et les specs Playwright s'appuient aussi sur ces classes.
- `check-contrast.mjs` vérifie les contrastes des tokens ; `check-app-colors.mjs` interdit toute couleur littérale hors du paquet de tokens.
- La règle frontend 2 impose une CSP stricte : aucune origine tierce. La règle 1 et la policy de dépendances exigent un accord pour toute dépendance de l'Admin UI. Le propriétaire a nommé Tailwind et PostCSS : c'est cet accord, pour ces deux-là seulement.
- Un essai non suivi (`tailwind.config.js` de Tailwind 3, avec des couleurs écrites en dur, et des polices Google dans `index.html`) contredisait ces deux règles. Il n'est pas repris.

**Décision**

1. **Tailwind 4.3.5 et `@tailwindcss/postcss` 4.3.5**, versions exactes, en dépendances de développement de chaque application. Licence MIT. Rien de Tailwind n'est exécuté dans le navigateur : il produit une feuille CSS à la construction.
2. **`@openbastion/design-tokens/tailwind.css`** est le thème : `@theme inline { --*: initial; … }`.
   - `--*: initial` vide le thème de Tailwind : `bg-red-500`, `p-11` ou `text-base` ne produisent rien.
   - Chaque valeur est `var(--ob-…)` : couleurs par rôle (`surface`, `fg`, `accent`, `danger`, `login-*`…), espacements `--ob-space-*` et ceux du second facteur `--ob-mfa-*`, polices, tailles, graisses, interlignes, rayons et ombres.
   - `inline` : l'utilitaire lit la variable elle-même, donc le thème sombre et tout changement d'un token l'atteignent sans reconstruction.
   - Seuls les points de rupture sont écrits en valeur (une media query ne lit pas une variable). `check-tailwind-theme.mjs` vérifie qu'ils égalent `--ob-breakpoint-*`.
3. **Chaque application** a un `postcss.config.js` à un seul greffon, et une entrée `src/app/tailwind.css` importée **après** les autres feuilles :
   - `tailwindcss/utilities.css` seulement : ni la préflight de Tailwind (`styles.css` reste la base de la page), ni son thème ;
   - les utilitaires sortent hors couche : un utilitaire posé sur un élément l'emporte, à spécificité égale, sur une règle de `styles.css` ;
   - `@source` ajoute les paquets partagés écrits en utilitaires (`web/packages/auth-ui/src`), que Tailwind ne trouve pas seul.
4. **Gardes**, dans `make ui-tokens-test` et dans les tests de l'Admin UI :
   - `check-tailwind-theme.mjs` refuse dans le thème une couleur littérale, une valeur qui n'est pas `var(--ob-…)`, un token absent de `styles.css`, un point de rupture différent, ou un reset retiré ;
   - `check-app-colors.mjs` couvre aussi `web/packages/auth-ui/src` ;
   - `src/app/tailwind-theme.test.ts` compile l'entrée réelle comme Vite la compile, et vérifie que la palette de Tailwind ne sort pas.
5. **La migration des classes `ob-*`** vers des utilitaires se fait par incréments, une famille de primitives de `@openbastion/ui` par pull request. Chaque incrément retire ses règles de `styles.css`. Il remplace aussi chaque sélecteur de test qui visait une classe de style par un rôle ou un attribut `data-*`, dans Vitest, Playwright et `test/integration`. Le premier incrément est le second facteur (ADR-0165) : 178 lignes `.second-factor-*` retirées. La méthode qui garde le rendu à l'identique (ordre des feuilles, `data-slot`, `tailwind-merge`, banc d'équivalence) est ADR-0167.

**Conséquences**

- (+) Une seule source de valeurs : un utilitaire ne peut porter qu'un token. La CSS construite ne contient aucune couleur `oklch` ni hexadécimale de Tailwind (mesuré dans `dist/` des deux applications).
- (+) Contre-épreuves : retirer `--*: initial` en important le thème de Tailwind fait échouer le test de compilation. Retirer le `@source` du paquet fait échouer le test qui le scanne. Cinq mutations du thème font chacune échouer `check-tailwind-theme.mjs`.
- (−) Deux dépendances de développement par application (13 paquets installés, dont des binaires natifs par plateforme, `@tailwindcss/oxide-*`). `npm audit` et Dependabot les couvrent comme les autres.
- (−) Tant que la migration n'est pas finie, deux manières de styler coexistent : les classes `ob-*` de `styles.css` et les utilitaires.
- (−) La migration complète touche 106 fichiers, plus les tests de navigateur ; elle demande plusieurs pull requests.
- (−) Le vocabulaire de Tailwind est réduit à celui des tokens. Un besoin hors échelle demande un token, ou une valeur arbitraire (`opacity-[0.015]`) que la revue doit justifier.

**Alternatives envisagées**

- **Tailwind 3 avec `tailwind.config.js`** : écarté. C'est une version majeure ancienne, et sa configuration en JavaScript dupliquait les valeurs au lieu de lire les variables.
- **Garder le thème par défaut de Tailwind et l'étendre** : écarté. La palette de Tailwind contournerait les contrastes vérifiés des tokens.
- **Charger la préflight** : écarté. Elle réinitialise la base posée par `styles.css` et changerait toute l'interface d'un coup.
- **Tout migrer en une pull request** : écarté. Ce serait invérifiable en revue, et casserait les sélecteurs des tests de navigateur sans contre-épreuve possible.

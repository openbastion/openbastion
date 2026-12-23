# ADR-0195 — La construction de production ne contient aucun écran simulé

**Statut** `Accepté, mis en œuvre` · proposé le 11 décembre 2026, accepté le 23 décembre 2026 par le propriétaire du projet (« Accepté ADR-0195, retire les écrans simulés de la production ») et mis en œuvre le même jour. Remplace [ADR-0164](0164-les-elements-de-maquette-sans-contrat-d-api-sont-simules-et-signales.md). La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)).

**Contexte** — `web/admin-ui/src/pages/mockup/` affiche des RTT, FPS, prises en main, sessions administratives, inspections et événements d'audit fictifs, avec un badge « Données simulées ». Ces écrans sont montés dans `pages/sessions/Sessions.tsx` et `pages/audit/AuditCompliance.tsx`. ADR-0164, encore `Proposé`, le permet. Dans un bastion, un chiffre ou un bouton fictif peut être pris pour une capacité de contrôle. Touche ADR-0121 et ADR-0129 (proposés).

**Décision**

1. La construction de production n'inclut aucun module de `pages/mockup/`.
2. Une construction de démonstration peut les inclure, par une variable de construction éteinte par défaut ; le badge y reste obligatoire.
3. Un test échoue si le lot de production contient un marqueur de ces modules.
4. Les emplacements retirés affichent l'état réel : rien, ou « indisponible » avec ce qui manque. Jamais zéro à la place d'une donnée absente.
5. Une fois accepté, cet ADR remplace ADR-0164.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Les écrans à venir ne se voient plus dans le produit ; ils restent dans [les maquettes](../ui/proposition-ui-ux/README.md) et en construction de démonstration. Deux constructions sont à maintenir.

**Alternatives envisagées**

- **Garder les écrans avec le badge** (ADR-0164) : une capture sans le badge, ou une lecture rapide, fait croire à une capacité.
- **Interrupteur à l'exécution** : le code et les données fictives partent quand même en production.
- **Supprimer le code** : possible ; la démonstration garde une utilité pour discuter les cibles.


## Critères de conformité de la construction

L'exclusion des maquettes est réalisée à la compilation et au tree-shaking de la construction de production, jamais par un simple drapeau d'exécution ou un masquage CSS. La variable de démonstration est une variable de build dédiée, désactivée par défaut et non configurable au démarrage d'une image de production. Le contrôle CI inspecte les bundles JavaScript/CSS, les chunks dynamiques, les source maps publiées et le manifeste Vite ; il recherche les marqueurs et modules mock connus, et vérifie aussi que les routes de production ne peuvent pas les importer. Les tests E2E de production confirment que les emplacements sans donnée réelle affichent « indisponible » ou restent absents, sans compteur, événement, session ou état fictif. La construction de démonstration conserve obligatoirement le badge « Données simulées ». Le statut reste `Proposé` jusqu'à acceptation explicite du propriétaire.

## 2026-12-23 — mise en œuvre

- **Deux constructions.** `npm run build` (production, `dist/`) et `npm run build:demo` (démonstration, `dist-demo/`). La variable de construction est `OPENBASTION_DEMO_SCREENS` : absente, vide ou `0`, rien de simulé ; `1`, la démonstration ; toute autre valeur arrête la construction. `npm run build` la force à `0`. Le serveur de développement Vite suit la même règle, donc la prévisualisation Base44 n'affiche plus d'écran simulé.
- **À la construction.** `src/shared/demo-screens.ts` est vide en production ; `vite-demo-screens.ts` lui substitue `src/pages/mockup/index.ts` en démonstration seulement. En production, un import de `pages/mockup/` fait échouer la construction, que le tree-shaking l'ait retiré ou non. Les textes simulés ont quitté `shared/i18n/locales/` pour `pages/mockup/locales/`, et Tailwind n'en lit plus les classes.
- **Contrôle du lot.** `scripts/check-production-bundle.mjs` lit chaque fichier de `dist/` à la fin de `npm run build`, donc en CI et à la construction de l'image. `scripts/production-bundle.test.ts` construit les deux lots, source maps et manifeste compris : aucun marqueur en production, tous dans la démonstration.
- **Affichage.** *En direct* garde la liste réelle des sessions (ADR-0198). *Journal d'audit* dit « indisponible » ; son pied de tableau, qui affirmait « Aucun événement(s) » sans avoir rien lu, est retiré (§4).
- **Mesuré.** Script de 1 197 607 à 1 185 427 octets, styles de 160 060 à 157 748. Les styles de la démonstration sont identiques à l'octet près à ceux d'avant. 12 mutations, toutes détectées.
- **Limite.** Le contrôle cherche des marqueurs connus : une donnée fictive écrite hors de `pages/mockup/` ne serait pas reconnue. Les parcours Playwright de `web/admin-ui/e2e/` sont adaptés mais demandent une pile en marche ; ils n'ont pas été rejoués.

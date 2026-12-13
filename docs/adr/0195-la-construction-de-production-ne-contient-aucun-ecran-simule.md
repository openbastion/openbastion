# ADR-0195 — La construction de production ne contient aucun écran simulé

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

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

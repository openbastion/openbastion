# OpenBastion UI Lab

Prototype premium des deux expériences OpenBastion : une console d'administration et un portail utilisateur séparés, partageant les fondations visuelles et les composants communs.

## Applications

| Application | Entrée de preview | Responsabilité |
|---|---|---|
| UI Lab Hub | `/prototype/` | Accès aux deux applications et à l'ancienne référence |
| Admin UI | `/prototype/apps/admin-ui/` | Infrastructure, IAM, gouvernance, sessions, sécurité, audit et opérations |
| User Portal | `/prototype/apps/user-portal/` | Catalogue, favoris, connexions, workspace, demandes et espace personnel |
| Référence historique | `/prototype/legacy.html` | Ancien prototype conservé pour comparaison et régression visuelle |

Les deux applications utilisent des entrées React indépendantes et `HashRouter` pour garantir des routes partageables sous le préfixe de preview sans réécriture serveur. Les applications de production conservent leurs propres routeurs et `basename`.

## Développement dans InstaBox

```bash
cd /data/home/openbastion/web/ui-prototype
npm ci --no-audit --no-fund
npm run dev -- --host 0.0.0.0 --port 3100
```

## Validation

```bash
npm run typecheck
npm run build
npm run test:e2e
```

Playwright utilise Chromium système (`/usr/bin/chromium`) et Axe pour les audits automatisés WCAG 2.2 AA sur les écrans de référence. Les tests couvrent les parcours Admin et Portal, les formulaires, la navigation, le responsive mobile, les sessions multi-onglets et les interactions principales.

## Architecture du prototype

```text
web/ui-prototype/
  apps/
    admin-ui/       # Console Admin, routes et styles dédiés
    user-portal/    # Portail utilisateur, routes et styles dédiés
  packages/
    api-client/    # Adaptateur mock-only, sans transport réseau
    auth/          # Personas de démonstration
    design-tokens/ # Composition des tokens OpenBastion existants
    fixtures/      # Données fictives locales
    icons/         # Icônes vectorielles de la maquette
    types/         # Contrats TypeScript partagés
    ui/            # Couche de composition sur les primitives OpenBastion
    utils/         # Formatage et libellés
  research/        # Audit, benchmark, direction artistique, captures
  tests/e2e/       # Playwright + Axe
  src/             # Ancien prototype, conservé pour legacy.html
```

Le prototype réutilise les tokens de `web/packages/design-tokens` et les primitives/shell de `web/packages/ui`. La composition des applications reste isolée sous `apps/` ; aucune migration des applications de production n'est incluse.

## Limites de sécurité — à lire

- Les identités, ressources, événements, approbations et états affichés sont des fixtures locales.
- Les formulaires et décisions modifient uniquement l'état React local. Aucun backend, API, annuaire, IdP, SIEM, vault, proxy ou gateway n'est contacté.
- Les écrans SSH/RDP/VNC/SQL sont des aperçus simulés. Aucun terminal réel, bureau distant, presse-papiers, transfert de fichier ou tunnel n'est ouvert.
- Le masquage d'une action dans l'interface n'est jamais considéré comme une autorisation. En production, chaque action doit être autorisée côté serveur.
- Ne pas utiliser de mot de passe, token, certificat, endpoint ou donnée de production dans les fixtures.

## Documentation de recherche

- `research/01-audit-existant.md` — architecture, routes, overlays, composants et inventaire fonctionnel existant.
- `research/02-benchmark-concurrentiel.md` — matrice des neuf projets comparés et priorisation des opportunités.
- `research/03-design-system-architecture-flows.md` — directions artistiques, architecture cible et UX flows.
- `research/04-implementation-status.md` — périmètre réellement prototypé et limites restantes.
- `research/screenshots/` — captures historiques, applications de production et nouveau UI Lab.

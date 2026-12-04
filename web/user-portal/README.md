# User Portal

L'espace self-service des opérateurs ([ADR-0075](../../docs/adr/0075-architecture-du-user-portal-et-socle-frontend-partage.md)) : React, TypeScript et Vite, sur le socle partagé `web/packages/` (`@openbastion/ui`, `@openbastion/design-tokens`, `@openbastion/icons`). Il parle à l'API publique de la Gateway et à rien d'autre.

## État : UP-01 (fondations) et UP-02 (accueil et ressources)

- **Connexion** : un compte local (`POST /auth/login`), et le code à usage unique quand les rôles l'exigent (`POST /auth/mfa/verify`).
  - Pas encore pris en charge : annuaire, fournisseur fédéré, clé de sécurité, enrôlement. Un défi que le portail ne sait pas traiter est annoncé, et renvoie vers l'Admin UI.
- **Jeton en mémoire seulement** : jamais en stockage, ni dans une URL, ni dans un journal. Recharger la page déconnecte.
- **Coque partagée** (`AppShell`, `AppSidebar`, `AppNavigation`) avec les seules destinations livrées : « Accueil » et « Ressources ».
- **Accueil et ressources** (UP-02) : le catalogue de `GET /me/accounts` (ADR-0161), lu une fois par connexion.
  - L'accueil en donne le nombre de comptes, et ceux soumis à approbation.
  - « Ressources » liste chaque compte et permet d'y chercher, sans requête.
  - Une réponse hors contrat est rejetée entière. Le catalogue est lié au jeton qui l'a lu, et la déconnexion annule la lecture en cours.
- **Thème** : système par défaut, clair ou sombre au choix. C'est la seule préférence conservée (`localStorage`).
- **Pas de routeur** : son choix est une décision à part (ADR-0075 § 1). `react-router` n'est installé que parce que `@openbastion/ui` l'exige comme pair.
- **Servi par la Gateway sous `/portal/`** quand `USER_PORTAL_DIR` désigne le build (chemin absolu, avec `index.html`) : même origine et même politique de sécurité que l'Admin UI (ADR-0075 § 7). Sans la variable, rien n'est servi. L'image Compose construit le portail et le sert à `http://127.0.0.1:8080/portal/`.

## Commandes

```sh
make ui-icons             # une fois : construit @openbastion/icons
cd web/user-portal
npm ci                    # versions exactes du lockfile
npm test                  # Vitest
npm run build             # tsc --noEmit, puis vite build dans dist/ — ce que USER_PORTAL_DIR désigne
```

`make ui-test` et `make ui-build` lancent aussi le portail, et `make vuln` audite son lockfile.

## Lots suivants (ADR-0075 § 9)

- UP-04 : sessions, avec `GET /me/sessions` (ADR-0161).
- Puis demandes d'accès, approbations, activité et profil, chacun avec son contrat public.

# User Portal

L'espace self-service des opérateurs ([ADR-0075](../../docs/adr/0075-architecture-du-user-portal-et-socle-frontend-partage.md)) : React, TypeScript et Vite, sur le socle partagé `web/packages/` (`@openbastion/ui`, `@openbastion/design-tokens`, `@openbastion/icons`). Il parle à l'API publique de la Gateway et à rien d'autre.

## État : UP-01 à UP-04, et les approbations d'UP-06

- **Connexion** : un compte local (`POST /auth/login`), et le code à usage unique quand les rôles l'exigent (`POST /auth/mfa/verify`).
  - Pas encore pris en charge : annuaire, fournisseur fédéré, clé de sécurité, enrôlement. Un défi que le portail ne sait pas traiter est annoncé, et renvoie vers l'Admin UI.
- **Jeton en mémoire seulement** : jamais en stockage, ni dans une URL, ni dans un journal. Recharger la page déconnecte.
- **Coque partagée** (`AppShell`, `AppSidebar`, `AppNavigation`) avec les seules destinations livrées : « Accueil », « Ressources », « Demandes », « Sessions » et « Approbations ».
- **Accueil et ressources** (UP-02) : le catalogue de `GET /me/accounts` (ADR-0161), lu une fois par connexion.
  - L'accueil en donne le nombre de comptes, et ceux soumis à approbation.
  - « Ressources » liste chaque compte et permet d'y chercher, sans requête.
  - Une réponse hors contrat est rejetée entière. Le catalogue est lié au jeton qui l'a lu, et la déconnexion annule la lecture en cours.
- **Demandes** (UP-03) : une demande d'accès (`POST /sessions`) sur un compte du catalogue, avec sa justification, sa durée et, si le compte l'exige, sa référence d'approbation. Le protocole est celui du compte.
  - Puis « Mes demandes », avec les étapes de chacune, tirées de ce que l'API rend.
  - Une réponse incertaine n'est jamais rejouée : le portail dit de vérifier la liste.
  - Pas de dérogation d'urgence (« break-glass ») dans le portail.
- **Approbations** (UP-06) : les demandes que l'appelant peut décider (`GET /sessions?status=pending_approval`).
  - Approuver ou rejeter (`POST /sessions/{id}/approve`, `/reject`) demande une confirmation qui dit ce qui suit.
  - La rubrique est offerte à tous : qui peut décider, c'est le serveur qui le dit (liste vide), pas un rôle lu dans le jeton.
- **Sessions** (UP-04) : l'historique de `GET /me/sessions`, filtrable par état et paginé.
  - Une session SSH active se connecte par `POST /sessions/{id}/connect`. Le ticket à usage unique est affiché avec la commande `ssh`, et n'est gardé nulle part. Il disparaît à son échéance, quand on le masque ou quand on quitte la page.
  - Terminer (`DELETE /sessions/{id}`) demande une confirmation qui nomme le compte.
  - Aucune action n'est rejouée d'elle-même.
  - Une session RDP ou VNC active ouvre son écran (UP-05, ADR-0162) : `POST /sessions/{id}/connect`, le seul appel fait avec `credentials: "same-origin"`, pour le cookie `HttpOnly` d'attachement. La réponse doit être l'attachement de cette session, sinon rien ne s'ouvre. L'écran est `ScreenView` de `@openbastion/screen`, dans les mots du portail ; pas de collage de secret (ADR-0133).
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

- UP-05, la suite : transferts de fichiers, et un test de navigateur du portail servi par la Gateway (ADR-0162, incrément 3).
- UP-06, la suite : activité personnelle, MFA et préférences du profil, chacun avec son contrat public.

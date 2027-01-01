# User Portal

L'espace self-service des opérateurs ([ADR-0075](../../docs/adr/0075-architecture-du-user-portal-et-socle-frontend-partage.md)) : React, TypeScript et Vite, sur le socle partagé `web/packages/` (`@openbastion/ui`, `@openbastion/design-tokens`, `@openbastion/icons`). Il parle à l'API publique de la Gateway et à rien d'autre.

## État : UP-01 à UP-04, et UP-06 (approbations, activité, profil)

- **Connexion** : la page partagée avec l'Admin UI (`AuthShell` et `AuthFlow` de `@openbastion/auth-ui`, ADR-0165, ADR-0168), dans l'accent bleu du portail. Un compte local (`POST /auth/login`), ou un annuaire de l'organisation quand la Gateway en liste (`GET /auth/ldap`, `POST /auth/ldap/login`, ADR-0061 ; choisi par l'utilisateur, jamais à sa place, ADR-0076). Puis le second facteur que les rôles exigent : code, clé de sécurité, enrôlement avec le code d'un administrateur, clé de secours.
  - Le fournisseur fédéré (ADR-0169) : les fournisseurs que `GET /auth/oidc` offre au portail (`applications` contient `user-portal`, c'est-à-dire ceux qui ont une `portal_redirect_url` ou `OIDC_PORTAL_REDIRECT_URL`) ont un bouton. La tentative est ouverte pour le portail, et revient sur `/portal/oidc/callback`, qui efface `code` et `state` de l'historique puis les envoie une fois. Un serveur qui ne dit pas `applications` n'offre rien au portail. Un fournisseur SAML (ADR-0243, `GET /auth/saml`) a le même bouton, et revient sur `/portal/saml/callback`.
- **Jeton en mémoire seulement** : jamais en stockage, ni dans une URL, ni dans un journal. Recharger la page déconnecte.
- **Coque partagée** (`AppShell`, `AppSidebar`, `AppNavigation`) en deux rubriques : « Espace personnel » (« Accueil », « Ressources », « Demandes », « Sessions », « Approbations », « Activité ») et « Mon compte » (« Notifications », « Sécurité », « Profil »). Une destination n'apparaît qu'avec le lot qui la livre.
- **Chaque objet a son adresse** (ADR-0137, ADR-0183) : une ressource (`/resources/:resourceId`), une demande (`/requests/:requestId`), une session (`/sessions/:sessionId`), et les deux écrans de sécurité (`/security/mfa`, `/security/devices`). Le jeton ne vivant qu'en mémoire, un lien partagé passe par la connexion : l'adresse demandée est restaurée après le formulaire, jamais remplacée par l'accueil.
  - Le détail d'une ressource ne montre que ce que `GET /me/accounts` expose (nom, identifiant, protocole, approbation exigée) et ce que disent les sessions de l'appelant : ni adresse de cible, ni secret, ni détail de politique — le serveur décide à chaque demande.
  - Le détail d'une demande et d'une session lisent `GET /sessions/{id}`, que le demandeur peut toujours lire ; une session d'une autre identité est traitée comme inexistante. Le détail de session ajoute les événements d'audit **de l'appelant** sur cette session (`GET /me/activity`, 30 jours) et dit que relire l'enregistrement reste une permission d'audit de l'Admin UI.
- **Notifications** : ce qui demande attention maintenant, lu sur les sessions de l'appelant — demandes en attente d'une décision, sessions qui s'achèvent dans les 15 minutes, sessions en cours. Aucune donnée propre : la page agrège `GET /me/sessions`. La demande d'approbation d'une connexion reste la bannière persistante de la coque (ADR-0179), pas une ligne ici.
- **Sécurité** : l'état du second facteur (`GET /me/profile`), puis les facteurs (`/security/mfa` : application d'authentification, clés, codes de récupération) et les appareils (`/security/devices` : renommer une clé, révoquer un appareil de confiance). Le profil ne porte plus ces gestes : il nomme l'écran qui les porte. L'enrôlement d'un facteur et la révocation d'une clé restent hors du portail (ADR-0163 § 5).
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
- **Activité** (UP-06, ADR-0163) : `GET /me/activity` sur les 7 derniers jours, ou 30 au choix. Ce sont les actions de l'appelant et les connexions refusées sous son nom, lues sur la chaîne d'audit vérifiée, les plus récentes d'abord, 200 au plus.
  - Chaque action connue a son libellé ; une action inconnue s'affiche par son nom technique, comme texte.
  - La page dit ce qui n'y est pas : les gestes d'autrui sur ses objets, et les refus au-delà de leur budget.
  - La période finit 10 s avant l'horloge de la page, qui peut avancer sur celle du serveur (renversable).
- **Profil** (UP-06, ADR-0163) : `GET /me/profile`, en lecture seule. Ce sont l'identité, les rôles, l'application d'authentification configurée ou non, et pour chaque clé de sécurité sa date d'ajout et de dernière connexion.
  - Aucun geste : la page dit où l'enrôlement et la révocation se font.
  - Un profil qui n'est pas celui du jeton est rejeté.
- **Sessions** (UP-04) : l'historique de `GET /me/sessions`, filtrable par état et paginé.
  - Une session SSH active se connecte par `POST /sessions/{id}/connect`. Le ticket à usage unique est affiché avec la commande `ssh`, et n'est gardé nulle part. Il disparaît à son échéance, quand on le masque ou quand on quitte la page.
  - Le même panneau donne les commandes de transfert (UP-05, ADR-0170) : `sftp`, `scp` et `rsync`, sur le même hôte et le même port. Il dit ce qui est gardé d'un transfert. Aucun fichier ne passe par le portail.
  - Terminer (`DELETE /sessions/{id}`) demande une confirmation qui nomme le compte.
  - Aucune action n'est rejouée d'elle-même.
  - Une session RDP ou VNC active ouvre son écran (UP-05, ADR-0162) : `POST /sessions/{id}/connect`, pour le cookie `HttpOnly` d'attachement, puis `POST /sessions/{id}/attach-ticket`, pour le ticket à usage unique dit dans le premier message de la socket (ADR-0201). Seuls les appels d'un rattachement sont faits avec `credentials: "same-origin"`. La réponse doit être l'attachement de cette session, sinon rien ne s'ouvre. L'écran est `ScreenView` de `@openbastion/screen`, dans les mots du portail ; pas de collage de secret (ADR-0133).
  - Une session PostgreSQL active ouvre son atelier (ADR-0237), à `/sessions/:sessionId/workbench` : même rattachement, un ticket par connexion, puis `Workbench` de `@openbastion/workbench`, chargé seulement sur cette page. Les mots sont ceux du paquet, partagés avec l'Admin UI.
  - Une session Kubernetes active ouvre son terminal (ADR-0238), à `/sessions/:sessionId/terminal`, avec le volet de `@openbastion/terminal`. Cette adresse existe toujours ; le terminal SSH, lui, reste une option de la construction.
- **Thème** : système par défaut, clair ou sombre au choix. C'est la seule préférence conservée (`localStorage`).
- **Terminal web SSH** (ADR-0201), derrière `VITE_OPENBASTION_WEB_TERMINAL=true` et, sur la Gateway, `WEB_SSH_TERMINAL_ENABLED=true` : un onglet par session, jusqu'à quatre volets, collage de plusieurs lignes confirmé, « Terminer » avec confirmation. Les terminaux vivent dans la coque (`src/app/TerminalWorkspace.tsx`) : changer de page ne les coupe pas. Les styles d'xterm sont appliqués par le CSSOM (`src/pages/sessions/terminalStyles.ts`), car la politique de sécurité de la page ignore les éléments `<style>`. À la mise à jour d'xterm, relancer le test navigateur : `make ui-build ui-build-terminal`, puis `OPENBASTION_TERMINAL_UI_DIR=$PWD/bin/terminal-ui go test ./test/integration -run TestSSHWebTerminal_TabsAndPanes`.
- **Navigation adressable** (`react-router`, ADR-0183) : `BrowserRouter` sous `/portal/` en production, `MemoryRouter` dans les tests. Les routes livrées sont `/`, `/resources`, `/resources/:resourceId`, `/requests`, `/requests/:requestId`, `/sessions`, `/sessions/:sessionId`, `/sessions/:sessionId/terminal` et `/sftp` (derrière leurs drapeaux), `/approvals`, `/activity`, `/notifications`, `/security`, `/security/mfa`, `/security/devices` et `/profile` ; toute autre adresse revient à l'accueil.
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

- UP-05, la suite : transferts de fichiers.
- Gestes sur le second facteur depuis le portail (enrôlement, révocation) : chacun aura son ADR (ADR-0163 § 5).


### Explorateur SFTP navigateur (ADR-0202)

Le navigateur utilise le sous-système SFTP du SSH Proxy via la Gateway ; il n'ouvre jamais de connexion directe à la cible. Le client intégré parle SFTP v3 et ne permet que la liste, l'envoi et la réception. La réception déclenche une pièce jointe sans prévisualisation. Chaque sens doit être autorisé séparément sur le compte cible dans le Vault (`browserSftpPolicy.uploadEnabled` / `downloadEnabled`).

L'interface reste cachée par défaut. Pour la construire, définir `VITE_OPENBASTION_WEB_SFTP=true`. L'exécution exige également `WEB_SSH_TERMINAL_ENABLED=true`, `WEB_SSH_SFTP_ENABLED=true` sur la Gateway et `SSH_WEB_SFTP_ENABLED=true` sur le SSH Proxy. Les trois interrupteurs sont désactivés par défaut ; aucun ne remplace la politique du compte.

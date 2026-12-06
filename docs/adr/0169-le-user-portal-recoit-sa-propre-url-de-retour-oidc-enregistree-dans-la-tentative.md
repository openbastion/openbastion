# ADR-0169 — Le User Portal reçoit sa propre URL de retour OIDC, enregistrée dans la tentative de connexion

**Statut** `Proposé` · 6 décembre 2026 · rédigé à la demande du propriétaire du 6 décembre 2026 (« Okay, pour l'ADR de l'OIDC »). `Accepté` seulement avec son go ; aucun code n'est écrit avant. Prolonge ADR-0035 (connexion fédérée), ADR-0076 (plusieurs fournisseurs) et ADR-0168 (page de connexion commune).

**Contexte**

- Depuis ADR-0168, la page de connexion est commune. L'Admin UI y montre les fournisseurs OIDC ; le portail ne les montre pas.
- Pour chaque fournisseur, l'Authentication Service connaît **une** URL de retour : `OIDC_REDIRECT_URL` pour celui des variables, `redirect_url` dans le fichier des fournisseurs. Elle sert deux fois, et doit être la même : dans l'URL d'autorisation (`redirect_uri`), puis dans l'échange du code (RFC 6749 § 4.1.3). La documentation la fait pointer sur `/ui/oidc/callback`, la page de retour de l'Admin UI.
- Cette page lit `code` et `state`, les efface de la barre d'adresse, puis les envoie une fois à `POST /auth/oidc/callback`. Le jeton reçu reste dans la mémoire de **cette** application (ADR-0036). Un jeton ne passe pas d'une application à l'autre : pour être connecté, le portail doit recevoir lui-même `code` et `state`.
- Une tentative (`oidc_login_attempts`) garde `state`, `nonce`, le vérificateur PKCE et le fournisseur, pendant 10 minutes. Elle est consommée une seule fois. Elle ne dit pas pour quelle application elle a été ouverte.

**Décision**

1. **Une seconde URL de retour, facultative, par fournisseur** : `OIDC_PORTAL_REDIRECT_URL` pour celui des variables, `portal_redirect_url` dans le fichier des fournisseurs. Elle pointe sur `/portal/oidc/callback` et doit être déclarée chez le fournisseur, à côté de la première.
   - Absente : le fournisseur n'est pas offert dans le portail. Rien ne change pour l'Admin UI.
   - Elle n'entre pas dans l'ensemble « tout ou rien » des variables `OIDC_*`.
   - Elle est validée comme la première (`secureURL`) : une URL absolue, en `https`, ou en `http` vers une adresse de bouclage seulement.
2. **L'application est enregistrée dans la tentative.**
   - `POST /auth/oidc/start` accepte un champ `application`, qui vaut `admin-ui` ou `user-portal`. Absent, il vaut `admin-ui` : c'est ce que fait l'Admin UI aujourd'hui.
   - La Gateway reconstruit le corps avec ce seul champ en plus de `provider`. Toute autre valeur est refusée en `400`.
   - L'Authentication Service choisit l'URL de retour **de son côté**, d'après l'application et le fournisseur. Elle n'est jamais lue dans la requête.
   - Pour `user-portal`, un fournisseur sans `portal_redirect_url` donne `404`, et rien n'est enregistré.
   - La tentative garde l'application (migration additive : `application TEXT NOT NULL DEFAULT 'admin-ui'`, idempotente).
3. **L'échange suit la tentative.**
   - `FinishOIDC` envoie au fournisseur l'URL de retour **de la tentative**. Un code émis pour une application ne s'échange donc pas comme s'il venait de l'autre : le fournisseur le refuse.
   - `POST /auth/oidc/callback` accepte aussi `application`, qui vaut `admin-ui` par défaut. Si elle n'est pas celle de la tentative, c'est un refus, et la tentative est quand même consommée (fail-closed). La page de retour d'une application ne termine donc pas la connexion de l'autre.
4. **La page de retour du portail** (`/portal/oidc/callback`) fait ce que fait celle de l'Admin UI : lire `code` et `state`, les effacer de l'historique (`replaceState` vers `/portal/`), puis les envoyer **une** fois. Elle s'affiche dans `AuthShell`. La Gateway la sert déjà : un chemin sans extension sous `/portal/` sert la page.
5. **La découverte.** Chaque entrée de `GET /auth/oidc` (`IdentityProviderInfo`) reçoit `applications`, la liste des applications où le fournisseur est offert (champ additif). Le portail ne montre que les fournisseurs qui y portent `user-portal`. Un ancien serveur, sans ce champ, n'offre rien au portail : fail-closed.
6. **L'audit.** `auth.login` d'une connexion fédérée ajoute `application` à ses détails, à côté de `identity_source` et `identity_provider`. Un refus à la fin du parcours (`auth.login_refused`) le dit aussi.
7. **Ce qui ne change pas.**
   - Le même jeton, les mêmes rôles, la même liaison à l'émetteur (ADR-0076, issuer binding).
   - L'URL de retour déjà déclarée chez chaque fournisseur, et le budget de connexion par adresse.
   - La CSP des deux applications (ADR-0036).

**Conséquences**

- (+) Le portail se connecte par OIDC sans toucher à la configuration existante. Activer cette connexion demande deux gestes : déclarer `/portal/oidc/callback` chez le fournisseur, puis renseigner la variable ou le champ.
- (+) Le code ne parcourt aucun saut de plus : il va du fournisseur à la page qui l'échange, comme aujourd'hui.
- (+) La valeur de `redirect_uri` ne dépend que de la configuration et de la tentative, jamais du navigateur : aucune redirection ouverte.
- (−) Une seconde URL de retour à déclarer chez chaque fournisseur, et une colonne de plus dans `oidc_login_attempts`.
- (−) La tentative n'est toujours pas liée au navigateur qui l'a ouverte. C'est l'état actuel, ADR-0035 : il n'y a pas de cookie, et le jeton reste en mémoire. Un code et un `state` volés ensemble restent utilisables pendant 10 minutes, depuis la page de la bonne application. Cette décision ne l'aggrave pas et ne le corrige pas.
- (−) Tests à écrire avant la mise en œuvre :
  - **unitaires** : choix de l'URL, refus sans `portal_redirect_url`, application inconnue, application de rappel différente de celle de la tentative (tentative consommée) ;
  - **migration** sur PostgreSQL réel ;
  - **bout en bout** : le fournisseur de test d'`identity_providers_flow_test.go` (ADR-0076) et un navigateur, du portail au jeton. Contre-épreuve : le code d'une tentative du portail, envoyé par la page de l'Admin UI, est refusé.

**Alternatives envisagées**

- **Un retour commun qui renvoie vers l'application d'origine.** La Gateway lirait la tentative, puis redirigerait vers `/ui/` ou `/portal/` avec `code` et `state`. Écarté pour trois raisons :
  - le code traverserait une URL et une redirection de plus ;
  - la Gateway devrait lire la tentative sans la consommer : un nouvel accès à son état ;
  - l'URL de retour déjà déclarée chez les fournisseurs changerait, et toutes les installations seraient à reconfigurer.

  C'était ma première recommandation, avant la lecture du code. Je l'ai abandonnée pour ces raisons.
- **La page de l'Admin UI termine la connexion, puis passe le jeton au portail** (`postMessage`, stockage, URL) : écarté. Le jeton quitterait la mémoire de l'application qui l'a reçu, ce que refuse ADR-0036.
- **L'URL de retour passée par le client à `start`** : écarté. Ce serait une redirection ouverte, que seule la liste du fournisseur bornerait.
- **Un second client OIDC (`client_id`) pour le portail** : écarté pour l'instant. Il faudrait un secret de plus par fournisseur, pour rien : les deux applications ont la même origine et reçoivent le même jeton. À reconsidérer si un jour elles n'ont plus la même origine.

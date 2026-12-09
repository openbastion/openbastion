# ADR-0185 — Le User Portal est servi par la Gateway dans la prévisualisation Base44

**Statut** `Accepté` · 8 décembre 2026 · accepté par le propriétaire du projet le 8 décembre 2026 (« Oui » à l'évolution de l'ADR-0075 et à l'exposition du portail dans Base44).

**Remplace** [ADR-0075](0075-architecture-du-user-portal-et-socle-frontend-partage.md), uniquement pour la règle d'hébergement de la prévisualisation Base44 au § 7. Les autres décisions de l'ADR-0075 restent applicables.

## Contexte

L'ADR-0075 § 7 indique que la prévisualisation Base44 ne sert pas le User Portal. Cette limite est devenue incohérente avec l'état livré du portail : le build de déploiement standard construit `web/user-portal/` sous `/portal/`, et la Gateway sait déjà servir les artefacts via `USER_PORTAL_DIR`. Le compose Base44 ne configure pas cette variable, ne construit pas le portail et n'attache aucun répertoire d'artefacts à la Gateway.

La prévisualisation utilise actuellement le serveur Vite de l'Admin UI sur `http://localhost:3000` et expose l'API Gateway sur `http://localhost:8080`. Le User Portal utilise des chemins d'API relatifs et `BrowserRouter` avec `basename=/portal` ; il doit donc être servi depuis l'origine de la Gateway pour conserver le contrat de même origine défini par les ADR-0036 et -0075, notamment pour l'authentification, les callbacks OIDC et les cookies d'attachement d'écran.

## Décision

1. La prévisualisation Base44 sert le User Portal par la même API Gateway que l'API publique, sous `http://localhost:8080/portal/`. La Gateway reçoit `USER_PORTAL_DIR` pointant vers un volume d'artefacts dédié, monté en lecture seule.
2. Une cible Docker dédiée `user-portal-assets`, basée sur l'image Node 24 épinglée et les lockfiles du dépôt, construit d'abord le package d'icônes partagé puis le User Portal. La cible finale `user-portal-build` ne contient que les artefacts statiques et un petit exporteur non privilégié : son conteneur ponctuel copie `dist/` dans le volume partagé. Cet exporteur n'a aucun réseau, aucun gestionnaire de paquets à l'exécution, aucun système de fichiers racine inscriptible et aucun port publié.
3. Le service `api-gateway` attend la réussite de `user-portal-build` avant son démarrage. Il sert le portail au moyen du mécanisme statique existant ; aucune route métier, aucun accès direct aux microservices et aucune politique CSP distincte ne sont ajoutés.
4. Le serveur Vite `web` reste exclusivement celui de l'Admin UI sur le port `3000`. Il ne sert pas le portail et aucun nouveau port hôte n'est ouvert. Le portail et ses API restent de même origine entre eux sur le port `8080`.
5. Après une modification des sources du portail ou des packages partagés, le développeur reconstruit explicitement l'image et les artefacts avec `docker compose -f deploy/base44/docker-compose.yml up -d --build user-portal-build`. Le volume est partagé avec la Gateway ; aucun redémarrage de celle-ci n'est nécessaire pour remplacer les fichiers statiques. Un premier `up -d --build` construit le portail avant le démarrage de la Gateway.
6. Les tests de prévisualisation vérifient séparément l'Admin UI (`BASE44_PREVIEW_URL`) et le portail sur la Gateway (`BASE44_GATEWAY_URL`) : réponse de `/portal/`, chemin des assets sous `/portal/`, fallback SPA sur une route profonde et en-têtes de sécurité attendus. Les tests de navigateur du portail continuent à utiliser la Gateway réelle.
7. Si le build échoue ou si le répertoire du portail n'est pas monté, la Gateway ne doit pas démarrer avec un portail incomplet ou simulé. Le portail n'est pas servi par un serveur de secours.

## Conséquences

- (+) `docker compose build user-portal-build` a exécuté `npm ci` pour les icônes et le portail, le build des icônes, `npm run typecheck` et Vite ; la cible d'export a copié `index.html` et les assets `/portal/assets/` dans le volume partagé.
- (+) `go test ./services/access/api-gateway/... -count=1` passe, y compris les tests du handler `/portal/` (fallback SPA, méthodes, traversal et en-têtes) ; `docker compose config --quiet` et `git diff --check` passent.
- (+) Aucune nouvelle dépendance npm, aucun nouveau serveur HTTP et aucun port publié ne sont introduits.
- (+) Les mêmes fichiers statiques et le même handler Gateway sont utilisés en prévisualisation et dans le déploiement Docker Compose standard.
- (−) Le build initial ajoute une étape Node à la construction de la pile Base44 et dépend de la disponibilité du registre npm lorsque le cache BuildKit est vide.
- (−) Les modifications frontend ne sont pas servies en HMR : elles nécessitent la reconstruction explicite de la cible Docker.
- (−) L'Admin UI reste sur le port `3000` et le User Portal sur le port `8080` dans Base44 ; chaque application partage son origine avec ses propres API, mais les deux applications n'ont pas une origine commune entre elles dans cette prévisualisation.
- (−) Le test HTTP Base44 réel n'a pas pu être exécuté dans le Codespace : le trafic entre conteneurs vers PostgreSQL a expiré sous la politique FORWARD active et l'accès distant n'a pas permis d'appliquer la règle temporaire autorisée. Le test dédié `TestBase44Preview_UserPortalIsServedByTheGateway` est ajouté pour être exécuté lorsque `BASE44_GATEWAY_URL` pointe vers une Gateway Base44 opérationnelle.

## Alternatives envisagées

- **Servir le portail depuis le Vite de l'Admin UI** : écarté ; cela ferait dépendre le portail du serveur de développement d'une autre application et ne reproduirait pas le chemin de service Gateway de production.
- **Ajouter un serveur Vite dédié au portail** : écarté ; il créerait une origine supplémentaire, un nouveau port exposé et un comportement différent du déploiement standard.
- **Construire le portail dans l'image Go de développement** : écarté ; cela mélangerait les toolchains frontend et backend, alourdirait l'image de développement et compliquerait la reconstruction indépendante des artefacts.
- **Ne pas servir le portail dans Base44** : écarté ; cela empêcherait de vérifier le parcours User Portal complet dans la prévisualisation utilisée pour le développement.

## Mise en œuvre

8 décembre 2026, commit `ba14c9a`, PR openbastion/openbastion#440 : cibles `user-portal-assets` et `user-portal-build` dans `deploy/base44/Dockerfile`, volume monté en lecture seule et `USER_PORTAL_DIR` sur la Gateway, qui attend `user-portal-build` (`service_completed_successfully`).

**Preuves et limite** : `test/integration/base44_preview_test.go` (`TestBase44Preview_UserPortalIsServedByTheGateway`) vérifie `/portal/`, les assets et le fallback SPA, mais demande la pile Base44 en marche (`BASE44_GATEWAY_URL`) : il n'est joué par aucun workflow de CI, et ne l'a pas été dans la session du 9 décembre 2026, qui n'avait pas Docker.

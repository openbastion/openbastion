# @openbastion/workbench

L'atelier de base de données d'une session ([ADR-0237](../../../docs/adr/0237-une-base-de-donnees-s-interroge-depuis-la-console-et-le-proxy-parle-seul-a-la-cible.md)), partagé par l'Admin UI et le User Portal.

- `protocol.ts` : lecture stricte des messages du proxy (`pkg/workbench`), de l'attache et de son ticket. Un message hors contrat ferme la connexion ; il n'est pas montré.
- `connection.ts` : un onglet, une connexion. Elle n'est jamais rouverte seule, et une requête n'est jamais renvoyée.
- `sql.ts` : ce que chaque moteur écrit à sa façon (PostgreSQL, MySQL et MariaDB, SQL Server, dont le texte se découpe en lots par des lignes `GO`), et les requêtes que l'atelier compose. Elles sont montrées avant d'être exécutées, et enregistrées comme les autres.
- `redis.ts` : les commandes que l'atelier Redis compose. Un argument y est écrit comme le lit le proxy, octets compris.
- `mongo.ts` : les commandes que l'atelier MongoDB compose, en JSON étendu. Ce qui est tapé et ce que la cible a répondu y sont recopiés tels quels : relire un nombre pour le réécrire pourrait l'arrondir.
- `Workbench` : les connexions (quatre au plus). `SqlWorkbench` a l'explorateur, l'éditeur et les résultats ; `RedisWorkbench` a les clés, une clé selon son type et la ligne de commande ; `MongoWorkbench` a les collections, la recherche, les étapes, la commande, les documents et les index. Le protocole annoncé par le proxy choisit.
- `parts.tsx` : ce que les ateliers ont en commun.

## Ce que le paquet ne fait pas

- **Aucune route** : l'application donne `connect`, qui demande une connexion à la Gateway. Seul un chemin `/sessions/…/workbench` de l'origine de la page est accepté.
- **Aucun jeton, cookie ni stockage** : le ticket à usage unique est le premier message de la connexion, jamais dans l'adresse. Rien n'est gardé, ni requête, ni résultat.
- **Aucun rendu de ce que dit la base** : noms, valeurs et messages sont du texte.
- **Aucun contrôle** : la confirmation avant une requête qui efface un objet ou touche toutes les lignes est un confort. Ce qu'un compte peut faire est décidé par la base et par le proxy.

L'éditeur, CodeMirror 6 (MIT), vit dans une racine d'ombre : la politique `style-src 'self'` de la Gateway refuse les styles qu'il écrirait dans la page. Les applications chargent ce paquet à la demande, dans un morceau séparé.

Les mots de l'atelier, en français et en anglais, sont dans le paquet (`text.ts`) : l'application dit la langue, et ce que signifie une connexion refusée.

Le paquet est consommé en source : ses tests vivent dans l'Admin UI (`web/admin-ui/src/pages/sessions/workbench.test.tsx`, `workbench-protocol.test.ts`, `workbench-redis.test.tsx`, `workbench-mongo.test.tsx`, `workbench-sqlserver.test.tsx`), et le parcours réel dans `test/integration/database_workbench_browser_test.go`.

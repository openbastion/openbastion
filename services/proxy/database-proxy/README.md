# Database Proxy

Le seul service qui parle à une base de données cible (ADR-0237). Le navigateur envoie une requête ; ce proxy l'enregistre, l'exécute et rend le résultat. Moteurs servis aujourd'hui : **PostgreSQL**, **MySQL** et **MariaDB** (un seul protocole, `mysql`, pour les deux derniers).

```text
navigateur ──► Gateway ──► Database Proxy ──► base cible (TLS épinglé)
                               ├──► Password Vault    octroi à usage unique : cible, compte, base, épinglage, secret
                               ├──► Command Recorder  la requête avant son envoi, son issue avant le résultat
                               └──► Audit Service     ouverture, refus, coupure
```

## Ce qu'il garantit

- **Enregistrer, puis exécuter** : sans acquittement du Command Recorder, la requête ne part pas. Sans acquittement de l'issue, le résultat n'est pas montré et la session est coupée.
- **Rien ne vient du navigateur** sauf le texte de la requête : adresse, compte, base et mode viennent du Vault.
- **TLS obligatoire** : chaîne, nom et empreinte sont vérifiés avant d'envoyer quoi que ce soit du compte. PostgreSQL : `SCRAM-SHA-256` seulement. MySQL et MariaDB : `caching_sha2_password` ou `mysql_native_password`.
- **`read_only`** : le compte est contrôlé sur la cible à l'ouverture, puis chaque requête s'exécute dans une transaction en lecture seule, annulée ensuite. Un compte MySQL ou MariaDB n'a que des droits d'une liste fermée ; MariaDB, qui accepte des blocs d'instructions, doit d'abord dire que la requête rend des lignes. **`read_write` ne filtre rien** : la limite est celle des droits du compte sur la base.
- **Une requête par message**, garantie par le protocole étendu de PostgreSQL et par une option jamais demandée à MySQL. `COPY` depuis ou vers le client et `LOAD DATA LOCAL` sont refusés.
- **Clients natifs PostgreSQL** (ADR-0139, éteints par défaut) : `psql`, DBeaver ou un pilote se connecte avec un ticket. Le proxy lit et réécrit chaque message du protocole ; aucun n'est relayé tel quel. Une requête préparée est enregistrée avant `Bind`.
- **Clients natifs MySQL et MariaDB** (ADR-0237 h, éteints par défaut) : `mysql`, `mariadb` ou un pilote limité à une connexion. Le ticket est demandé par `caching_sha2_password`, dans TLS. Les paquets de réponse de la cible sont lus, bornés, puis rendus tels quels ; ceux du client sont réécrits.
- **Clients natifs Redis et Valkey** (ADR-0237 g, éteints par défaut) : `redis-cli` ou un pilote limité à une connexion, en version 2 du protocole. Le proxy lit chaque commande, applique la liste de l'atelier, enregistre, envoie, puis rend la réponse.
- **Clients natifs MongoDB** (ADR-0237 i, éteints par défaut) : `mongosh` ou un pilote limité à une connexion, ticket par le mécanisme `PLAIN`. La commande est redécodée, inspectée avec la liste de l'atelier, enregistrée, puis envoyée ; la réponse de la cible est lue, bornée, puis rendue telle quelle. La connexion de surveillance d'un pilote est servie sans ticket et ne dit rien de la cible.
- **Clients natifs SQL Server** (ADR-0237 j, éteints par défaut) : `sqlcmd` ou un pilote, en TDS 7.4 ou 8.0, ticket demandé après TLS. Un lot est décodé, enregistré, puis réécrit ; une requête préparée est gardée ici et repart en entier à chaque exécution. La réponse de la cible est lue, bornée, puis rendue dans ses propres termes.
- **Aucun nouvel essai** : une connexion perdue après l'envoi donne l'issue `unknown`.

## Les paquets

| Paquet | Rôle |
|---|---|
| `cmd/database-proxy` | configuration et démarrage |
| `internal/interfaces` | établissement et révocation d'une session, WebSocket de l'atelier, écouteur des clients natifs (`native.go`, `native_mysql.go`, `native_redis.go`, `native_mongodb.go`, `native_sqlserver.go`) |
| `internal/application` | l'atelier : enregistrer, exécuter, enregistrer l'issue, rendre ; le même ordre pour un client natif (`native.go`, `native_mysql.go`, `native_redis.go`, `native_mongodb.go`, `native_sqlserver.go`) |
| `internal/domain` | tickets, limites de connexions, budgets de session, clés d'annulation données aux clients natifs |
| `internal/engine` | un moteur : ouverture, mode, explorateur |
| `internal/pgclient`, `internal/pgwire` | client PostgreSQL et ses messages, sans pilote externe : rien n'est lu dans l'environnement |
| `internal/mysqlclient` | client MySQL et MariaDB, écrit ici aussi : réponses bornées à la lecture, aucun fichier local jamais ouvert |
| `internal/mywire` | le côté serveur du protocole MySQL, pour les clients natifs : accueil, connexion par ticket, paquets bornés |
| `internal/mongowire` | le côté serveur du protocole MongoDB, pour les clients natifs : lecture stricte d'une commande, accueil, connexion par ticket, refus |
| `internal/tdswire` | le côté serveur du protocole TDS, pour les clients natifs : accueil, lecture stricte de la connexion et des messages, réponses du bastion |
| `internal/celltext` | couper et compter une valeur montrée, commun aux deux clients |
| `internal/infrastructure` | clients mTLS du Vault, de l'Audit et du Command Recorder |

Les messages échangés avec le navigateur sont dans `pkg/workbench` ; leur pendant TypeScript dans `web/packages/workbench`.

## Réglages

Sous mTLS, il écoute sur sa socket, ou sur le port que `PORT` donne (8092 d'habitude). Les variables sont dans [la configuration](../../../docs/deployment/configuration.md) ; `DATABASE_ENGINES` vide, il ne sert aucun moteur.

## Tests

```sh
go test ./services/proxy/database-proxy/...                      # les tests sur un vrai serveur se sautent sans PostgreSQL, ni MySQL ni MariaDB
make fuzz FUZZ_PACKAGES="./services/proxy/database-proxy/internal/pgclient ./services/proxy/database-proxy/internal/mysqlclient"
go test ./test/integration -run TestDatabaseWorkbench -v         # processus réels, mTLS, vrais serveurs, navigateur
```

Les serveurs MySQL et MariaDB des tests viennent de `scripts/ci/fetch-mysql-test-servers.sh DOSSIER`, qui les télécharge sans rien installer ; `MYSQL_TEST_SERVERS=DOSSIER` les désigne (`/opt/dbtest` par défaut), et `REQUIRE_MYSQL_SERVERS=1` fait échouer les tests au lieu de les sauter.

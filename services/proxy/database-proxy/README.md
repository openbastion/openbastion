# Database Proxy

Le seul service qui parle à une base de données cible (ADR-0237). Le navigateur envoie une requête ; ce proxy l'enregistre, l'exécute et rend le résultat. Moteur servi aujourd'hui : **PostgreSQL**.

```text
navigateur ──► Gateway ──► Database Proxy ──► base cible (TLS épinglé)
                               ├──► Password Vault    octroi à usage unique : cible, compte, base, épinglage, secret
                               ├──► Command Recorder  la requête avant son envoi, son issue avant le résultat
                               └──► Audit Service     ouverture, refus, coupure
```

## Ce qu'il garantit

- **Enregistrer, puis exécuter** : sans acquittement du Command Recorder, la requête ne part pas. Sans acquittement de l'issue, le résultat n'est pas montré et la session est coupée.
- **Rien ne vient du navigateur** sauf le texte de la requête : adresse, compte, base et mode viennent du Vault.
- **TLS obligatoire** : chaîne, nom et empreinte sont vérifiés avant d'envoyer quoi que ce soit du compte. Authentification `SCRAM-SHA-256` seulement.
- **`read_only`** : le compte est contrôlé sur la cible à l'ouverture, puis chaque requête s'exécute dans une transaction en lecture seule, annulée ensuite. **`read_write` ne filtre rien** : la limite est celle des droits du compte sur la base.
- **Une requête par message**, garantie par le protocole étendu de PostgreSQL. `COPY` depuis ou vers le client est refusé.
- **Aucun nouvel essai** : une connexion perdue après l'envoi donne l'issue `unknown`.

## Les paquets

| Paquet | Rôle |
|---|---|
| `cmd/database-proxy` | configuration et démarrage |
| `internal/interfaces` | établissement et révocation d'une session, WebSocket de l'atelier |
| `internal/application` | l'atelier : enregistrer, exécuter, enregistrer l'issue, rendre |
| `internal/domain` | tickets, limites de connexions, budgets de session ; le registre d'annulation (`cancel_registry.go`) attend les clients natifs, incrément (f) |
| `internal/engine` | un moteur : ouverture, mode, explorateur |
| `internal/pgclient`, `internal/pgwire` | client PostgreSQL et ses messages, sans pilote externe : rien n'est lu dans l'environnement |
| `internal/infrastructure` | clients mTLS du Vault, de l'Audit et du Command Recorder |

Les messages échangés avec le navigateur sont dans `pkg/workbench` ; leur pendant TypeScript dans `web/packages/workbench`.

## Réglages

Sous mTLS, il écoute sur sa socket, ou sur le port que `PORT` donne (8092 d'habitude). Les variables sont dans [la configuration](../../../docs/deployment/configuration.md) ; `DATABASE_ENGINES` vide, il ne sert aucun moteur.

## Tests

```sh
go test ./services/proxy/database-proxy/...                      # les tests sur un vrai serveur se sautent sans PostgreSQL
make fuzz FUZZ_PACKAGES=./services/proxy/database-proxy/internal/pgclient
go test ./test/integration -run TestDatabaseWorkbench -v         # processus réels, mTLS, PostgreSQL, navigateur
```

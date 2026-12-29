# OpenBastion

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="web/packages/design-tokens/brand/openbastion-lockup-dark.svg">
    <img src="web/packages/design-tokens/brand/openbastion-lockup.svg" alt="OpenBastion" width="360">
  </picture>
</p>

Plateforme PAM (Privileged Access Management) open source, cloud-native, écrite en Go. Licence AGPL-3.0.

> **État du projet** : implémentation du MVP en cours. Ce dépôt contient actuellement le premier incrément vertical — la partie du système qui prouve l'invariant de sécurité fondateur — pas encore l'ensemble des services du périmètre MVP. Le parcours SSH/SFTP/SCP constitue le périmètre MVP fonctionnel. Au-delà du MVP, le proxy écran, optionnel à l'installation, sert les sessions VNC et RDP ; RDP est ouvert par défaut depuis le 13 novembre 2026, et `RDP_ENABLED=false` au Session Broker ou au proxy écran le ferme ([ADR-0088](docs/adr/0088-rdp-ouvert-aux-operateurs-par-la-route-ecran-derriere-un-interrupteur.md)). Voir [la feuille de route](docs/roadmap.md) et les [limites connues](docs/security/known-limitations.md).

![Architecture globale d'OpenBastion — de l'opérateur à la cible, en passant par le control plane, le proxy et l'audit](docs/architecture/assets/architecture-globale.svg)

L'opérateur n'a jamais le mot de passe de la cible. Il demande une session à la Gateway, le Session Broker l'autorise puis le câble à un proxy protocolaire ; **seul ce proxy** échange un scope à usage unique contre le credential, directement auprès du Vault, s'en sert pour joindre la cible et le purge ensuite. Chaque commande est acquittée avant d'atteindre la cible, chaque geste rejoint une chaîne d'audit à clé ancrée hors de la base, et la rotation du secret se fait sur la cible elle-même.

Le MVP couvre ce parcours de bout en bout pour SSH, SFTP et SCP. Le travail RDP/VNC suit une voie séparée et incrémentale : le parcours VNC a été validé de bout en bout avec TigerVNC 1.13.1 ; le moteur RDP Go pur ouvre des sessions complètes, enregistrées et rejouables, éprouvées en CI contre Windows Server 2019 et 2022. Sa couverture graphique reste partielle, et ces essais ne garantissent pas la compatibilité générale avec Windows/RDS. Une base PostgreSQL, MySQL, MariaDB, Redis, Valkey, MongoDB ou SQL Server s'interroge aussi depuis la console, requêtes enregistrées (ADR-0237). Un shell s'ouvre aussi dans un pod Kubernetes, enregistré, par un service éteint par défaut (ADR-0238). Consultez `docs/security/known-limitations.md` avant toute évaluation. Les propriétés que le code ne doit jamais perdre — et l'endroit exact où chacune est tenue — sont dans [`.agents/architecture/invariants.md`](.agents/architecture/invariants.md).

## Démarrage rapide

Prérequis : Go ≥ 1.22. Le transport interne est en mTLS par défaut (ADR-0010) : `make pki` crée d'abord les identités des services dans `.pki/`, ou `INTERNAL_TLS=disabled` lance sans certificats (développement uniquement).

```sh
make build             # compile tous les modules implémentés
make vet               # go vet sur l'ensemble
make test              # tests unitaires (hermétique, sans PostgreSQL)
make test-integration  # tests de bout en bout, inter-processus réel
make test-postgres     # tests PostgreSQL réels (TEST_DATABASE_URL requis)
```

Lancer les services individuellement (dans des terminaux séparés, dans cet ordre ; `make pki` avant, ou `INTERNAL_TLS=disabled` à la suite de chaque commande) :

```sh
make pki                  # une fois : autorité de développement + identité de chaque service
make run-vault            # :8081
make run-audit            # :8082
make run-authorization    # :8083
make run-authentication   # :8086
make run-ssh-proxy        # :2222 (SSH réel) + :8085 (API interne)
make run-broker           # :8084 — appelle Authorization/Vault/Audit/ssh-proxy
make run-gateway          # :8080 — point d'entrée public unique
```

## Une remarque avant de lire le code

Le transport entre services est HTTP/JSON sous mTLS, avec les noms de champs des messages de `proto/` (`docs/api/grpc/README.md`) : d'abord une contrainte du réseau de construction, c'est depuis ADR-0050 une décision, et `test/integration/contract_test.go` empêche les routes de diverger de leurs messages sans le dire. gRPC reviendrait avec un flux réel, des clients dans un autre langage, ou une mesure de performance.

## Structure

Voir `docs/development/repository-structure.md` pour l'arborescence cible complète (~35 microservices). Ce qui existe aujourd'hui :

```
pkg/proxycore/                                   pipeline proxy partagé (ADR-0006)
pkg/mtls/                                        identité par certificat, garde d'appelants, rotation, PKI de dev (ADR-0010)
services/access/authorization/                   décision RBAC (deny-by-default)
services/access/session-broker/                  orchestrateur de session
services/proxy/ssh-proxy/                        premier proxy protocolaire réel (SSH)
services/vault/password-vault/                   coffre-fort (comptes, secrets, scopes)
services/recording-audit/audit-service/          audit à chaînage de hash
services/recording-audit/command-recorder/       replay texte des sessions (commandes horodatées)
test/integration/                                preuve inter-processus de l'invariant
proto/                                            contrats gRPC/Protobuf (`docs/api/grpc/README.md`)
docs/                                             architecture, ADR et guides
```

## Documentation et contributions

Toute la documentation vit sous `docs/`, une section par public : architecture, ADR, API, sécurité, développement, déploiement, administration, guide utilisateur. Le plan, et la correspondance avec les anciens documents numérotés, sont dans [`docs/README.md`](docs/README.md).

Pour contribuer, consultez [`CONTRIBUTING.md`](CONTRIBUTING.md) et le [Developer Certificate of Origin](DCO). Chaque commit soumis doit porter un trailer `Signed-off-by` conforme au DCO 1.1.

## Licence

AGPL-3.0 — voir [`LICENSE`](LICENSE).

# Qui appelle qui (identités mTLS)

Le graphe d'appels entre services. La source de vérité des appelants autorisés est le `internal/interfaces/callers.go` de chaque service ; ce schéma la résume.

Les noms de service sont ceux des SAN URI `spiffe://<domaine>/<service>` : `api-gateway`, `authentication`, `authorization`, `session-broker`, `workflow-service`, `ssh-proxy`, `password-vault`, `audit-service`, `command-recorder`, `video-recorder`, `seaweedfs`, `postgres`, `rdp-vnc-proxy`, `database-proxy`, `kubernetes-proxy`, `host-telemetry` (ADR-0251, éteint par défaut), `agent-control` (ADR-0250, éteint par défaut), `target-discovery` (ADR-0242, sur Kubernetes seulement ; il n'écoute sur aucun port) et `admin-cli`. `postgres` est un certificat serveur seulement : PostgreSQL n'appelle personne, et chaque service le vérifie par ce nom (`sslmode=verify-full`, ADR-0189).

```
utilisateur ──HTTP──► api-gateway ──► authentication (login, verify, profil de l'appelant ; ADR-0163)
                          ├──────► workflow-service (gestion hiérarchie ; ADR-0138)
                          ├──────► session-broker (sessions et décisions)
                          ├──────► password-vault (comptes, rotation, épinglage)
                          ├──────► authorization (politiques et contrôles d'accès)
                          ├──────► audit-service (lectures et acquittements autorisés, activité de l'appelant ; ADR-0163 ; journal ; ADR-0212)
                          ├──────► command-recorder (replay SSH)
                          └──────► video-recorder (replay vidéo)
workflow-service ──mTLS──► authentication (authorization-context, statut actif et rôles courants)
                  ├──────► authorization (check-access)
                  └──────► audit-service (événements signés)
session-broker ──mTLS──► workflow-service (création idempotente, liste et décisions d’approbation)
               ├──────► authentication (MFA action-step-up ; authorization-context, ADR-0223)
               ├──────► authorization (check-access)
               ├──────► password-vault (authorize-scope)
               ├──────► audit-service (emit-event)
               └──────► ssh-proxy (establish-session)
ssh-proxy ──► password-vault (fetch-credential) · audit-service · command-recorder
ssh-proxy, kubernetes-proxy ──► session-broker (revue d'une commande, ADR-0228 (c), ADR-0238)
password-vault, command-recorder ──► authorization
authorization, authentication, password-vault ──► session-broker (reevaluate-sessions, ADR-0223)
command-recorder, video-recorder ──► audit-service
authorization ──► audit-service (emit-event : politiques créées et retirées, ADR-0225, ADR-0231)
authorization ──► authentication (policy-proof : second facteur du retrait d'un deny et de la création d'un allow, ADR-0231, ADR-0232)
video-recorder ──► authorization · seaweedfs (S3/mTLS)
rdp-vnc-proxy ──► video-recorder (flux gRPC)
session-broker, api-gateway ──► database-proxy (establish-session et revoke-session ; atelier, ADR-0237)
database-proxy ──► password-vault (fetch-credential) · audit-service · command-recorder
session-broker, api-gateway ──► kubernetes-proxy (establish-session et revoke-session ; terminal, ADR-0238)
kubernetes-proxy ──► password-vault (fetch-credential) · audit-service · command-recorder
api-gateway ──► agent-control (sites et agents, ADR-0250)
ssh-proxy, rdp-vnc-proxy, database-proxy, kubernetes-proxy ──► agent-control (tunnel d'une session vers un site)
password-vault ──► agent-control (tunnel d'une rotation ou d'un compte de base, ADR-0250 (b))
agent-control ──► authorization · audit-service
openbastion-agent ──TLS 1.3──► agent-control (port public ; ce n'est pas un service : sa clé est dans le registre, pas dans la PKI interne)
api-gateway ──► host-telemetry (hôtes et événements, ADR-0251)
host-telemetry ──► authorization · audit-service (actions `host.*` seulement) · session-broker (recognise-login, ADR-0251 (b))
openbastion-security-agent ──TLS 1.3──► host-telemetry (port public ; comme l'autre agent, sa clé est dans un registre)
target-discovery ──► password-vault (declared-targets, ADR-0242) · API du cluster (liste des OpenBastionTarget)
admin-cli ──► authentication (création utilisateur) · audit-service (vérification chaîne)
```

**Sous mTLS, un service interne écoute sur `/run/openbastion/<service>/internal.sock` (gRPC du Video Recorder : `grpc.sock`), et n'ouvre un port que si `PORT` le demande (ADR-0235).** Ajouter un appelant dans `callers.go` demande son montage dans `deploy/docker-compose/docker-compose.yml` : `TestCompose_AServiceReachesOnlyTheSocketsOfThoseThatAdmitIt` compare les deux.

Ports habituels, pris par défaut avec `INTERNAL_TLS=disabled` : Gateway 8080, Vault 8081, Audit 8082, Authorization 8083, Broker 8084, SSH Proxy 8085 (API) + 2222 (SSH), Authentication 8086, Command Recorder 8087, Video Recorder HTTP 8088/gRPC 8089, RDP/VNC Proxy 8090, Workflow Service 8091, Database Proxy 8092, Kubernetes Proxy 8093, Agent Control 8094 + 8443 (public, les agents), Host Telemetry 8095 + 8444 (public, les Security Agents), SeaweedFS S3/TLS 8333, PostgreSQL 5432 (TLS 1.3 seul sur le réseau, ADR-0189). La source de vérité des appelants autorisés est `callers.go`, pas ce schéma.

## Workflow Service (ADR-0138)

- Authentication : `workflow-service` et `session-broker` (ADR-0223) sont seuls à lire `GET /auth/v1/internal/users/{user_id}/authorization-context`.
- Authorization : `workflow-service` appelle `POST /authz/v1/check-access` avec les rôles actuels retournés par Authentication.
- Audit : `workflow-service` émet les événements préalables et vide son outbox post-commit via `POST /audit/v1/emit-event`.
- Gateway : seul `api-gateway` appelle les routes internes de gestion de hiérarchie.
- Session Broker : seul `session-broker` appelle les routes internes de création idempotente, de lecture de file et de décision d'approbation ; le dispatch est alimenté par son outbox durable.
- Password Vault, `PUT /vault/v1/declared-targets` (ADR-0242) : `target-discovery` seul, et rien d'autre du Vault ne lui répond ; `/vault/v1/target-declarations` : `api-gateway` seul.
- Session Broker, `POST /internal/v1/reevaluate-sessions` (ADR-0223) : `authorization` pour `policy`, `authentication` pour `user`, `password-vault` pour `account`, et rien d'autre ; l'appel ne porte aucune décision et n'est jamais nécessaire à l'émetteur.
- Session Broker, `POST /internal/v1/recognise-login` (ADR-0251) : `host-telemetry` seul ; une lecture, qui répond oui ou pourquoi non.
- Session Broker, `/internal/v1/command-reviews` (ADR-0228 (c)) : `ssh-proxy` et `kubernetes-proxy` seuls demandent, réclament et abandonnent la revue d'une ligne, chacun pour ses propres sessions ; `/command-reviews` : `api-gateway` seul. Le proxy n'appelle jamais le Workflow Service, et la consommation d'une approbation est réservée à `session-broker`.
- Command Recorder, `GET /recorder/v1/sessions/{id}/reviewed-lines` : `api-gateway` seul, sous le droit `command-review:account:{id}`.
- Aucun accès SQL inter-service ; chaque service garde sa propre base.

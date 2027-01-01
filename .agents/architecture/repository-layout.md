# Arborescence réelle du dépôt

Où se trouve quoi. Quand ce fichier et le dépôt divergent, le dépôt fait foi : corrige ce fichier dans le même commit.

```
go.work                          workspace Go : un module par composant (ADR-0002)
Makefile                         build, vet, test, test-integration, test-postgres, test-compose, pki, run-* ; `make help` les liste toutes (ADR-0182)
NOTES_SANDBOX.md                 journal des écarts, découvertes, limites, état des tests — à tenir à jour
README.md
AGENTS.md                        point d'entrée des agents IA
.agents/                         instructions des agents, par thème — décrivent le projet tel qu'il est :
  architecture/ personas/ policies/ rules/ settings/ tasks/ skills/<nom>/SKILL.md
pkg/
  proxycore/                     pipeline proxy commun (listener, credential fetcher, tap, terminator) — ADR-0006
  rdp/                           transport X.224 + HYBRID/TLS épinglé, CredSSP NTLM v5/v6 avec authInfo scellé, MCS/GCC, licences, capacités, affichage, saisie et canaux d'une liste fermée — ADR-0071
  accesscontext/                 faits d'une requête (adresse, second facteur), de la Gateway au Broker, au Vault et à Authorization — ADR-0236 ; stdlib seulement
  agentlink/                     messages, identités et relais entre agent et Agent Control, client des proxys et du Vault — ADR-0250 ; stdlib, pkg/mtls et pkg/targetdial
  agentlink/agenthost/           ce qu'un agent demande à son système : dossier fermé, service Windows, fichier de journal — ADR-0250, ADR-0251
  agentlink/hostevents/          ce qu'un Security Agent dit à Host Telemetry, et les bornes que les deux vérifient — ADR-0251 ; stdlib
  mtls/                          identité par certificat, Guard, rechargement, PKI de dev — ADR-0010
  migrate/                       migrations de schéma versionnées, sous verrou, une fois, checksum figé (sept magasins PostgreSQL) — ADR-0030 ; stdlib seulement
  refusalbudget/                 seau à jetons par identité des refus écrits dans l'audit (Broker, Recorder, proxy RDP/VNC) — ADR-0020, ADR-0024, ADR-0206 ; stdlib seulement
    pki/  mtlstest/  cmd/openbastion-pki/
services/
  access/
    api-gateway/                 seul point d'entrée public ; écrase l'identité revendiquée par le client
    authentication/              Argon2id, JWT
    authorization/               RBAC deny-by-default, un deny explicite l'emporte
    session-broker/              orchestrateur ; ne voit jamais un secret
    workflow-service/            hiérarchie N+1 et approbations ; propriétaire des relations et snapshots
  proxy/ssh-proxy/               premier proxy réel (golang.org/x/crypto/ssh) ; sshcodec/
  proxy/rdp-vnc-proxy/           proxy écran VNC et RDP (RDP ouvert par défaut, ADR-0088) ; internal/engine/
  proxy/database-proxy/          atelier de base de données (ADR-0237) ; PostgreSQL, MySQL, MariaDB, Redis, Valkey, MongoDB, SQL Server ; internal/engine/, internal/mysqlclient/, internal/redisclient/, internal/mongoclient/, internal/tdsclient/
  proxy/kubernetes-proxy/        shell enregistré dans un pod (ADR-0238), éteint par défaut ; internal/cluster/ : les quatre requêtes vers le cluster
  proxy/agent-control/           sites isolés, leurs agents et les tunnels des proxys (ADR-0250), éteint par défaut ; un port public pour les agents, un interne
  recording-audit/host-telemetry/ hôtes surveillés et ce que disent leurs Security Agents (ADR-0251), éteint par défaut ; un port public pour les agents, un interne
  vault/password-vault/          comptes, secrets (chiffrés), scopes à usage unique
  vault/target-discovery/        lit les OpenBastionTarget des espaces nommés et les remet au Vault (ADR-0242) ; Kubernetes seulement, sans port ni base
  recording-audit/
    audit-service/               journal chaîné par hash, signé
    command-recorder/            replay texte, chiffrement enveloppe AES-256-GCM
    video-recorder/              segments PNG chiffrés, S3-compatible + PostgreSQL, replay audité (ADR-0070)
agent/openbastion-agent/         l'agent installé dans un site isolé (ADR-0250) ; n'écoute sur aucun port, n'exécute rien ; packaging/ : archives et scripts d'installation Linux, Windows, macOS
agent/openbastion-security-agent/ l'agent qui lit le journal d'un hôte Linux, Windows ou macOS (ADR-0251) ; n'écoute sur aucun port ; packaging/windows, packaging/macos (avec l'assistant root `system-log`), packaging/linux : install.sh, l'unité systemd, et celles de l'assistant des clés (`authorized-keys`, éteint par défaut, seul à pouvoir lire tout l'hôte)
proto/                           contrats Protobuf (`docs/api/grpc/README.md`) — la forme des messages
cli/openbastion-cli/             outil d'exploitation sous l'identité admin-cli : user create, disable, enable, set-roles, audit verify-chain (ADR-0033) ; stdlib + pkg/mtls
web/admin-ui/                    Admin UI React + TypeScript + Vite, servie par la Gateway sous /ui/ (ADMIN_UI_DIR) ; API publique seulement ; jeton en mémoire — ADR-0036
web/user-portal/                 User Portal (self-service), servi par la Gateway sous /portal/ (USER_PORTAL_DIR), même politique que /ui/ ; n'importe rien de l'Admin UI — ADR-0075
web/packages/screen/             client du protocole d'écran (@openbastion/screen) partagé par les deux applications ; sans route, jeton, stockage ni texte propre ; ses tests vivent dans l'Admin UI — ADR-0162
web/packages/workbench/          atelier de base de données (@openbastion/workbench) partagé par les deux applications et chargé à la demande ; sans route, jeton ni stockage ; ses tests vivent dans l'Admin UI — ADR-0237
web/packages/terminal/           un volet de terminal (@openbastion/terminal), SSH et Kubernetes, partagé par les deux applications ; sans route, jeton ni stockage — ADR-0238
web/packages/auth-ui/            connexion partagée (@openbastion/auth-ui) : AuthShell (la page commune, accent par data-portal, ADR-0168), AuthFlow, SecondFactor, EnrollWizard et les cérémonies WebAuthn ; sans client HTTP, jeton, stockage ni texte propre ; ses tests vivent dans les applications — ADR-0165
deploy/helm/                     openbastion/ (le chart : services.yaml est la table des services, ADR-0241), admin-cli.sh, examples/ (Traefik devant la Gateway, Agent Control et Host Telemetry)
deploy/docker-compose/           Dockerfile (une image, tous les binaires, distroless non root), docker-compose.yml (mTLS, bases isolées, 2 ports sur 127.0.0.1 ; Video Recorder/SeaweedFS sous profil `recording`), docker-compose.identity-providers.yml (fournisseurs d'identité, un dossier de l'hôte monté en lecture seule), init.sh, pki.sh, postgres-init.sh, seaweedfs-config.sh (identité S3 limitée au bucket), seaweedfs-start.sh (seul S3 sur le réseau, bucket créé sur la boucle locale), postgres-start.sh (rôle du Video Recorder créé par la socket locale ; certificat rechargé à son renouvellement), postgres/pg_hba.conf (réseau en TLS seul) — ADR-0033/0070/0187/0188/0189
test/integration/                scénarios sur processus réels (binaires compilés, ports 18xxx) ; compose_test.go sous COMPOSE_TEST=1 ; cmd/demo-ssh-target (cible SSH de démonstration)
docs/                            plan et table « ancien nom → nouveau fichier » : docs/README.md
  architecture/                  vue d'ensemble, principes, C4 (contexte, conteneurs, composants), modèle de données
  adr/                           un fichier par ADR (NNNN-titre-kebab-case.md), index README.md, template.md
  api/                           conventions.md, rest/openapi.yaml (API publique), grpc/README.md (contrats internes)
  security/                      modèle de menace, une page par domaine, known-limitations.md (les limites du MVP)
  development/ deployment/ administration/ user-guide/   un sujet par fichier ; operations/ et compliance/ : index seulement
deploy/                          base44 (prévisualisation), docker-compose (ADR-0033), helm (ADR-0241), siem (Vector et règles SIEM, ADR-0227)
kits/                            kits sbx des agents : openbastion-backend/, openbastion-frontend/ (mixins v3, descripteur et recette) — ADR-0182
tools/sbx/                       worktree et microVM sbx par agent (sbx-env.sh, sbx.mk inclus par le Makefile), contrôle des versions des kits — ADR-0182
.claude/                         settings.json et hooks/check-scope.sh : le hook de périmètre des agents (CLAUDE_ALLOWED_PATHS) ; le reste est ignoré — ADR-0182
```

Une page de la documentation n'existe que si son contenu est réel ; ce qui est prévu est listé dans le `README.md` de la section, avec le point de la feuille de route qui le couvre.

- `pkg/cmdguard` : le garde-fou qui applique cette politique entre l'opérateur et le shell, commun au SSH Proxy et au Kubernetes Proxy (ADR-0238).
- `pkg/cmdpolicy` : politique de commande (ADR-0228), partagée par le Vault, la Gateway, le Broker, le SSH Proxy et le Kubernetes Proxy ; `judge` lit une ligne et est le seul paquet à importer `mvdan.cc/sh/v3`.
- `pkg/accesschange` : outbox des changements d'accès signalés au Session Broker (Authorization, Authentication, Password Vault) — ADR-0223 §4 ; stdlib seulement.
- `pkg/objectlock` : client S3 d'un bucket verrouillé (ADR-0219, ADR-0230), utilisé par le Video Recorder et l'Audit Service ; seul paquet qui importe `minio-go`, hors tests.
- `pkg/pgclient` : client PostgreSQL écrit ici (TLS épinglé, SCRAM seulement), et le protocole (`pgwire`) ; partagé par le Database Proxy et le Password Vault (ADR-0237, ADR-0240).
- `pkg/tlspin` : primitives de pinning TLS des cibles ; la configuration pin-only est disponible uniquement dans les builds `development`.

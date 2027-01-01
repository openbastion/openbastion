GO ?= go
export GOWORK := $(CURDIR)/go.work
# golang.org/x/crypto, golang.org/x/sys, github.com/lib/pq — voir
# NOTES_SANDBOX.md. Prefer the public module proxy, then fall back to direct VCS
# access on any proxy error (including transient 5xx responses).
GOPROXY ?= https://proxy.golang.org|direct
export GOPROXY
export GOFLAGS :=

## La version (ADR-0063) : VERSION est la source, en Semantic Versioning. Une construction est
## estampillée VERSION+<commit> ; une construction de release (la CI, sur un tag) passe
## BUILD_VERSION=$(VERSION). Lue par `openbastion-cli version --short` et la première ligne du journal
## de chaque service.
VERSION := $(shell cat VERSION)
GIT_SHA := $(shell git rev-parse --short=12 HEAD 2>/dev/null)
GIT_SHA_FULL := $(shell git rev-parse HEAD 2>/dev/null)
SOURCE_REPOSITORY ?= https://github.com/openbastion/openbastion
BUILD_VERSION ?= $(VERSION)$(if $(GIT_SHA),+$(GIT_SHA))
LDFLAGS := -X github.com/openbastion/openbastion/pkg/buildinfo.Version=$(BUILD_VERSION)

## Transport interne (ADR-0010). Par défaut : mTLS requis — chaque service lit son
## identité dans $(PKI_DIR) (voir `make pki`). `make run-X INTERNAL_TLS=disabled`
## lance sans certificats, en HTTP clair : développement uniquement, annoncé en
## avertissement par chaque service.
## Sous mTLS, les services se parlent par des sockets Unix sous $(SOCKET_DIR) (ADR-0235) ; sans,
## par les ports par défaut de chaque cmd/main.go. Aucune adresse n'est donc à donner ici.
INTERNAL_TLS ?= required
PKI_DIR ?= .pki
SOCKET_DIR ?= $(CURDIR)/.run
ifeq ($(INTERNAL_TLS),disabled)
tls = INTERNAL_TLS=disabled
RECORDER_URL ?= http://127.0.0.1:8087
else
RECORDER_URL ?= unix://$(SOCKET_DIR)/command-recorder/internal.sock
tls = mkdir -p -m 0750 $(SOCKET_DIR)/$(1) && INTERNAL_SOCKET_DIR=$(SOCKET_DIR) INTERNAL_TLS=$(INTERNAL_TLS) TLS_CERT_FILE=$(PKI_DIR)/$(1)/cert.pem TLS_KEY_FILE=$(PKI_DIR)/$(1)/key.pem TLS_CA_FILE=$(PKI_DIR)/ca.pem
endif

.PHONY: build version version-check test fuzz test-rdp-interop test-rsync-interop test-rdp-recording test-rdp-windows test-video-restore test-integration test-postgres test-compose helm-tool test-helm agent-packages test-security-agent vuln scan-images scan-postgres-image ui-build ui-build-takeover ui-build-terminal ui-test ui-icons ui-tokens-test vet pki proto-tools proto-gen proto-lint db-pool-budget-check run-vault run-audit run-authorization run-authentication run-broker run-ssh-proxy run-rdp-vnc-proxy run-database-proxy run-kubernetes-proxy run-agent-control run-host-telemetry run-recorder run-video-recorder run-workflow-service run-gateway clean license-check adr-index-check help help-check agent-tooling-test

## `make` seul affiche l'aide. Chaque cible se décrit sur sa propre ligne (`cible: … ## description`),
## et `make help-check` (lancé par `make agent-tooling-test`, en CI) refuse une cible sans description.
.DEFAULT_GOAL := help
help: ## Liste toutes les cibles et leur description (celles des agents sbx : [sbx])
	@printf 'Usage : make <cible> [VARIABLE=valeur…]\n\n'
	@awk -v mode=list -f scripts/make-help.awk $(MAKEFILE_LIST)
	@printf '\nAgents sbx (ADR-0182) : make up-backend BRANCH=feat/x — voir docs/development/sbx-sandboxes.md\n'
help-check: ## Échoue si une cible n'a pas de description « ## » ou n'est pas déclarée .PHONY
	@awk -v mode=check -f scripts/make-help.awk $(MAKEFILE_LIST)

## L'outillage des agents (ADR-0182) : le banc du hook de périmètre, celui de tools/sbx/sbx-env.sh,
## l'aide exhaustive et l'alignement des versions des kits sbx sur la CI et le Makefile.
## Hermétique : ni sbx, ni réseau ; jq requis. En CI, job « Changes ».
agent-tooling-test: help-check ## Bancs du hook de périmètre et des worktrees sbx, aide exhaustive, versions des kits
	bash .claude/hooks/check-scope_test.sh
	bash tools/sbx/sbx-env_test.sh
	bash tools/sbx/check-kit-versions.sh

## La version qu'une construction estampille ; et sa vérification : VERSION est une version
## sémantique, et sur un tag (TAG=vX.Y.Z, la CI le passe) le tag est v$(VERSION), sans pré-version.
version: ## Affiche la version qu'une construction estampille (VERSION+commit, ADR-0063)
	@echo $(BUILD_VERSION)
version-check: ## Vérifie que VERSION est SemVer ; avec TAG=vX.Y.Z, que le tag égale v suivi de VERSION
	$(GO) test ./pkg/buildinfo/... -count=1
	@if [ -n "$(TAG)" ]; then \
		[ "$(TAG)" = "v$(VERSION)" ] || { echo "le tag $(TAG) n'est pas v$(VERSION) (le fichier VERSION)"; exit 1; }; \
		case "$(VERSION)" in *-*|*+*) echo "le tag $(TAG) nomme une pré-version ou porte une métadonnée ($(VERSION)) : une release est X.Y.Z"; exit 1;; esac; \
		echo "le tag $(TAG) est la release $(VERSION)"; \
	fi

## Les contrats Protobuf ne sont pas générés dans git ; buf et les deux plugins doivent être installés.
BUF ?= buf
PROTOBUF_GO_VERSION := v1.36.4
PROTOBUF_GRPC_VERSION := v1.5.1
BUF_VERSION := v1.75.0
proto-tools: ## Installe buf, protoc-gen-go et protoc-gen-go-grpc aux versions épinglées
	GOWORK=off $(GO) install github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION)
	GOWORK=off $(GO) install google.golang.org/protobuf/cmd/protoc-gen-go@$(PROTOBUF_GO_VERSION)
	GOWORK=off $(GO) install google.golang.org/grpc/cmd/protoc-gen-go-grpc@$(PROTOBUF_GRPC_VERSION)
proto-gen: ## Génère les contrats Protobuf (*.pb.go, absents de git) avec buf
	@command -v $(BUF) >/dev/null 2>&1 || { echo "buf introuvable — voir docs/development/prerequisites.md"; exit 1; }
	@command -v protoc-gen-go >/dev/null 2>&1 || { echo "protoc-gen-go introuvable — voir docs/development/prerequisites.md"; exit 1; }
	@command -v protoc-gen-go-grpc >/dev/null 2>&1 || { echo "protoc-gen-go-grpc introuvable — voir docs/development/prerequisites.md"; exit 1; }
	$(BUF) generate
proto-lint: ## buf lint sur les contrats Protobuf
	$(BUF) lint

## Compile tous les modules actuellement implémentés, estampillés de leur version.
build: proto-gen ## Compile tous les modules, estampillés de leur version
	$(GO) build -ldflags "$(LDFLAGS)" \
		./pkg/buildinfo/... \
		./pkg/command/... \
		./pkg/processsecurity/... \
		./pkg/securemem/... \
		./pkg/proxycore/... \
		./pkg/sshtunnel/... \
		./pkg/cmdpolicy/... \
		./pkg/cmdguard/... \
		./pkg/targetdial/... \
		./pkg/rdp/... \
		./pkg/vnc/... \
		./pkg/tlspin/... \
		./pkg/screenstream/... \
		./pkg/workbench/... \
		./pkg/terminalstream/... \
		./pkg/kubetarget/... \
		./pkg/pgclient/... \
		./pkg/mtls/... \
		./pkg/mtls/cmd/openbastion-pki/... \
		./cli/openbastion-cli/... \
		./pkg/migrate/... \
		./pkg/refusalbudget/... \
		./pkg/accesschange/... \
		./pkg/accesscontext/... \
		./pkg/dbpool/... \
		./tools/db-pool-budget/... \
		./pkg/webhook/... \
		./pkg/hostkey/... \
		./pkg/transit/... \
		./pkg/objectlock/... \
		./proto/... \
		./services/access/api-gateway/... \
		./services/access/authentication/... \
		./services/access/authorization/... \
		./services/access/session-broker/... \
		./services/access/workflow-service/... \
		./services/proxy/ssh-proxy/... \
		./services/proxy/rdp-vnc-proxy/... \
		./services/proxy/database-proxy/... \
		./services/proxy/kubernetes-proxy/... \
		./services/proxy/agent-control/... \
		./services/recording-audit/host-telemetry/... \
		./agent/openbastion-agent/... \
		./agent/openbastion-security-agent/... \
		./pkg/agentlink/... \
		./services/vault/password-vault/... \
		./services/vault/target-discovery/... \
		./services/recording-audit/audit-service/... \
		./services/recording-audit/command-recorder/... \
		./services/recording-audit/video-recorder/...


## Vérifie le budget PostgreSQL du cluster et l'alignement des valeurs par défaut Compose (ADR-0135).
db-pool-budget-check: ## Budget PostgreSQL du cluster et défauts Compose alignés (ADR-0135)
	cd tools/db-pool-budget && $(GO) run . -manifest ../../deploy/postgresql/capacity.yaml -compose ../../deploy/docker-compose/docker-compose.yml -base44 ../../deploy/base44/docker-compose.yml

## go vet sur tous les modules.
vet: proto-gen ## go vet sur tous les modules
	$(GO) vet ./pkg/processsecurity/...
	$(GO) vet ./pkg/securemem/...
	$(GO) vet ./pkg/proxycore/...
	$(GO) vet ./pkg/sshtunnel/...
	$(GO) vet ./pkg/cmdpolicy/...
	$(GO) vet ./pkg/cmdguard/...
	$(GO) vet ./pkg/targetdial/...
	$(GO) vet ./pkg/rdp/...
	$(GO) vet ./pkg/vnc/...
	$(GO) vet ./pkg/tlspin/...
	$(GO) vet ./pkg/screenstream/...
	$(GO) vet ./pkg/workbench/...
	$(GO) vet ./pkg/terminalstream/...
	$(GO) vet ./pkg/kubetarget/...
	$(GO) vet ./pkg/pgclient/...
	$(GO) vet ./pkg/mtls/...
	$(GO) vet ./pkg/mtls/cmd/openbastion-pki/...
	$(GO) vet ./cli/openbastion-cli/...
	$(GO) vet ./pkg/migrate/...
	$(GO) vet ./pkg/refusalbudget/...
	$(GO) vet ./pkg/accesschange/...
	$(GO) vet ./pkg/accesscontext/...
	$(GO) vet ./pkg/dbpool/...
	$(GO) vet ./tools/db-pool-budget/...
	$(GO) vet ./pkg/webhook/...
	$(GO) vet ./pkg/hostkey/...
	$(GO) vet ./pkg/transit/...
	$(GO) vet ./pkg/objectlock/...
	$(GO) vet ./proto/...
	$(GO) vet ./pkg/buildinfo/...
	$(GO) vet ./pkg/command/...
	$(GO) vet ./services/access/api-gateway/...
	$(GO) vet ./services/access/authentication/...
	$(GO) vet ./services/access/authorization/...
	$(GO) vet ./services/access/session-broker/...
	$(GO) vet ./services/access/workflow-service/...
	$(GO) vet ./services/proxy/ssh-proxy/...
	$(GO) vet ./services/proxy/rdp-vnc-proxy/...
	$(GO) vet ./services/proxy/database-proxy/...
	$(GO) vet ./services/proxy/kubernetes-proxy/...
	$(GO) vet ./services/proxy/agent-control/...
	$(GO) vet ./services/recording-audit/host-telemetry/...
	$(GO) vet ./agent/openbastion-agent/...
	$(GO) vet ./agent/openbastion-security-agent/...
	$(GO) vet ./pkg/agentlink/...
	$(GO) vet ./services/vault/password-vault/...
	$(GO) vet ./services/vault/target-discovery/...
	$(GO) vet ./services/recording-audit/audit-service/...
	$(GO) vet ./services/recording-audit/command-recorder/...
	$(GO) vet ./services/recording-audit/video-recorder/...
	$(GO) vet ./test/integration/...

## Tests unitaires de tous les services. Hermétique : les tests
## PostgreSQL-dépendants (postgres_store_test.go) se SKIP automatiquement
## sans TEST_DATABASE_URL.
test: proto-gen ## Tests unitaires de tous les modules (hermétique ; PostgreSQL se skippe sans base)
	$(GO) test \
		./pkg/processsecurity/... \
		./pkg/securemem/... \
		./pkg/proxycore/... \
		./pkg/sshtunnel/... \
		./pkg/cmdpolicy/... \
		./pkg/cmdguard/... \
		./pkg/targetdial/... \
		./pkg/rdp/... \
		./pkg/vnc/... \
		./pkg/tlspin/... \
		./pkg/screenstream/... \
		./pkg/workbench/... \
		./pkg/terminalstream/... \
		./pkg/kubetarget/... \
		./pkg/pgclient/... \
		./pkg/mtls/... \
		./pkg/mtls/cmd/openbastion-pki/... \
		./cli/openbastion-cli/... \
		./pkg/migrate/... \
		./pkg/refusalbudget/... \
		./pkg/accesschange/... \
		./pkg/accesscontext/... \
		./pkg/dbpool/... \
		./tools/db-pool-budget/... \
		./pkg/webhook/... \
		./pkg/hostkey/... \
		./pkg/transit/... \
		./pkg/objectlock/... \
		./proto/... \
		./pkg/buildinfo/... \
		./pkg/command/... \
		./services/access/api-gateway/... \
		./services/access/authentication/... \
		./services/access/authorization/... \
		./services/access/session-broker/... \
		./services/access/workflow-service/... \
		./services/proxy/ssh-proxy/... \
		./services/proxy/rdp-vnc-proxy/... \
		./services/proxy/database-proxy/... \
		./services/proxy/kubernetes-proxy/... \
		./services/proxy/agent-control/... \
		./services/recording-audit/host-telemetry/... \
		./agent/openbastion-agent/... \
		./agent/openbastion-security-agent/... \
		./pkg/agentlink/... \
		./services/vault/password-vault/... \
		./services/vault/target-discovery/... \
		./services/recording-audit/audit-service/... \
		./services/recording-audit/command-recorder/... \
		./services/recording-audit/video-recorder/... \
		-count=1

## Tests d'intégration : compile et lance les services comme processus
## séparés, dialogue en HTTP (et en SSH réel) entre eux.
## - ssh_flow_test.go       : SSH Proxy (simulé) + Vault + Audit
## - broker_flow_test.go    : CINQ processus (Authorization, Session
##                            Broker, Vault, Audit, ssh-proxy)
## - gateway_flow_test.go   : SEPT processus, entièrement pilotés par la
##                            Gateway — login réel, injection d'identité
##                            vérifiée, vraie connexion SSH
## - admin_routes_test.go   : QUATRE processus — routage admin via la
##                            Gateway, refus RBAC réel avant toute
##                            politique, rotation auto vérifiée
## - recording_flow_test.go : HUIT processus — session SSH interactive
##                            réelle (Entrée = '\r', mot de passe sudo
##                            saisi), replay relu par un auditeur via la
##                            Gateway, RBAC et pagination vérifiés
## - record_or_refuse_test.go : HUIT processus — ADR-0008 : une panne du
##                            Command Recorder refuse la session (503), une
##                            commande non enregistrée n'atteint jamais la
##                            cible, la reprise fonctionne ; un proxy sans
##                            RECORDER_URL refuse de démarrer
## - breakglass_flow_test.go : ADR-0009 sur des processus réels — une
##                            session dérogée vit recorder arrêté, la
##                            dérogation est auditée avant le credential,
##                            une session ordinaire reste refusée, la
##                            coupure à l'échéance est faite par le proxy
## - breakglass_approval_test.go : ADR-0011 — HUIT processus : une demande
##                            break-glass attend, l'auto-approbation est
##                            refusée, une autre personne approuve, seul le
##                            demandeur se connecte ; refus de démarrer sur
##                            une valeur illisible
## - breakglass_discovery_test.go : ADR-0012 — CINQ processus : l'approbateur
##                            trouve la demande par GET /sessions?status=
##                            pending_approval, le webhook est prévenu ; puis
##                            il refuse, bloque, disparaît sans rien changer
##                            à la demande ni à la décision ; refus de
##                            démarrer sur une URL inutilisable
## - mtls_flow_test.go     : ADR-0010 — HUIT processus sous mTLS requis : le
##                            parcours complet, 27 appels forgés par une
##                            identité valide mais fausse arrêtés à la porte,
##                            jeton de scope volé inutilisable, imposteur du
##                            Vault qui ne reçoit rien
## - mtls_lifecycle_test.go : ADR-0010 — rotation d'un certificat et
##                            remplacement de l'autorité sur un processus
##                            vivant ; refus de démarrer sans identité propre
## - postgres_flow_test.go  : SKIP sans TEST_DATABASE_URL — voir
##                            `make test-postgres`
## Fuzz every parser a target or a browser feeds (ADR-0071, increment 4): each Fuzz target of the
## protocol packages, FUZZTIME each. A failure leaves its input in the package's testdata/fuzz.
FUZZTIME ?= 30s
FUZZ_PACKAGES ?= ./pkg/agentlink ./pkg/agentlink/hostevents ./agent/openbastion-security-agent/internal ./pkg/rdp ./pkg/vnc ./pkg/screenstream ./pkg/cmdpolicy/judge ./pkg/workbench ./pkg/pgclient ./pkg/pgclient/pgwire ./services/proxy/database-proxy/internal/respwire ./services/proxy/database-proxy/internal/mysqlclient ./services/proxy/database-proxy/internal/mywire ./services/proxy/database-proxy/internal/redisclient ./services/proxy/database-proxy/internal/mongoclient ./services/proxy/database-proxy/internal/mongowire ./services/proxy/database-proxy/internal/tdsclient ./services/proxy/database-proxy/internal/tdswire ./services/proxy/database-proxy/internal/engine ./services/proxy/kubernetes-proxy/internal/cluster ./services/access/authentication/internal/infrastructure
# Go raccourcit chaque entrée nouvelle pendant 60 s au plus, le double de FUZZTIME : sans -fuzzminimizetime, un fuzzer peut ne rien essayer.
fuzz: ## Chaque fuzzer de pkg/rdp, pkg/vnc, pkg/screenstream, pkg/cmdpolicy, pkg/workbench et des clients PostgreSQL, MySQL, Redis, MongoDB et SQL Server, des réponses d'un cluster Kubernetes et d'un fournisseur SAML, FUZZTIME (30s) chacun (ADR-0071, ADR-0228, ADR-0237, ADR-0238, ADR-0243)
	@set -e; for p in $(FUZZ_PACKAGES); do \
		for t in $$($(GO) test -list '^Fuzz' $$p | grep '^Fuzz'); do \
			echo "fuzz $$p $$t ($(FUZZTIME))"; \
			$(GO) test $$p -run '^$$' -fuzz "^$$t\$$" -fuzztime $(FUZZTIME) -fuzzminimizetime 10x; \
		done; \
	done

# A real RDP server in Docker, FreeRDP 3 (ADR-0071). Not Windows.
test-rdp-interop: ## pkg/rdp contre un vrai serveur RDP, FreeRDP 3 en Docker (ADR-0071)
	RDP_INTEROP=1 $(GO) test ./services/proxy/rdp-vnc-proxy/internal/engine/ -run TestRDPInterop -v -count=1 -timeout=300s

## rsync through the SSH proxy against a real OpenSSH sshd (ADR-0082): Debian and Alpine targets in
## Docker, two rsync versions, the real rsync client on this machine. Docker and the network required.
test-rsync-interop: ## rsync à travers le proxy vers un vrai sshd OpenSSH, en Docker (ADR-0082)
	RSYNC_INTEROP=1 GOWORK=$(CURDIR)/go.work $(GO) test ./test/integration -run '^TestRsyncInterop' -v -count=1 -timeout=900s

## The recording of an RDP session, end to end (ADR-0071): the proxy's real server with the RDP codec,
## the real Video Recorder on PostgreSQL (TEST_DATABASE_URL), FreeRDP 3 in Docker whose display
## shrinks mid-session. RDP stays unexposed: the test registers the ticket the Broker would.
## Then the operator's route (ADR-0088) and ADR-0205 Shadow observer path: from the public API,
## independent requester/observer identities, real RDP target, Video Recorder and Proxy callbacks.
test-rdp-recording: ## RDP de bout en bout : enregistrement et relecture (TEST_DATABASE_URL, Docker ; ADR-0071, ADR-0088)
	RDP_INTEROP=1 $(GO) test ./services/proxy/rdp-vnc-proxy/internal/interfaces/ -run TestRDPRecording -v -count=1 -timeout=900s
	RDP_INTEROP=1 $(GO) test ./test/integration/ -run 'TestScreenFlow_RDP|TestTakeoverFlow_RDP' -v -count=1 -timeout=900s

## A real Windows target (ADR-0071), in CI: .github/workflows/windows-rdp.yml starts it
## (test/integration/testdata/rdp/windows) and exports the RDP_WINDOWS_* variables of its test.env.
## Needs /dev/kvm and about 40 GB of disk; waits up to RDP_WINDOWS_WAIT (90m) for the installation, and
## stops waiting when its container stopped or when nothing moved for RDP_WINDOWS_STALL (15m); a clone
## (ADR-0173) that presents the pinned certificate stays unready RDP_WINDOWS_READY_GRACE (10m) at most.
test-rdp-windows: ## pkg/rdp contre un vrai Windows Server 2022 : en CI seulement, KVM et ~40 Go (ADR-0071)
	$(GO) test ./services/proxy/rdp-vnc-proxy/internal/engine/ -run TestRDPWindows -v -count=1 -timeout=120m

## The restore exercise of ADR-0221: PostgreSQL (base backup and archived WAL) and SeaweedFS (Object Lock)
## backed up apart, their site destroyed, both restored elsewhere, then the validator's own test between
## two inventories. Docker and python3; about 4 minutes. VIDEO_RESTORE_EVIDENCE_DIR=<absolute, empty>
## keeps the evidence. A laboratory on one machine: not the restore of a production site.
test-video-restore: proto-gen ## Exercice de restauration vidéo : deux sauvegardes indépendantes, restaurées ailleurs, validées (Docker ; ADR-0221)
	VIDEO_RESTORE_EXERCISE=1 GOWORK=$(CURDIR)/go.work $(GO) test ./test/integration -run '^TestVideoRestoreExercise' -v -count=1 -timeout=900s

test-integration: build ## Scénarios sur processus réels (services compilés, HTTP et SSH réels)
	$(GO) test ./test/integration/... -v -count=1 -timeout=1500s

## L'Admin UI (web/admin-ui, ADR-0036) : tokens, dépendances depuis les lockfiles, tests et construction.
ui-tokens-test: ## Jetons du design system : contrastes, couleurs, thème Tailwind
	node web/packages/design-tokens/scripts/check-contrast.mjs
	node web/packages/design-tokens/scripts/check-app-colors.mjs
	node web/packages/design-tokens/scripts/check-tailwind-theme.mjs
ui-icons: ## Construit le paquet d'icônes (web/packages/icons)
	cd web/packages/icons && npm ci --no-audit --no-fund && npm run build
ui-test: ui-icons ui-tokens-test ## Admin UI et User Portal : tests Vitest (ADR-0036)
	cd web/admin-ui && npm ci --no-audit --no-fund && npm test
	cd web/user-portal && npm ci --no-audit --no-fund && npm test
ui-build: ui-icons ui-tokens-test ## Admin UI et User Portal : construction (ADR-0036)
	cd web/admin-ui && OPENBASTION_SOURCE_REVISION=${OPENBASTION_SOURCE_REVISION:-$(GIT_SHA_FULL)} npm ci --no-audit --no-fund && OPENBASTION_SOURCE_REVISION=${OPENBASTION_SOURCE_REVISION:-$(GIT_SHA_FULL)} npm run build
	cd web/user-portal && OPENBASTION_SOURCE_REVISION=${OPENBASTION_SOURCE_REVISION:-$(GIT_SHA_FULL)} npm ci --no-audit --no-fund && OPENBASTION_SOURCE_REVISION=${OPENBASTION_SOURCE_REVISION:-$(GIT_SHA_FULL)} npm run build

## The two interfaces with the administrative takeover shown (ADR-0206), for its browser test alone: the
## shipped builds (ui-build) hide it. After ui-build, which installs the dependencies.
TAKEOVER_UI_DIR ?= $(CURDIR)/bin/takeover-ui
ui-build-takeover: ## Interfaces avec la prise en main visible, pour son test navigateur (après ui-build ; ADR-0206)
	cd web/admin-ui && VITE_SESSION_TAKEOVER_ENABLED=true npx vite build --outDir $(TAKEOVER_UI_DIR)/admin-ui --emptyOutDir
	cd web/user-portal && VITE_SESSION_TAKEOVER_ENABLED=true npx vite build --outDir $(TAKEOVER_UI_DIR)/user-portal --emptyOutDir

## The User Portal with the web terminal shown (ADR-0201), for its browser test alone: the shipped build
## hides it. After ui-build, which installs the dependencies.
TERMINAL_UI_DIR ?= $(CURDIR)/bin/terminal-ui
ui-build-terminal: ## User Portal avec le terminal web et l'explorateur de fichiers visibles, pour leurs tests navigateur (après ui-build ; ADR-0201, ADR-0247)
	cd web/user-portal && VITE_OPENBASTION_WEB_TERMINAL=true VITE_OPENBASTION_WEB_SFTP=true npx vite build --outDir $(TERMINAL_UI_DIR) --emptyOutDir

## Les vulnérabilités connues (ADR-0052) : govulncheck, épinglé, sur chaque module du go.work
## (une vulnérabilité dont le code est appelé fait échouer), puis audit npm strict sur les lockfiles (Admin UI, User Portal, icônes).
## scripts/npm-audit-gate.mjs refuse tout constat npm ; aucune exception n'est configurée.
GOVULNCHECK ?= golang.org/x/vuln/cmd/govulncheck@v1.9.0
AGENT_PACKAGES ?= $(CURDIR)/dist/agent
agent-packages: ## Les paquets des agents : sites isolés et Security Agent (Linux, macOS, Windows), dans AGENT_PACKAGES (ADR-0250, ADR-0251)
	bash agent/build-packages.sh "$(BUILD_VERSION)" "$(AGENT_PACKAGES)"

## Le Security Agent (ADR-0251) contre de vrais journald, sshd et sudo, dans un systemd à lui, sur une copie
## jetable de cette machine. Root et systemd requis ; trois minutes. En CI : agent.yml, sur la machine même.
test-security-agent: ## Le Security Agent sur un vrai hôte Linux : connexions, sudo, attaques, journal effacé (root et systemd, ADR-0251)
	scripts/ci/test-security-agent.sh

## Le chart Kubernetes (ADR-0241). Helm est épinglé ; les bancs demandent Docker et les images de
## scripts/ci/fetch-helm-test-images.sh.
HELM_VERSION ?= v4.3.3
HELM ?= $(or $(shell command -v helm 2>/dev/null),$(shell $(GO) env GOPATH)/bin/helm)
HELM_TESTS ?= ^TestHelm
helm-tool: ## Installe Helm à la version épinglée (ADR-0241)
	GOWORK=off $(GO) install helm.sh/helm/v4/cmd/helm@$(HELM_VERSION)
test-helm: proto-gen ## Le chart Kubernetes : refus, règles réseau, installation et pannes sur k3s (Docker et Helm requis, ADR-0241)
	HELM=$(HELM) HELM_REQUIRED=1 HELM_CLUSTER_TEST=1 $(GO) test ./test/integration/ -run '$(HELM_TESTS)' -v -count=1 -timeout=1800s

vuln: proto-gen ## Vulnérabilités connues : govulncheck sur chaque module et npm audit strict (ADR-0052)
	@set -e; for m in $$(awk '/^use \(/{f=1;next} f&&/\)/{exit} f{print $$1}' go.work); do \
		echo "govulncheck $$m"; $(GO) run $(GOVULNCHECK) -C $$m ./...; \
	done
	node --test scripts/npm-audit-gate.test.mjs
	cd web/admin-ui && node ../../scripts/npm-audit-gate.mjs
	cd web/user-portal && node ../../scripts/npm-audit-gate.mjs
	cd web/packages/icons && node ../../../scripts/npm-audit-gate.mjs

## Vérifie les déclarations de licence et la conservation des notices tierces.
license-check: ## Déclarations de licence et notices tierces conservées
	bash scripts/check-license-metadata.sh

## Vérifie que les deux index de docs/adr/README.md disent la vérité sur les fichiers d'ADR :
## chaque ADR rangé une seule fois, compteurs, ordre, index numérique trié et de même catégorie.
## Le banc éprouve d'abord le contrôle : chaque écart introduit dans une copie doit être refusé.
adr-index-check: ## Index des ADR cohérent avec docs/adr (catégories, compteurs, index numérique)
	python3 scripts/test-check-adr-index.py
	python3 scripts/check-adr-index.py

## Construit et démarre la pile docker-compose réelle (deploy/docker-compose, ADR-0033) et
## y joue le parcours du MVP sur les seuls ports publiés. Docker requis ; quelques minutes.
test-compose: proto-gen ## Pile docker-compose réelle et parcours du MVP (Docker requis, ADR-0033)
	deploy/docker-compose/test-redis-config.sh
	COMPOSE_TEST=1 $(GO) test ./test/integration/ -run TestCompose -v -count=1 -timeout=1200s

## Lance les tests PostgreSQL réels (postgres_store_test.go +
## postgres_flow_test.go). Nécessite une base PostgreSQL accessible via
## TEST_DATABASE_URL (voir NOTES_SANDBOX.md pour comment elle a été
## mise en place et vérifiée dans ce sandbox).
##
## Purge la base avant CHAQUE phase, systématiquement — pas une
## suggestion dans la doc à exécuter à la main. Raison structurelle, pas
## cosmétique, et une seule purge en tête de cible ne suffit pas : les
## tests *_store_test.go ci-dessous écrivent eux-mêmes des lignes
## directement (policies, users, sessions...), et ils tournent avant
## postgres_flow_test.go dans cette même invocation. Or
## AuthorizationService.BootstrapAdminPolicy ne bootstrape "platform-admin"
## que sur un magasin de politiques entièrement vide, par conception
## (voir son commentaire de doc) — une seule ligne de policies laissée
## par TestPostgresStore_CreateThenForRoles_RoundTrips (ou n'importe quel
## autre test *_store_test.go écrivant dans `policies`) suffit à faire
## échouer TestPostgresFlow_PolicySurvivesAuthorizationProcessRestart sur
## un 403 qui n'a rien à voir avec un vrai bug. D'où la seconde purge
## juste avant la ligne `test/integration`, pas seulement une au début.
##
## `approval_hierarchy_state` n'est pas purgée : son unique ligne vient d'une
## migration, jouée une seule fois ; sans elle, le Workflow Service répond 503.
test-postgres: proto-gen ## Tests PostgreSQL réels, base purgée à chaque phase (TEST_DATABASE_URL requis)
	@if [ -z "$$TEST_DATABASE_URL" ]; then \
		echo "TEST_DATABASE_URL non défini — voir NOTES_SANDBOX.md"; exit 1; \
	fi
	@command -v psql >/dev/null 2>&1 || { echo "psql introuvable — nécessaire pour purger la base avant les tests PostgreSQL (voir NOTES_SANDBOX.md)"; exit 1; }
	$(GO) test ./services/access/workflow-service/internal/infrastructure/... -run TestPostgres -v -count=1
	psql "$$TEST_DATABASE_URL" -v ON_ERROR_STOP=1 -c "TRUNCATE policies, privileged_accounts, vault_secrets, vault_scope_grants, users, oidc_login_attempts, session_workflow_outbox, session_shadow_audit_outbox, session_metadata_unattested, sessions, approver_hierarchy, workflow_requests, workflow_approvals, workflow_audit_outbox, audit_events, alert_outbox, session_alerts, session_alert_detection_outbox, mfa_challenges, mfa_action_challenges, mfa_action_grants, mfa_enrollment_codes, mfa_webauthn_credentials, trusted_devices, identity_provider_bindings RESTART IDENTITY CASCADE;"
	$(GO) test ./services/vault/password-vault/internal/infrastructure/... -run TestPostgres -v -count=1
	$(GO) test ./services/access/authorization/internal/infrastructure/... -run TestPostgres -v -count=1
	$(GO) test ./services/proxy/agent-control/internal/infrastructure/... -run TestPostgres -v -count=1
	$(GO) test ./services/recording-audit/host-telemetry/internal/infrastructure/... -run TestPostgres -v -count=1
	$(GO) test ./services/access/authentication/internal/infrastructure/... -run TestPostgres -v -count=1
	$(GO) test ./services/access/session-broker/internal/infrastructure/... -run TestPostgres -v -count=1
	$(GO) test ./services/recording-audit/audit-service/internal/application/... ./services/recording-audit/audit-service/internal/infrastructure/... -run TestPostgres -v -count=1
	$(GO) test ./services/recording-audit/command-recorder/internal/infrastructure/... -run TestPostgres -v -count=1
	$(GO) test ./services/recording-audit/video-recorder/internal/infrastructure/... -run TestPostgres -v -count=1
	psql "$$TEST_DATABASE_URL" -v ON_ERROR_STOP=1 -c "TRUNCATE policies, privileged_accounts, vault_secrets, vault_scope_grants, users, oidc_login_attempts, session_workflow_outbox, session_shadow_audit_outbox, session_metadata_unattested, sessions, approver_hierarchy, workflow_requests, workflow_approvals, workflow_audit_outbox, audit_events, alert_outbox, session_alerts, session_alert_detection_outbox, mfa_challenges, mfa_action_challenges, mfa_action_grants, mfa_enrollment_codes, mfa_webauthn_credentials, trusted_devices, identity_provider_bindings, video_recording_segments, video_recordings RESTART IDENTITY CASCADE;"
	$(GO) test ./test/integration/... -run TestPostgresFlow -v -count=1 -timeout=900s
	$(GO) test ./test/integration/... -run TestScreenFlow -v -count=1 -timeout=300s

## Les images : celle d'OpenBastion (cible runtime) et l'image PostgreSQL 16 durcie, analysées par
## Trivy (ADR-0060) ; échoue sur toute vulnérabilité HIGH ou CRITICAL corrigée ailleurs, sauf celles
## acceptées par écrit dans .trivyignore.yaml (par chemin, avec une date d'expiration).
## TRIVY : le binaire, vérifié contre son empreinte (la CI le fait) ; Docker requis.
TRIVY ?= trivy
scan-images: scan-postgres-image ## Images runtime et postgres:16 analysées par Trivy, HIGH/CRITICAL = échec (TRIVY=<binaire>, ADR-0060)
	docker build --progress=plain -f deploy/docker-compose/Dockerfile --target runtime --build-arg VERSION=$(BUILD_VERSION) --build-arg SOURCE_REVISION=$(GIT_SHA_FULL) --build-arg SOURCE_REPOSITORY=$(SOURCE_REPOSITORY) -t openbastion:scan .
	@for bin in openbastion-cli openbastion-pki api-gateway audit-service ssh-proxy password-vault; do \
		got=$$(docker run --rm --entrypoint /usr/local/bin/$$bin openbastion:scan version --short); \
		[ "$$got" = "$(BUILD_VERSION)" ] || { echo "$$bin : version $$got ≠ $(BUILD_VERSION)"; exit 1; }; \
		echo "$$bin : $$got"; \
	done
	$(TRIVY) image --quiet --scanners vuln --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 --ignorefile .trivyignore.yaml openbastion:scan

scan-postgres-image: ## Image PostgreSQL 16 durcie seule, analysée par Trivy (ADR-0060)
	docker build --progress=plain -f deploy/docker-compose/postgres/Dockerfile -t openbastion-postgres:scan .
	$(TRIVY) image --quiet --scanners vuln --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 --ignorefile .trivyignore.yaml openbastion-postgres:scan

## Crée, dans $(PKI_DIR), une autorité et l'identité de chaque service (ADR-0010).
## Pour le développement et les petits déploiements ; en production, l'émission est
## celle de l'organisation, avec la même forme d'identité (docs/administration/ §PKI).
## Relancer renouvelle les certificats (7 jours) et conserve l'autorité : les services
## en cours les reprennent sans redémarrage. $(PKI_DIR) est ignoré par git.
pki: ## Autorité et identités de développement dans PKI_DIR (.pki ; ADR-0010, jamais commité)
	$(GO) run ./pkg/mtls/cmd/openbastion-pki all --dir $(PKI_DIR)

## Lance chaque service en local.
## Sous mTLS (défaut), lancer d'abord `make pki`.
run-vault: ## Lance le Password Vault en local (mTLS ; INTERNAL_TLS=disabled en dev)
	$(call tls,password-vault) $(GO) run ./services/vault/password-vault/cmd/password-vault
run-audit: ## Lance l'Audit Service en local
	$(call tls,audit-service) $(GO) run ./services/recording-audit/audit-service/cmd/audit-service
run-authorization: ## Lance le service Authorization en local
	$(call tls,authorization) $(GO) run ./services/access/authorization/cmd/authorization
run-authentication: ## Lance le service Authentication en local
	$(call tls,authentication) $(GO) run ./services/access/authentication/cmd/authentication
# RECORDING_POLICY vaut « required » par défaut (ADR-0008) : sans RECORDER_URL, le proxy refuse de démarrer.
# « best-effort » (développement uniquement) doit être demandé explicitement.
# BREAKGLASS_ENABLED=true autorise ce proxy à honorer un break-glass (ADR-0009), voir run-broker.
# Sous mTLS, l'identité du proxy est celle de son certificat : ne pas fixer PROXY_SERVICE_ID.
run-ssh-proxy: ## Lance le SSH Proxy en local (enregistrement requis : RECORDER_URL, ADR-0008)
	$(call tls,ssh-proxy) RECORDER_URL=$(RECORDER_URL) \
		$(GO) run ./services/proxy/ssh-proxy/cmd/ssh-proxy
# TARGET_TLS_ROOTS_FILE is an explicit trust bundle for graphical targets; no system roots are implicit.
run-rdp-vnc-proxy: ## Lance le proxy RDP/VNC en local (TARGET_TLS_ROOTS_FILE explicite)
	$(call tls,rdp-vnc-proxy) TARGET_TLS_ROOTS_FILE=$(TARGET_TLS_ROOTS_FILE) \
		$(GO) run ./services/proxy/rdp-vnc-proxy/cmd/rdp-vnc-proxy
# KUBERNETES_ENABLED=true : sans lui, le proxy refuse chaque session (ADR-0238).
run-kubernetes-proxy: ## Lance le Kubernetes Proxy en local (shell dans un pod, ADR-0238)
	$(call tls,kubernetes-proxy) KUBERNETES_ENABLED=true \
		$(GO) run ./services/proxy/kubernetes-proxy/cmd/kubernetes-proxy
# Les agents viennent sur AGENT_LISTEN (:8443) ; AGENT_PUBLIC_ENDPOINT est l'adresse à laquelle ils le joignent.
run-agent-control: ## Lance Agent Control en local (les agents des sites isolés, ADR-0250)
	$(call tls,agent-control) AGENT_PUBLIC_ENDPOINT=$${AGENT_PUBLIC_ENDPOINT:-localhost:8443} \
		$(GO) run ./services/proxy/agent-control/cmd/agent-control
# Les Security Agents viennent sur HOST_AGENT_LISTEN (:8444) ; HOST_AGENT_PUBLIC_ENDPOINT est l'adresse à laquelle ils le joignent.
run-host-telemetry: ## Lance Host Telemetry en local (ce que disent les Security Agents, ADR-0251)
	$(call tls,host-telemetry) HOST_AGENT_PUBLIC_ENDPOINT=$${HOST_AGENT_PUBLIC_ENDPOINT:-localhost:8444} \
		$(GO) run ./services/recording-audit/host-telemetry/cmd/host-telemetry
# DATABASE_ENGINES nomme les moteurs servis ; vide, le proxy n'en ouvre aucun (ADR-0237). Les clients natifs
# demandent en plus DATABASE_NATIVE_* (ADR-0139, docs/deployment/configuration.md), lues dans l'environnement.
run-database-proxy: ## Lance le Database Proxy en local (PostgreSQL, MySQL, MariaDB, Redis, Valkey, MongoDB, SQL Server ; TARGET_TLS_ROOTS_FILE explicite, ADR-0237)
	$(call tls,database-proxy) DATABASE_ENGINES=postgresql,mysql,redis,mongodb,sqlserver TARGET_TLS_ROOTS_FILE=$(TARGET_TLS_ROOTS_FILE) \
		$(GO) run ./services/proxy/database-proxy/cmd/database-proxy
run-recorder: ## Lance le Command Recorder en local
	$(call tls,command-recorder) \
		$(GO) run ./services/recording-audit/command-recorder/cmd/command-recorder
run-video-recorder: ## Lance le Video Recorder en local
	$(call tls,video-recorder) \
		$(GO) run ./services/recording-audit/video-recorder/cmd/video-recorder
# BREAKGLASS_MAX_MINUTES=30 active le break-glass (ADR-0009) ; absent ou 0 : désactivé.
# Une demande break-glass attend l'accord d'une autre personne (ADR-0011) :
# BREAKGLASS_APPROVAL=required (défaut) | disabled (mode faible, annoncé),
# BREAKGLASS_APPROVAL_WINDOW_MINUTES=15 (défaut, 1 à 1440).
# BREAKGLASS_NOTIFY_URL=https://… prévient un canal (webhook) des demandes break-glass
# (ADR-0012) ; absent : aucune notification. L'URL est un SECRET : jamais journalisée.
# https exigé, sauf vers une adresse de boucle locale (développement).
# BREAKGLASS_MAX_PENDING_PER_REQUESTER=3 (défaut, 1 à 100) : demandes break-glass en attente
# par demandeur ; au-delà, 429 (ADR-0013). Pas de valeur « illimité ».
# BREAKGLASS_NOTIFY_SECRET=$$(openssl rand -hex 32) signe le webhook (X-OpenBastion-Signature) ;
# 32 octets au moins, et seulement avec BREAKGLASS_NOTIFY_URL. Jamais journalisé.
# SESSION_READ_AUDIT_BURST (défaut 10, de 1 à 1000) et SESSION_READ_AUDIT_RATE_PER_MINUTE
# (défaut 6, de 1 à 600) bornent ce que les refus de lecture d'une session écrivent à l'audit,
# PAR UTILISATEUR et par processus (ADR-0020) ; le refus, lui, est le même. Pas de valeur
# « illimité » ni « désactivé » : une valeur invalide arrête le Broker.
run-broker: ## Lance le Session Broker en local (variables du break-glass commentées au-dessus de la cible)
	$(call tls,session-broker) \
		$(GO) run ./services/access/session-broker/cmd/session-broker
run-workflow-service: ## Lance le Workflow Service en local
	$(call tls,workflow-service) \
		$(GO) run ./services/access/workflow-service/cmd/workflow-service
# Le listener public de la Gateway reste en HTTP (le TLS se termine à l'arête) ;
# elle a une identité pour ses appels sortants.
# SESSION_REQUEST_BURST (défaut 10, de 1 à 1000) et SESSION_REQUEST_RATE_PER_MINUTE (défaut 6,
# de 1 à 600) règlent le budget de POST /sessions PAR UTILISATEUR, par processus (ADR-0014) ;
# une valeur invalide arrête la Gateway. Pas de valeur « illimité ».
# SESSION_ACTION_BURST (défaut 10, de 1 à 1000) et SESSION_ACTION_RATE_PER_MINUTE (défaut 6,
# de 1 à 600) règlent le budget, par utilisateur et par processus, de approve, reject,
# connect et terminate (DELETE /sessions/{id}) — un seul seau pour les quatre, distinct du
# précédent (ADR-0016, ADR-0017).
# Les limites PAR ADRESSE (login : CLIENT_LOGIN_BURST 5 / CLIENT_LOGIN_RATE_PER_MINUTE 1 ;
# requêtes authentifiées : CLIENT_REQUEST_BURST 60 / CLIENT_REQUEST_RATE_PER_MINUTE 60) ont
# ces défauts-là, réglables, jamais « illimités ». Derrière un reverse proxy, TRUSTED_PROXY_CIDRS
# (adresses ou réseaux CIDR, séparés par des virgules) déclare qui peut dire quel est le client
# par X-Forwarded-For ; absente : personne, l'adresse du pair fait foi (ADR-0015). 0.0.0.0/0 et
# les valeurs douteuses arrêtent la Gateway.
run-gateway: ## Lance l'API Gateway en local (écoute publique en HTTP, TLS terminé à l'arête)
	$(call tls,api-gateway) \
		$(GO) run ./services/access/api-gateway/cmd/api-gateway

clean: ## Vide les caches de construction et de tests de Go
	$(GO) clean -cache -testcache

include tools/sbx/sbx.mk

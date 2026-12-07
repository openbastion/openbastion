# Agents dans Docker Sandboxes (ADR-0182) : un worktree git et une microVM par rôle.
# Inclus par le Makefile ; la logique vit dans tools/sbx/sbx-env.sh (testée par sbx-env_test.sh).
# Guide : docs/development/sbx-sandboxes.md.

BRANCH ?=
BASE ?= main
WORKTREE_BASE ?=
FORCE ?= false
DELETE_BRANCH ?= false
DETACH ?= false

SBX_ENV = BRANCH="$(BRANCH)" BASE="$(BASE)" WORKTREE_BASE="$(WORKTREE_BASE)" FORCE="$(FORCE)" \
	DELETE_BRANCH="$(DELETE_BRANCH)" DETACH="$(DETACH)" bash tools/sbx/sbx-env.sh

.PHONY: sbx-check-tools up-backend up-frontend sbx-names ssh-setup ssh-backend ssh-frontend sbx-list sbx-status sbx-logs clean-backend clean-frontend

sbx-check-tools: ## [sbx] Vérifie git, sbx, jq et les deux kits
	@$(SBX_ENV) check-tools

up-backend: ## [sbx] Worktree de BRANCH et sandbox du kit backend (BRANCH=feat/x [BASE=main] [DETACH=true])
	@$(SBX_ENV) up backend

up-frontend: ## [sbx] Worktree de BRANCH et sandbox du kit frontend (BRANCH=feat/y [BASE=main] [DETACH=true])
	@$(SBX_ENV) up frontend

sbx-names: ## [sbx] Affiche le worktree et le nom de sandbox que BRANCH donne aux deux rôles
	@$(SBX_ENV) names backend
	@$(SBX_ENV) names frontend

ssh-setup: ## [sbx] Écrit la configuration SSH des sandboxes (hôtes <nom>.sbx, pour VS Code Remote-SSH)
	@sbx setup ssh

ssh-backend: ## [sbx] Ouvre un shell SSH dans la sandbox backend de BRANCH
	@ssh "$$($(SBX_ENV) names backend | sed -n 's/^sandbox=//p').sbx"

ssh-frontend: ## [sbx] Ouvre un shell SSH dans la sandbox frontend de BRANCH
	@ssh "$$($(SBX_ENV) names frontend | sed -n 's/^sandbox=//p').sbx"

sbx-list: ## [sbx] Liste les worktrees git et les sandboxes
	@echo "== worktrees git"; git worktree list
	@echo "== sandboxes"; sbx ls

sbx-status: ## [sbx] État du démon sbx et des sandboxes
	@sbx daemon status
	@sbx ls

sbx-logs: ## [sbx] Les 50 dernières lignes du journal du démon sbx
	@sbx daemon logs --tail 50

clean-backend: ## [sbx] Supprime la sandbox et le worktree backend de BRANCH ([FORCE=true] [DELETE_BRANCH=true])
	@$(SBX_ENV) clean backend

clean-frontend: ## [sbx] Supprime la sandbox et le worktree frontend de BRANCH ([FORCE=true] [DELETE_BRANCH=true])
	@$(SBX_ENV) clean frontend

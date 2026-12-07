# Agents dans Docker Sandboxes (`sbx`)

Faire travailler plusieurs agents Claude Code en parallèle sur OpenBastion, chacun isolé : une branche, un `git worktree` et une microVM Docker Sandboxes par agent. La décision et ses limites sont dans l'[ADR-0182](../adr/0182-les-agents-travaillent-chacun-dans-un-worktree-et-une-microvm-sbx.md).

| Élément | Où |
|---|---|
| Kits sbx (mixins au format v3 de `docker/sandbox-kit-spec`) | `kits/openbastion-backend/`, `kits/openbastion-frontend/` |
| Hook de périmètre d'écriture (`PreToolUse` de Claude Code) | `.claude/hooks/check-scope.sh`, déclaré dans `.claude/settings.json` |
| Worktrees et sandboxes | `tools/sbx/sbx-env.sh`, cibles `make` de `tools/sbx/sbx.mk` (marquées `[sbx]` dans `make help`) |
| Bancs d'essai | `make agent-tooling-test` (en CI, job « Changes ») |

## Prérequis

- `sbx` 0.55 ou plus récent, connecté (`sbx login`), et la virtualisation matérielle (`sbx diagnose`). Sous Linux et WSL2, l'utilisateur devrait appartenir au groupe `kvm` ; `sbx diagnose` dit si c'est nécessaire.
- `git` et `jq` sur l'hôte ; `make sbx-check-tools` vérifie les deux, `sbx` et les kits.
- Les identifiants de Claude : `sbx setup` les importe, ou `sbx secret set`. Pour `gh` dans une sandbox, un **jeton à grain fin** limité au dépôt (contenu et pull requests en écriture), jamais un jeton classique à portée `repo` complète.

## Démarrer deux agents

Un agent par rôle, **chacun sur sa propre branche** : git refuse d'extraire une branche dans deux worktrees, et `make` le dit avant lui.

```sh
make up-backend  BRANCH=feat/rdp-proxy
make up-frontend BRANCH=feat/webauthn-wizard DETACH=true
```

Chaque commande :

1. récupère `origin/$(BASE)` (`main` par défaut) ;
2. crée la branche depuis `origin/main` et son worktree à côté du dépôt (`../openbastion-backend-feat--rdp-proxy`), ou reprend un worktree existant s'il est sur la même branche ;
3. lance `sbx run --name ob-backend-feat--rdp-proxy --kit ./kits/openbastion-backend claude <worktree>`. Sans `DETACH=true`, la session de l'agent s'ouvre dans le terminal.

Refusés avant tout effet : `BRANCH` absente, `main` (ou `BASE`), un nom de branche invalide, un nom de sandbox de plus de 63 caractères, une branche déjà extraite ailleurs, un worktree existant sur une autre branche.

`make sbx-names BRANCH=…` affiche le worktree et le nom de sandbox qu'une branche donne aux deux rôles ; `WORKTREE_BASE=<dossier>` place les worktrees ailleurs.

## Ce que chaque kit apporte

La charge de travail `claude` de sbx (Debian 13, Docker, git, gh, jq) n'a ni Go ni Node.

| | Backend | Frontend |
|---|---|---|
| Outils | Go, buf, protoc-gen-go, protoc-gen-go-grpc (versions de la CI et de `make proto-tools`) | Node et npm (version de la CI) |
| Périmètre d'écriture (`CLAUDE_ALLOWED_PATHS`) | `services pkg cli proto test tools deploy scripts docs .agents NOTES_SANDBOX.md Makefile go.work go.work.sum buf.yaml buf.gen.yaml .github` | `web docs .agents NOTES_SANDBOX.md` |
| Réseau autorisé | modules Go et base de vulnérabilités, GitHub, registres Docker Hub et GHCR, paquets Debian et Alpine | registre npm, navigateurs Playwright, paquets Debian, GitHub |
| Contexte donné à l'agent | `AGENTS.md`, `make proto-gen` d'abord, PostgreSQL par `docker run postgres:16`, pas de `@latest` | npm seulement, `make ui-test ui-build`, Playwright, jetons du design system |

Tout autre accès réseau est refusé. Un refus se lit dans `sbx policy log` ; il s'ajoute à la liste `network-policy` du kit plutôt que d'être contourné.

Un autre périmètre, le temps d'une sandbox : `sbx run … --kit-arg allowedPaths=web:docs`. Le périmètre se fixe à la création de la sandbox.

`make agent-tooling-test` échoue si une version d'un kit diverge de `GO_VERSION` ou `NODE_VERSION` d'un workflow, ou de `BUF_VERSION`, `PROTOBUF_GO_VERSION`, `PROTOBUF_GRPC_VERSION` du `Makefile` : on met à jour les deux dans le même commit.

## Le hook de périmètre

`.claude/hooks/check-scope.sh` est lu par Claude Code avant chaque `Edit`, `Write`, `MultiEdit`, `NotebookEdit` et `Bash`. Sans `CLAUDE_ALLOWED_PATHS` (sur l'hôte, hors des kits), il ne fait rien. Avec, il refuse (code 2) une écriture hors du périmètre : outils d'édition, redirections, `sed -i`, `tee`, `rm`, `mv`, `cp`, `gofmt -w`, `git apply`, `git clean` (sauf `-n`), `git reset --hard`, un interpréteur qui lit son programme sur l'entrée standard ou en ligne (`bash -c`, `python3 -c`, `python3 -`, `node -`), et toute cible qu'il ne peut pas résoudre (`> "$HOME/x"`). Une panne du contrôle (JSON illisible, entrée sans `tool_name`, `jq` absent, erreur du script) **refuse**. Une commande de plus de 16 Kio, corps de heredoc exclus, est refusée : son lexer est quadratique, et un hook qui dépasse son délai dans Claude Code laisse passer l'appel ; un gros fichier s'écrit avec `Write`.

C'est un **garde-fou, pas une frontière** : il ne lit pas ce que fait `make`, un script du dépôt ou un programme compilé. La frontière est la microVM et sa politique réseau ; la revue de la pull request reste le contrôle final.

## VS Code

```sh
make ssh-setup                              # sbx setup ssh : hôtes <sandbox>.sbx dans ~/.ssh/config
make ssh-backend BRANCH=feat/rdp-proxy      # un shell dans la sandbox
```

Dans VS Code : `Remote-SSH: Connect to Host…`, puis `ob-backend-feat--rdp-proxy.sbx`.

Un serveur de développement de la sandbox, vu du navigateur de l'hôte (il doit écouter sur `0.0.0.0`) :

```sh
sbx port publish ob-frontend-feat--webauthn-wizard 5173:5173
```

## Superviser et nettoyer

```sh
make sbx-list                                           # worktrees git et sandboxes
make sbx-status                                         # démon sbx et sandboxes
make sbx-logs                                           # 50 dernières lignes du journal du démon
make clean-backend BRANCH=feat/rdp-proxy DELETE_BRANCH=true
```

`clean-*` supprime la sandbox (`sbx rm --force`), puis le worktree, puis, avec `DELETE_BRANCH=true`, la branche si elle est fusionnée. Un worktree qui contient des modifications non commitées est **refusé** : rien n'est supprimé. `FORCE=true` abandonne ces modifications et supprime une branche non fusionnée. `sbx stop <sandbox>` met une sandbox en pause sans rien perdre.

## Limites

- **Les agents ne se parlent pas** : `SendMessage` et la liste des sessions de Claude Code ne traversent pas les microVM. La coordination passe par les branches, les pull requests et l'utilisateur.
- **Le hook est contournable** par un programme qu'il ne lit pas (voir ci-dessus).
- **Les images des kits se construisent sur la machine** à la première utilisation : plusieurs minutes pour le backend (chaîne Go, buf et greffons compilés).
- **Les tests qui demandent KVM** (`make test-rdp-windows`) ne tournent pas dans une sandbox ; ils restent en CI.
- Les commandes `sbx kit` et `sbx setup` sont marquées expérimentales par sbx : leur format peut changer.

# ADR-0182 — Les agents travaillent chacun dans un worktree et une microVM sbx, sous un hook de périmètre qui refuse en cas de doute

**Statut** `Accepté` · 7 décembre 2026, sur instruction du propriétaire du projet (« Intègre les étapes de 7 à 9 [de la procédure de configuration VS Code, sbx et Claude] dans le projet en corrigeant les problèmes relevés, également le make help qui n'est pas exhaustif »)

**Contexte**

- Le propriétaire fait travailler plusieurs agents Claude Code en parallèle sur le dépôt, et les isole dans des microVM Docker Sandboxes (`sbx`, version 0.55). Sa procédure (étapes 7 à 9) propose deux kits, un hook `PreToolUse` qui borne les écritures d'un agent, et un `Makefile` qui crée un worktree et une sandbox par agent.
- **Relevé sur la procédure, avant intégration** :
  - **Kits** : le schéma (`role:`, `env:`, `networkPolicy`, `agentContext`, `setup`) n'est pas celui que `sbx` lit (format v3 de `docker/sandbox-kit-spec`, décodage strict). `sbx run --kit fichier.yaml` est refusé : un kit est un répertoire. Les outils sont en `@latest`, `CGO_ENABLED=0` empêche `go test -race`, `pnpm` remplace `npm`, `xrdp` et `freerdp2` ne servent à rien, et la liste réseau ne couvre ni les images Docker des tests ni les dépôts des modules. La charge de travail `claude` de sbx n'a **ni Go ni Node** : aucun des deux kits ne construisait le dépôt.
  - **Hook** : 19 des 46 cas du banc écrit pour cet ADR échouent sur sa version. Le motif `" "|\t|\r)` reconnaît les lettres `t` et `r` comme séparateurs. Un heredoc sans `<<<` remet `BASH_REMATCH` à zéro et le script sort en 1, code que Claude Code **laisse passer** : seul le code 2 bloque. `python3 - <<EOF`, `bash -s`, `git clean -fd` et `git reset --hard` passent.
  - **Makefile** : `SHELL` et `.DEFAULT_GOAL` posés pour tout le `Makefile`, `check-tools` défini deux fois, une même `BRANCH` pour les deux rôles (git refuse d'extraire une branche dans deux worktrees), `sbx ls -a` et `sbx ports` qui n'existent pas, et un nettoyage qui demande une confirmation interactive.
  - **`make help`** lit les descriptions `## ` en fin de ligne de cible ; aucune des 38 cibles existantes n'en avait (leurs commentaires sont au-dessus), et `run-workflow-service` manquait à `.PHONY`.
- Les agents d'une microVM ne voient pas les sessions de l'hôte : `SendMessage` ne traverse pas la frontière.

**Décision**

1. **Deux kits, au format réel** : `kits/openbastion-backend/` et `kits/openbastion-frontend/`, des mixins v3, avec chacun sa recette (`*.dockerfile`) :
   - backend : Go, buf, protoc-gen-go et protoc-gen-go-grpc ; frontend : Node et npm. Les versions sont celles de la CI (`GO_VERSION`, `NODE_VERSION`) et de `make proto-tools`, en arguments de kit ; les recettes vérifient la version installée.
   - le périmètre d'écriture, en argument `allowedPaths` posé dans `CLAUDE_ALLOWED_PATHS` ;
   - une liste réseau fermée (`network-policy@1`), construite sur ce que les cibles du `Makefile` atteignent, y compris les domaines des modules Go, puisque le `Makefile` exporte `GOPROXY=direct` ;
   - un contexte d'agent (`agent-context@2`) qui renvoie à `AGENTS.md` et dit ce que la sandbox ne sait pas faire.
2. **Le hook de périmètre** (`.claude/hooks/check-scope.sh`, déclaré dans `.claude/settings.json`, désormais suivis par git) est la version de la procédure, corrigée :
   - **fail-closed** : toute sortie en erreur autre que 2 devient 2 (piège `EXIT`) ; `jq` absent, entrée illisible ou sans `tool_name` : refus ;
   - **une commande de plus de 16 Kio**, corps de heredoc exclus, est refusée. Le lexer est quadratique (mesuré : 3,6 s pour 10 Kio, 14 s pour 20 Kio, 54 s pour 40 Kio), et un hook qui dépasse son délai dans Claude Code laisse passer l'appel : la borne garde le contrôle sous le délai ;
   - les recherches `printf … | grep -q` deviennent `grep -q … <<<` : sous `pipefail`, un `grep -q` qui sort tôt fait échouer `printf` (SIGPIPE), et l'écriture détectée passait (shellcheck SC2337) ;
   - le lexer reconnaît la tabulation et le retour chariot, et plus les lettres ;
   - les heredocs sont lus correctement ;
   - un interpréteur qui lit son programme sur l'entrée standard est refusé, ainsi que `git clean` (sauf `-n`) et `git reset --hard`.
   - Sans `CLAUDE_ALLOWED_PATHS`, il ne fait rien : l'hôte n'est pas concerné.
3. **Un worktree et une sandbox par rôle** : `tools/sbx/sbx-env.sh`, appelé par `tools/sbx/sbx.mk`, inclus par le `Makefile` sans en changer le shell. `make up-backend BRANCH=…` et `make up-frontend BRANCH=…`. Sont refusés avant tout effet :
   - une `BRANCH` absente, `main` ou la base ;
   - un nom invalide, ou un nom de sandbox de plus de 63 caractères ;
   - une branche déjà extraite ailleurs : un rôle par branche ;
   - un worktree existant sur une autre branche.
   - `clean-*` refuse un worktree non commité, sauf `FORCE=true`, et ne supprime une branche non fusionnée qu'avec `FORCE=true`.
4. **`make help` est exhaustif et le reste** : chaque cible a sa description sur sa propre ligne, `make` seul affiche l'aide, et `make help-check` échoue si une cible n'a pas de description, n'est pas `.PHONY`, ou si un nom `.PHONY` n'est défini nulle part.
5. **`make agent-tooling-test`**, dans le job `Changes` de la CI (hermétique, toujours exécuté), lance :
   - le banc du hook ;
   - le banc de `sbx-env.sh` ;
   - `help-check` ;
   - l'égalité des versions des kits avec chaque workflow et avec le `Makefile`.

**Conséquences**

- (+) Le hook refuse ce que la procédure laissait passer : 46 cas, dont 19 échouent sur sa version. Contre-épreuves : 10 échecs si l'on remet le lexer d'origine, 3 sans le piège `EXIT`, 1 sans la borne de 16 Kio, 2 sans le refus d'une entrée sans `tool_name`. shellcheck (avertissements) ne relève plus rien sur les cinq scripts.
- (+) `sbx-env.sh` : 28 cas sur un vrai dépôt git avec un faux `sbx`. 10 mutations, 10 attrapées : une branche par rôle, le refus de `main`, le refus d'un nettoyage non commité, `rm --force`, `branch -d`, `--no-track`, le worktree sur une autre branche, la borne de 63, `--detach`, le kit absent.
- (+) `help-check` attrape une cible sans description ou hors `.PHONY`, et le contrôle des versions attrape un `BUF_VERSION` ou un `GO_VERSION` divergent dans un seul workflow (contre-épreuves faites sur des copies).
- (+) `make help` liste les 53 cibles.
- (+) **Essai réel** des deux kits dans sbx 0.55 : voir la section Mise en œuvre.
- (−) Une commande de plus de 16 Kio hors heredoc est refusée, même légitime ; l'agent passe par `Write`. Un lexer linéaire lèverait la borne.
- (−) **Le hook est un garde-fou, pas une frontière** : il ne lit pas ce que font `make`, un script du dépôt ou un binaire. La frontière est la microVM et sa liste réseau ; la revue de la pull request reste le contrôle final.
- (−) `make` seul affiche maintenant l'aide au lieu de la version (`make version` la donne). Aucun workflow ni script n'appelait `make` sans cible.
- (−) Les kits dépendent de `sbx kit`, marqué expérimental par sbx ; un changement de format les cassera, et `sbx kit validate` le dira.
- (−) La liste réseau du backend est un relevé : un module d'un nouveau domaine sera refusé, jusqu'à ce qu'il y soit ajouté.
- (−) Les images des kits se construisent sur la machine à la première utilisation : plusieurs minutes pour le backend.
- (−) Les agents de deux microVM ne se parlent pas ; la coordination passe par les branches et les pull requests.

**Alternatives envisagées**

- **`sbx run --clone`** (une copie privée du dépôt dans la sandbox) au lieu d'un worktree : écarté pour l'instant. Le travail ne serait pas visible depuis l'hôte, ni ouvrable dans VS Code sans SSH, et la procédure du propriétaire est construite sur les worktrees.
- **Les `define` de make de la procédure** : écartés pour un script bash. Il se teste avec un faux `sbx` et n'impose pas `SHELL := bash` à tout le `Makefile`.
- **Une image de base propre (`template`) au lieu d'un mixin** : écartée. Le mixin garde la charge de travail `claude` maintenue par sbx et n'ajoute que ce qui manque.
- **Rendre le hook bloquant pour tout programme non lu** (`make`, scripts) : écarté. L'agent ne pourrait plus construire ni tester ; la microVM est la vraie frontière.
- **`GOPROXY=https://proxy.golang.org` dans la sandbox** : écarté. La sandbox doit construire comme le `Makefile` et la CI ; changer le mode de résolution des modules se décide à part, pour tout le dépôt.

**Mise en œuvre**

- `kits/openbastion-backend/`, `kits/openbastion-frontend/` (descripteur et recette) ; `sbx kit validate` : valides.
- `.claude/hooks/check-scope.sh`, `.claude/hooks/check-scope_test.sh`, `.claude/settings.json` ; `.gitignore` suit ces fichiers et ignore `.sbx/`.
- `tools/sbx/sbx-env.sh`, `tools/sbx/sbx-env_test.sh`, `tools/sbx/sbx.mk`, `tools/sbx/check-kit-versions.sh`, `scripts/make-help.awk` ; `Makefile` : descriptions, `help`, `help-check`, `agent-tooling-test`, `run-workflow-service` dans `.PHONY`.
- `.github/workflows/ci.yml` : étape `Agent tooling` du job `Changes`.
- Guide : [`docs/development/sbx-sandboxes.md`](../development/sbx-sandboxes.md).
- **Essai réel** (sbx 0.55.0, WSL2) : sandbox backend : `go version` donne 1.27.4, buf 1.75.0, protoc-gen-go 1.36.4, protoc-gen-go-grpc 1.5.1, `CLAUDE_ALLOWED_PATHS` posée, le banc du hook passe dans la sandbox, `example.com` est refusé (403). Un premier `make build` y a échoué : `go.googlesource.com` refusé, parce que le `Makefile` exporte `GOPROXY=direct` ; d'où l'ajout des domaines des modules à la liste réseau. Avec cette liste, `make proto-gen` puis `make build` réussissent dans une sandbox neuve : 573 s depuis la création, téléchargement de tous les modules compris (création seule : 62 s, image en cache). Sandbox frontend : Node 24.21.0, `CLAUDE_ALLOWED_PATHS=web:docs:.agents:NOTES_SANDBOX.md` ; `npm ci` et Vitest de l'Admin UI : 428 sur 430 au second passage, 417 au premier. Chaque échec est un dépassement du délai de 5 s, sur des tests différents d'un passage à l'autre, sous une charge de 8 à 9 sur 6 cœurs ; c'est l'instabilité déjà vue sur l'hôte (NOTES_SANDBOX.md, ADR-0177). `make test` (Go) n'a pas été lancé dans la sandbox.

**Références**

- [ADR-0174 — La CI ne rejoue pas la vérification pour un changement de documentation seule](0174-la-ci-ne-tourne-pas-pour-un-changement-de-documentation-seule.md) (le job `Changes`)
- [ADR-0077 — Modulariser les workflows derrière une porte de validation stable](0077-modulariser-les-workflows-github-actions-derriere-une-porte-de-validation-stable.md)
- `docker/sandbox-kit-spec`, format v3 ; `sbx kit --help`, `sbx run --help` (0.55.0)

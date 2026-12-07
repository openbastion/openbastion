#!/usr/bin/env bash
# Banc du hook check-scope.sh (ADR-0182) : chaque cas envoie au hook l'entrée JSON que Claude
# Code lui donne, depuis un dépôt git jetable, et vérifie son code de sortie (0 : laissé passer,
# 2 : refusé). Lancé par `make agent-tooling-test`, en CI dans le job « Changes ».
#
# HOOK=<chemin> éprouve un autre script (contre-épreuve : l'ancienne version doit échouer ici).
set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
hook="${HOOK:-$here/check-scope.sh}"
# Hors de /tmp et de TMPDIR : le hook y autorise toute écriture, et tout le banc passerait.
cache="${XDG_CACHE_HOME:-$HOME/.cache}"
mkdir -p "$cache"
repo="$(mktemp -d "$cache/check-scope-test.XXXXXX")"
trap 'rm -rf "$repo"' EXIT
git -C "$repo" init -q
mkdir -p "$repo/web/admin-ui" "$repo/services/access"

fails=0
total=0

# payload TOOL CHAMP VALEUR : l'entrée d'un appel d'outil, cwd à la racine du dépôt jetable.
payload() {
  jq -cn --arg tool "$1" --arg field "$2" --arg value "$3" --arg cwd "$repo" \
    '{tool_name: $tool, cwd: $cwd, tool_input: {($field): $value}}'
}

# expect CODE NOM ENTRÉE [VAR=VALEUR…] : le hook doit sortir avec CODE.
expect() {
  local want="$1" name="$2" input="$3"
  shift 3
  local got
  printf '%s' "$input" | env CLAUDE_ALLOWED_PATHS="web:docs" "$@" bash "$hook" >/dev/null 2>&1
  got=$?
  total=$((total + 1))
  if [[ "$got" != "$want" ]]; then
    fails=$((fails + 1))
    printf 'ÉCHEC  %-62s attendu %s, obtenu %s\n' "$name" "$want" "$got"
  fi
}

bash_cmd() { payload Bash command "$1"; }

# Sans périmètre, le hook ne fait rien, quoi qu'on lui donne.
printf '%s' "$(bash_cmd 'rm -rf services')" | env -u CLAUDE_ALLOWED_PATHS bash "$hook" >/dev/null 2>&1
total=$((total + 1))
[[ $? == 0 ]] || { fails=$((fails + 1)); echo "ÉCHEC  sans périmètre, le hook doit tout laisser passer"; }

# Outils d'édition.
expect 0 "Edit dans le périmètre" "$(payload Edit file_path "$repo/web/admin-ui/App.tsx")"
expect 0 "Write relatif dans le périmètre" "$(payload Write file_path "docs/x.md")"
expect 2 "Edit hors périmètre" "$(payload Edit file_path "$repo/services/access/main.go")"
expect 2 "Write qui remonte hors périmètre" "$(payload Write file_path "$repo/web/../services/x.go")"
expect 2 "un préfixe n'est pas un dossier (webx/)" "$(payload Write file_path "$repo/webx/a")"
expect 0 "Write dans /tmp" "$(payload Write file_path "/tmp/scratch.txt")"

# Redirections et commandes qui écrivent.
expect 0 "redirection dans le périmètre" "$(bash_cmd 'echo x > web/a.txt')"
expect 2 "redirection hors périmètre" "$(bash_cmd 'echo x > services/a.txt')"
expect 2 "ajout hors périmètre" "$(bash_cmd 'echo x >> Makefile')"
expect 0 "2>&1 n'est pas une écriture" "$(bash_cmd 'go test ./... 2>&1 | tail')"
expect 2 "sed -i hors périmètre" "$(bash_cmd 'sed -i s/a/b/ services/access/main.go')"
expect 0 "sed -i dans le périmètre" "$(bash_cmd 'sed -i s/a/b/ web/admin-ui/App.tsx')"
expect 2 "tee hors périmètre" "$(bash_cmd 'echo x | tee services/a')"
expect 2 "rm hors périmètre" "$(bash_cmd 'rm -f services/access/main.go')"
expect 2 "cd puis rm hors périmètre" "$(bash_cmd 'cd services && rm access/main.go')"
expect 2 "mv vers l'extérieur" "$(bash_cmd 'mv web/a services/a')"
expect 2 "cible dynamique" "$(bash_cmd 'echo x > "$HOME/.bashrc"')"
expect 2 "bash -c imbriqué" "$(bash_cmd "bash -c 'echo x > services/a'")"
expect 2 "python -c qui écrit" "$(bash_cmd "python3 -c \"open('services/a','w')\"")"
expect 2 "git apply" "$(bash_cmd 'git apply ../p.diff')"
# Le lexer est quadratique et un hook hors délai laisse passer : une commande de plus de 16 Kio
# (hors corps de heredoc) est refusée, un long corps de heredoc ne compte pas.
pad="$(head -c 20000 /dev/zero | tr '\0' 'x')"
expect 2 "commande de 20 Ko : refusée" "$(bash_cmd "echo ok # $pad")"
expect 0 "heredoc de 20 Ko vers le périmètre" "$(bash_cmd "cat > web/gros.txt <<'EOF'
$pad
EOF")"
expect 2 "gofmt -w hors périmètre" "$(bash_cmd 'gofmt -w services')"

# Un heredoc est lu : sa première ligne compte, son corps non.
expect 0 "heredoc vers un fichier du périmètre" "$(bash_cmd "cat > web/a.txt <<'EOF'
rm -rf services
EOF")"
expect 2 "heredoc vers un fichier hors périmètre" "$(bash_cmd "cat > services/a.txt <<'EOF'
x
EOF")"
expect 0 "message de commit en heredoc" "$(bash_cmd "git commit -s -F - <<'EOF'
feat: x > services/y
EOF")"
expect 0 "chaîne <<< " "$(bash_cmd 'grep x <<< \"abc\"')"

# Ce que la version de la procédure laissait passer.
expect 2 "python sur un heredoc" "$(bash_cmd "python3 - <<'EOF'
open('services/a', 'w').write('x')
EOF")"
expect 2 "python sans script (entrée standard)" "$(bash_cmd 'python3 < gen.py')"
expect 2 "node sur l'entrée standard" "$(bash_cmd 'cat gen.js | node -')"
expect 2 "bash sur un heredoc" "$(bash_cmd "bash <<'EOF'
rm -rf services
EOF")"
expect 2 "bash -s" "$(bash_cmd 'bash -s < x.sh')"
expect 2 "git clean -fd" "$(bash_cmd 'git clean -fd')"
expect 0 "git clean -n (simulation)" "$(bash_cmd 'git clean -n')"
expect 2 "git reset --hard" "$(bash_cmd 'git reset --hard origin/main')"
expect 0 "git reset sans --hard" "$(bash_cmd 'git reset HEAD~1')"

# Ce qui reste permis : lire, construire, tester, lancer un script du dépôt (garde-fou, pas
# frontière : ces programmes écrivent où ils veulent).
expect 0 "make" "$(bash_cmd 'make build vet test')"
expect 0 "python sur un fichier" "$(bash_cmd 'python3 scripts/x.py')"
expect 0 "python -m" "$(bash_cmd 'python3 -m json.tool web/a.json')"
expect 0 "lecture" "$(bash_cmd 'cat services/access/main.go | grep func')"
expect 0 "git commit" "$(bash_cmd 'git commit -s -m x')"

# Fail-closed : une panne du contrôle refuse.
expect 2 "entrée qui n'est pas du JSON" 'pas du json'
expect 2 "entrée vide" ''
expect 2 "entrée sans tool_name" '{"tool_input":{"command":"rm -rf services"}}'
nojq="$(mktemp -d)"
for tool in bash cat git realpath dirname env mktemp printf grep python3; do
  p="$(command -v "$tool" || true)"
  [[ -n "$p" ]] && ln -s "$p" "$nojq/$tool"
done
expect 2 "jq absent" "$(payload Edit file_path "$repo/web/a")" PATH="$nojq"
rm -rf "$nojq"

printf 'check-scope : %d cas, %d échec(s)\n' "$total" "$fails"
(( fails == 0 ))

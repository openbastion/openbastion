#!/usr/bin/env bash
# Banc de tools/sbx/sbx-env.sh (ADR-0182) : un dépôt jetable avec son origine, un faux `sbx` qui
# note ses appels, et chaque garde-fou éprouvé — branche obligatoire et jamais main, une branche
# par rôle, rien de détruit tant qu'un travail n'est pas commité. Lancé par `make agent-tooling-test`.
#
# SCRIPT=<chemin> éprouve une autre version du script (contre-épreuve).
set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
script="${SCRIPT:-$here/sbx-env.sh}"
cache="${XDG_CACHE_HOME:-$HOME/.cache}"
mkdir -p "$cache"
work="$(mktemp -d "$cache/sbx-env-test.XXXXXX")"
trap 'rm -rf "$work"' EXIT

export GIT_AUTHOR_NAME=banc GIT_AUTHOR_EMAIL=banc@example.invalid
export GIT_COMMITTER_NAME=banc GIT_COMMITTER_EMAIL=banc@example.invalid
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1

# Le faux sbx : `ls -q` lit l'état, `run` y ajoute la sandbox, `rm` l'en retire ; tout est noté.
mkdir -p "$work/bin"
cat > "$work/bin/sbx" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$SBX_LOG"
case "$1" in
  ls) cat "$SBX_STATE" 2>/dev/null ;;
  run) shift; while [[ $# -gt 0 ]]; do [[ "$1" == --name ]] && { echo "$2" >> "$SBX_STATE"; break; }; shift; done ;;
  rm) name="${*: -1}"; grep -vxF "$name" "$SBX_STATE" > "$SBX_STATE.new" || true; mv "$SBX_STATE.new" "$SBX_STATE" ;;
esac
EOF
chmod 755 "$work/bin/sbx"
export PATH="$work/bin:$PATH" SBX_LOG="$work/sbx.log" SBX_STATE="$work/sbx.state"
: > "$SBX_STATE"

git init -q --bare -b main "$work/origin.git"
git clone -q "$work/origin.git" "$work/openbastion" 2>/dev/null
repo="$work/openbastion"
mkdir -p "$repo/kits/openbastion-backend" "$repo/kits/openbastion-frontend"
touch "$repo/kits/openbastion-backend/openbastion-backend.yaml" "$repo/kits/openbastion-frontend/openbastion-frontend.yaml"
git -C "$repo" add -A && git -C "$repo" commit -qm init && git -C "$repo" push -q origin HEAD:main 2>/dev/null

fails=0
total=0
out=""

# run VAR=VALEUR… -- ARGS… : lance le script depuis le dépôt ; sortie dans $out, code dans $rc.
run() {
  local vars=()
  while [[ "$1" != "--" ]]; do vars+=("$1"); shift; done
  shift
  out="$(cd "$repo" && env "${vars[@]}" bash "$script" "$@" 2>&1)"
  # shellcheck disable=SC2034 # rc est lu par les conditions de check, évaluées.
  rc=$?
}

check() {
  total=$((total + 1))
  if ! eval "$2"; then
    fails=$((fails + 1))
    printf 'ÉCHEC  %s\n       sortie : %s\n' "$1" "${out//$'\n'/ | }"
  fi
}

wt_back="$work/openbastion-backend-feat--rdp-proxy"
wt_front="$work/openbastion-frontend-feat--webauthn"

# Noms dérivés de la branche.
run BRANCH=feat/rdp-proxy -- names backend
check "noms : sandbox ob-backend-feat--rdp-proxy" '[[ $rc == 0 && "$out" == *"sandbox=ob-backend-feat--rdp-proxy"* ]]'
check "noms : worktree frère du dépôt" '[[ "$out" == *"worktree=$wt_back"* ]]'
run BRANCH=Feat/Été_2 -- names frontend
check "noms : minuscules, caractères réduits" '[[ $rc == 0 && "$out" == *"sandbox=ob-frontend-feat---t-2"* ]]'

# Branche obligatoire, valide, jamais main.
run -- up backend
check "up sans BRANCH : refusé" '[[ $rc != 0 && "$out" == *"BRANCH est obligatoire"* ]]'
run BRANCH=main -- up backend
check "up sur main : refusé" '[[ $rc != 0 && "$out" == *"jamais sur main"* ]]'
run BRANCH=feat/a..b -- up backend
check "up sur un nom de branche invalide : refusé" '[[ $rc != 0 && "$out" == *"pas un nom de branche valide"* ]]'
run BRANCH="feat/$(printf 'x%.0s' {1..60})" -- up backend
check "nom de sandbox de plus de 63 caractères : refusé" '[[ $rc != 0 && "$out" == *"dépasse 63"* ]]'
run BRANCH=feat/x -- up database
check "rôle inconnu : refusé" '[[ $rc != 0 && "$out" == *"rôle inconnu"* ]]'
check "aucun refus n'a lancé sbx" '[[ ! -s "$SBX_LOG" ]]'

# up crée le worktree et sa branche depuis origin/main, puis lance la sandbox du bon kit.
run BRANCH=feat/rdp-proxy -- up backend
check "up backend : réussi" '[[ $rc == 0 ]]'
check "up backend : worktree sur la branche" '[[ "$(git -C "$wt_back" branch --show-current 2>/dev/null)" == feat/rdp-proxy ]]'
check "up backend : sbx run avec le kit backend" 'grep -qxF "run --name ob-backend-feat--rdp-proxy --kit $repo/kits/openbastion-backend claude $wt_back" "$SBX_LOG"'
check "up backend : la branche ne suit pas main" '[[ -z "$(git -C "$repo" config branch.feat/rdp-proxy.merge)" ]]'

# Une branche par rôle : le frontend sur la même branche est refusé avant git, sans sbx.
: > "$SBX_LOG"
run BRANCH=feat/rdp-proxy -- up frontend
check "même branche pour le frontend : refusé" '[[ $rc != 0 && "$out" == *"déjà extraite dans $wt_back"* ]]'
check "même branche : ni worktree ni sbx" '[[ ! -e "$work/openbastion-frontend-feat--rdp-proxy" && ! -s "$SBX_LOG" ]]'

# Une autre branche pour le frontend, détachée.
run BRANCH=feat/webauthn DETACH=true -- up frontend
check "up frontend détaché : sbx run --detach avec le kit frontend" 'grep -qxF "run --name ob-frontend-feat--webauthn --kit $repo/kits/openbastion-frontend --detach claude $wt_front" "$SBX_LOG"'

# Reprise : le worktree existant est repris.
run BRANCH=feat/rdp-proxy -- up backend
check "up répété : worktree repris" '[[ $rc == 0 && "$out" == *"worktree existant repris"* ]]'

# Un worktree qui existe sur une autre branche n'est pas réutilisé.
git -C "$wt_back" checkout -q -b autre
run BRANCH=feat/rdp-proxy -- up backend
check "worktree sur une autre branche : refusé" '[[ $rc != 0 && "$out" == *"n'"'"'est pas sur feat/rdp-proxy"* ]]'
git -C "$wt_back" checkout -q feat/rdp-proxy

# clean : rien n'est détruit tant que le travail n'est pas commité.
echo travail > "$wt_back/en-cours.txt"
: > "$SBX_LOG"
run BRANCH=feat/rdp-proxy -- clean backend
check "clean d'un worktree modifié : refusé" '[[ $rc != 0 && "$out" == *"non commitées"* ]]'
check "clean refusé : worktree et sandbox intacts" '[[ -f "$wt_back/en-cours.txt" && ! -s "$SBX_LOG" ]]'

# Commité mais non fusionné : DELETE_BRANCH sans FORCE garde la branche.
git -C "$wt_back" add -A && git -C "$wt_back" commit -qm travail
run BRANCH=feat/rdp-proxy DELETE_BRANCH=true -- clean backend
check "clean commité : sandbox supprimée sans question" 'grep -qxF "rm --force ob-backend-feat--rdp-proxy" "$SBX_LOG"'
check "clean commité : worktree supprimé" '[[ ! -e "$wt_back" ]]'
check "branche non fusionnée gardée sans FORCE" '[[ $rc != 0 ]] && git -C "$repo" show-ref --verify --quiet refs/heads/feat/rdp-proxy'

# FORCE=true abandonne un worktree modifié et une branche non fusionnée.
echo brouillon > "$wt_front/brouillon.txt"
run BRANCH=feat/webauthn FORCE=true DELETE_BRANCH=true -- clean frontend
check "clean FORCE : réussi" '[[ $rc == 0 && ! -e "$wt_front" ]]'
check "clean FORCE : branche supprimée" '! git -C "$repo" show-ref --verify --quiet refs/heads/feat/webauthn'
check "clean : plus aucune sandbox" '[[ ! -s "$SBX_STATE" ]]'

# check-tools : un kit absent fait échouer.
run -- check-tools
check "check-tools : tout présent" '[[ $rc == 0 ]]'
rm "$repo/kits/openbastion-frontend/openbastion-frontend.yaml"
run -- check-tools
check "check-tools : kit absent, échec" '[[ $rc != 0 && "$out" == *"kit introuvable"* ]]'

printf 'sbx-env : %d cas, %d échec(s)\n' "$total" "$fails"
(( fails == 0 ))

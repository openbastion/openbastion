#!/usr/bin/env bash
# Un agent par rôle, chacun dans son worktree git et sa microVM Docker Sandboxes (ADR-0182).
#
#   sbx-env.sh up <backend|frontend>      crée (ou reprend) le worktree de BRANCH, puis lance la sandbox
#   sbx-env.sh clean <backend|frontend>   supprime la sandbox et le worktree ; la branche si DELETE_BRANCH=true
#   sbx-env.sh names <backend|frontend>   affiche le worktree et le nom de sandbox que BRANCH donne
#   sbx-env.sh check-tools                git, sbx, jq et les deux kits
#
# Variables (passées par make) : BRANCH (obligatoire pour up, clean et names), BASE (main),
# WORKTREE_BASE (le dossier parent du dépôt), FORCE (false), DELETE_BRANCH (false), DETACH (false),
# SBX (sbx : un autre binaire pour le banc d'essai).
#
# Un garde-fou d'organisation, pas une frontière de sécurité : la frontière est la microVM et sa
# politique réseau ; le périmètre d'écriture de l'agent est tenu par .claude/hooks/check-scope.sh.
set -Eeuo pipefail

SBX="${SBX:-sbx}"
BASE="${BASE:-main}"
FORCE="${FORCE:-false}"
DELETE_BRANCH="${DELETE_BRANCH:-false}"
DETACH="${DETACH:-false}"

die() { printf 'sbx-env : %s\n' "$*" >&2; exit 1; }

repo_root() {
  git rev-parse --show-toplevel 2>/dev/null || die "lancez-le depuis le dépôt git"
}

# Le worktree principal : les worktrees d'agent sont ses frères, même lancés depuis l'un d'eux.
main_root() {
  local common
  common="$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null)" || die "lancez-le depuis le dépôt git"
  dirname "$common"
}

kit_dir() { printf '%s/kits/openbastion-%s' "$(repo_root)" "$1"; }

check_role() {
  case "${1:-}" in
    backend|frontend) ;;
    *) die "rôle inconnu « ${1:-} » : backend ou frontend" ;;
  esac
}

check_branch() {
  [[ -n "${BRANCH:-}" ]] || die "BRANCH est obligatoire (make up-backend BRANCH=feat/nom)"
  git check-ref-format --branch "$BRANCH" >/dev/null 2>&1 || die "BRANCH « $BRANCH » n'est pas un nom de branche valide"
  case "$BRANCH" in
    main|master|"$BASE") die "BRANCH ne peut pas être « $BRANCH » : un agent travaille sur sa propre branche, jamais sur $BASE" ;;
  esac
}

# Le nom de la branche, réduit à ce que sbx et un nom de dossier acceptent : minuscules, chiffres
# et tirets, « / » devenant « -- » (feat/rdp-proxy → feat--rdp-proxy).
safe_branch() {
  local s="${BRANCH//\//--}"
  s="$(printf '%s' "$s" | tr 'A-Z' 'a-z' | sed -E 's/[^a-z0-9-]+/-/g; s/^-+//; s/-+$//')"
  [[ -n "$s" ]] || die "BRANCH « $BRANCH » ne donne aucun nom utilisable"
  printf '%s' "$s"
}

worktree_path() {
  local root base
  root="$(main_root)"
  base="${WORKTREE_BASE:-$(dirname "$root")}"
  printf '%s/%s-%s-%s' "$base" "$(basename "$root")" "$1" "$(safe_branch)"
}

sandbox_name() {
  local name
  name="ob-$1-$(safe_branch)"
  # sbx : 2 à 63 caractères.
  (( ${#name} <= 63 )) || die "le nom de sandbox « $name » dépasse 63 caractères : raccourcissez BRANCH"
  printf '%s' "$name"
}

# Le worktree où la branche est déjà extraite, s'il y en a un.
checked_out_in() {
  git worktree list --porcelain | awk -v ref="refs/heads/$1" '
    /^worktree / { wt = substr($0, 10) }
    $0 == "branch " ref { print wt }'
}

sandbox_exists() {
  # Une chaîne et non un tube : sous pipefail, grep -q qui sort tôt ferait échouer sbx (SIGPIPE).
  local names
  names="$("$SBX" ls -q 2>/dev/null)" || return 1
  grep -qxF "$1" <<< "$names"
}

cmd_check_tools() {
  local missing=0 tool role
  for tool in git "$SBX" jq; do
    command -v "$tool" >/dev/null 2>&1 || { printf 'introuvable : %s\n' "$tool" >&2; missing=1; }
  done
  for role in backend frontend; do
    [[ -f "$(kit_dir "$role")/openbastion-$role.yaml" ]] \
      || { printf 'kit introuvable : %s\n' "$(kit_dir "$role")" >&2; missing=1; }
  done
  (( missing == 0 )) || exit 1
  echo "git, $SBX, jq et les kits backend et frontend sont présents"
}

cmd_names() {
  check_role "$1"; check_branch
  printf 'worktree=%s\nsandbox=%s\nkit=%s\n' "$(worktree_path "$1")" "$(sandbox_name "$1")" "$(kit_dir "$1")"
}

cmd_up() {
  local role="$1" wt name kit other start
  check_role "$role"; check_branch
  wt="$(worktree_path "$role")"
  name="$(sandbox_name "$role")"
  kit="$(kit_dir "$role")"
  [[ -f "$kit/openbastion-$role.yaml" ]] || die "kit introuvable : $kit"

  if git remote get-url origin >/dev/null 2>&1; then
    git fetch --quiet origin "$BASE" || die "git fetch origin $BASE a échoué"
  fi

  # git refuse d'extraire une branche dans deux worktrees : on le dit avant lui, avec la sortie.
  other="$(checked_out_in "$BRANCH")"
  if [[ -n "$other" && "$other" != "$wt" ]]; then
    die "la branche $BRANCH est déjà extraite dans $other ; un rôle par branche : choisissez une autre BRANCH pour le $role (par exemple $BRANCH-$role)"
  fi

  if [[ -d "$wt" ]]; then
    [[ "$(git -C "$wt" branch --show-current)" == "$BRANCH" ]] \
      || die "$wt existe mais n'est pas sur $BRANCH : nettoyez-le (make clean-$role BRANCH=…) ou choisissez une autre BRANCH"
    echo "worktree existant repris : $wt"
  elif git show-ref --verify --quiet "refs/heads/$BRANCH"; then
    git worktree add "$wt" "$BRANCH"
  else
    start="$BASE"
    git show-ref --verify --quiet "refs/remotes/origin/$BASE" && start="origin/$BASE"
    git worktree add --no-track -b "$BRANCH" "$wt" "$start"
  fi

  local args=(run --name "$name" --kit "$kit")
  [[ "$DETACH" == "true" ]] && args+=(--detach)
  args+=(claude "$wt")
  echo "sandbox $name : $SBX ${args[*]}"
  "$SBX" "${args[@]}"
}

cmd_clean() {
  local role="$1" wt name
  check_role "$role"; check_branch
  wt="$(worktree_path "$role")"
  name="$(sandbox_name "$role")"

  # Rien n'est détruit tant que le travail de l'agent n'est ni commité ni explicitement abandonné.
  if [[ -d "$wt" && "$FORCE" != "true" && -n "$(git -C "$wt" status --porcelain)" ]]; then
    die "$wt contient des modifications non commitées ; commitez-les, ou FORCE=true pour les abandonner"
  fi

  if sandbox_exists "$name"; then
    "$SBX" rm --force "$name"
  else
    echo "pas de sandbox $name"
  fi

  if [[ -d "$wt" ]]; then
    if [[ "$FORCE" == "true" ]]; then git worktree remove --force "$wt"; else git worktree remove "$wt"; fi
  else
    echo "pas de worktree $wt"
  fi
  git worktree prune

  if [[ "$DELETE_BRANCH" == "true" ]] && git show-ref --verify --quiet "refs/heads/$BRANCH"; then
    # -d refuse une branche non fusionnée : FORCE=true l'abandonne (-D).
    if [[ "$FORCE" == "true" ]]; then git branch -D "$BRANCH"; else git branch -d "$BRANCH"; fi
  fi
}

main() {
  local cmd="${1:-}"
  shift || true
  case "$cmd" in
    up) cmd_up "${1:-}" ;;
    clean) cmd_clean "${1:-}" ;;
    names) cmd_names "${1:-}" ;;
    check-tools) cmd_check_tools ;;
    *) die "commande inconnue « $cmd » : up, clean, names ou check-tools" ;;
  esac
}

main "$@"

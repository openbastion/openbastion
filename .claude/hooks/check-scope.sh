#!/usr/bin/env bash
# Contrôle de périmètre des éditions d'un agent Claude Code (hook PreToolUse, ADR-0182).
#
# Actif seulement quand CLAUDE_ALLOWED_PATHS est défini (les kits sbx de kits/ le posent) :
# liste de chemins séparés par « : », relatifs à la racine du dépôt ou absolus. Une écriture par
# Edit/Write, ou par une commande Bash qu'il sait lire, hors de ces chemins (et hors de /tmp) est
# refusée (code 2 : Claude Code bloque l'appel et montre la raison à l'agent).
#
# C'est un GARDE-FOU, PAS UNE FRONTIÈRE : un programme lancé par l'agent (make, go test, un
# script du dépôt, un binaire compilé) écrit où il veut, et le hook ne lit pas ce qu'il fera.
# L'isolation, c'est la microVM sbx et le worktree ; le hook évite les écarts par inadvertance.
#
# Fail-closed : périmètre actif, toute erreur interne (jq absent, entrée illisible, variable
# manquante) refuse l'action au lieu de la laisser passer — Claude Code ne bloque que sur le
# code 2, tout autre code d'erreur laisserait l'appel s'exécuter.
set -Eeuo pipefail

if [[ -z "${CLAUDE_ALLOWED_PATHS:-}" ]]; then
  exit 0
fi

# Toute sortie anormale (set -e, set -u, erreur de jq) devient un refus explicite.
# shellcheck disable=SC2154 # rc est posé dans le piège lui-même.
trap 'rc=$?; if (( rc != 0 && rc != 2 )); then printf "[HOOK BLOQUANT] contrôle de périmètre en erreur (code %s) : action refusée par prudence\n" "$rc" >&2; exit 2; fi' EXIT

command -v jq >/dev/null 2>&1 || { echo "[HOOK BLOQUANT] jq introuvable : le périmètre ne peut pas être vérifié" >&2; exit 2; }

PAYLOAD="$(cat)"
TOOL_NAME="$(printf '%s' "$PAYLOAD" | jq -r '.tool_name // empty')"
# Claude Code nomme toujours l'outil : une entrée vide ou sans nom ne s'établit pas, elle est refusée.
[[ -n "$TOOL_NAME" ]] || { echo "[HOOK BLOQUANT] entrée sans tool_name : l'appel ne peut pas être vérifié" >&2; exit 2; }
CWD="$(printf '%s' "$PAYLOAD" | jq -r '.cwd // empty')"
WORK_DIR="${CWD:-$PWD}"

resolve_path() {
  local p="$1"
  if realpath -m / >/dev/null 2>&1; then
    realpath -m "$p"
  else
    python3 -c 'import os, sys; print(os.path.realpath(sys.argv[1]))' "$p"
  fi
}

REPO_ROOT="$(git -C "$WORK_DIR" rev-parse --show-toplevel 2>/dev/null || resolve_path "$WORK_DIR")"
TMP_ROOT="$(resolve_path "${TMPDIR:-/tmp}")"

block_action() {
  local reason="$1"
  local detail="$2"
  cat >&2 <<EOF
[HOOK BLOQUANT - HORS PÉRIMÈTRE]
Raison : $reason
Cible / Commande : $detail
Périmètres autorisés (CLAUDE_ALLOWED_PATHS) : $CLAUDE_ALLOWED_PATHS
Utilise les outils natifs Edit/Write dans les chemins autorisés, ou demande validation.
EOF
  exit 2
}

is_path_allowed() {
  local target_path="$1"
  local base_dir="$2"

  # Autoriser les flux standards et sorties neutres
  case "$target_path" in
    ""|-|/dev/null|/dev/stdout|/dev/stderr|/dev/tty|/dev/fd/*)
      return 0
      ;;
  esac

  local resolved
  if [[ "$target_path" = /* ]]; then
    resolved="$(resolve_path "$target_path")"
  else
    resolved="$(resolve_path "$base_dir/$target_path")"
  fi

  # Autoriser /tmp et TMPDIR pour les logs et artefacts temporaires de test
  if [[ "$resolved" == "$TMP_ROOT" || "$resolved" == "$TMP_ROOT/"* || "$resolved" == "/tmp" || "$resolved" == "/tmp/"* ]]; then
    return 0
  fi

  local raw_prefix allowed_abs
  IFS=':' read -ra ALLOWED_LIST <<< "$CLAUDE_ALLOWED_PATHS"
  for raw_prefix in "${ALLOWED_LIST[@]}"; do
    [[ -z "$raw_prefix" ]] && continue
    if [[ "$raw_prefix" = /* ]]; then
      allowed_abs="$(resolve_path "$raw_prefix")"
    else
      allowed_abs="$(resolve_path "$REPO_ROOT/$raw_prefix")"
    fi

    if [[ "$resolved" == "$allowed_abs" || "$resolved" == "$allowed_abs/"* ]]; then
      return 0
    fi
  done

  return 1
}

check_target() {
  local target="$1"
  local base_dir="$2"
  local context="$3"

  [[ -z "$target" ]] && return 0

  # Bloquer les chemins dynamiques non résolvables statiquement (variables, substitutions)
  if [[ "$target" == *'$'* || "$target" == *'`'* ]]; then
    block_action "Chemin cible dynamique invérifiable ($context)" "$target"
  fi

  if ! is_path_allowed "$target" "$base_dir"; then
    local resolved rel
    if [[ "$target" = /* ]]; then
      resolved="$(resolve_path "$target")"
    else
      resolved="$(resolve_path "$base_dir/$target")"
    fi
    rel="${resolved#"$REPO_ROOT"/}"
    block_action "Écriture ou modification refusée ($context)" "$rel"
  fi
}

# Supprime le corps des heredocs tout en conservant la première ligne (qui peut contenir > fichier)
strip_heredoc_bodies() {
  local line check_line
  local in_heredoc=0
  local heredoc_delim=""
  local strip_tabs=0

  while IFS= read -r line || [[ -n "$line" ]]; do
    if (( in_heredoc )); then
      check_line="$line"
      if (( strip_tabs )); then
        check_line="${check_line#"${check_line%%[!	]*}"}"
      fi
      if [[ "$check_line" == "$heredoc_delim" ]]; then
        in_heredoc=0
        heredoc_delim=""
        strip_tabs=0
      fi
      continue
    fi

    printf '%s\n' "$line"

    # Le test de <<< d'abord : un =~ qui échoue vide BASH_REMATCH, et le lire ensuite ferait
    # tomber le script sur set -u (la version d'origine sortait alors en 1, et Claude Code
    # laissait passer toute commande à heredoc).
    if [[ ! "$line" =~ \<\<\< ]] && [[ "$line" =~ (^|[^<\'\"])\<\<(-?)[[:space:]]*[\'\"\\]?([A-Za-z0-9_.-]+)[\'\"]? ]]; then
      [[ "${BASH_REMATCH[2]}" == "-" ]] && strip_tabs=1 || strip_tabs=0
      heredoc_delim="${BASH_REMATCH[3]}"
      in_heredoc=1
    fi
  done
}

# Inspecte une commande simple (tokens + tableau parallèle indiquant si le token était quoté)
inspect_simple_command() {
  local depth="$1"; shift
  local n="$1"; shift
  (( n == 0 )) && return 0

  local -a toks=()
  local -a tquoted=()
  local idx
  for (( idx=0; idx<n; idx++ )); do
    toks+=("$1"); shift
  done
  for (( idx=0; idx<n; idx++ )); do
    tquoted+=("$1"); shift
  done

  # Ne pas interpréter < et > dans les tests [[ ... ]]
  if [[ "${toks[0]}" == "[[" ]]; then
    return 0
  fi

  # Passe 1 : extraire et valider les redirections, construire cmd_args propre
  local -a cmd_args=()
  local i=0
  while (( i < n )); do
    local t="${toks[$i]}"
    local q="${tquoted[$i]}"

    if (( q == 0 )); then
      # Redirection de descripteur (2>&1, >&2, >&-) vs redirection de fichier (>&file)
      if [[ "$t" =~ ^[0-9]*\>\&$ ]]; then
        if (( i + 1 < n )); then
          local next_t="${toks[$((i + 1))]}"
          if [[ ! "$next_t" =~ ^([0-9]+|-)$ ]]; then
            check_target "$next_t" "$CURRENT_DIR" "redirection $t"
          fi
          i=$((i + 2))
          continue
        fi
        i=$((i + 1))
        continue
      fi

      # Redirections de sortie / lecture-écriture
      if [[ "$t" =~ ^([0-9]*(\>|\>\>|\>\||\<\>)|\&\>|\&\>\>)$ ]]; then
        if (( i + 1 < n )); then
          check_target "${toks[$((i + 1))]}" "$CURRENT_DIR" "redirection $t"
          i=$((i + 2))
          continue
        fi
        block_action "Redirection de sortie incomplète" "$t"
      fi

      # Redirections d'entrée uniquement (ignorées)
      if [[ "$t" =~ ^[0-9]*(\<|\<\<|\<\<-|\<\<\<|\<\&)$ ]]; then
        i=$((i + 2))
        continue
      fi
    fi

    cmd_args+=("$t")
    i=$((i + 1))
  done

  (( ${#cmd_args[@]} == 0 )) && return 0

  # Passe 2 : ignorer les affectations d'env et wrappers en préfixe (FOO=1 sudo env ...)
  local start=0
  while (( start < ${#cmd_args[@]} )); do
    local w="${cmd_args[$start]}"
    if [[ "$w" =~ ^[A-Za-z_][A-Za-z0-9_]*= ]]; then
      start=$((start + 1))
      continue
    fi
    case "${w##*/}" in
      sudo|env|command|builtin|exec|time|nice|nohup)
        start=$((start + 1))
        while (( start < ${#cmd_args[@]} )) && [[ "${cmd_args[$start]}" == -* || "${cmd_args[$start]}" =~ ^[A-Za-z_][A-Za-z0-9_]*= ]]; do
          start=$((start + 1))
        done
        continue
        ;;
    esac
    break
  done

  (( start >= ${#cmd_args[@]} )) && return 0

  # Recadrer cmd_args à partir de la commande réelle
  local -a args=("${cmd_args[@]:$start}")
  local cmd="${args[0]##*/}"
  local argc="${#args[@]}"
  local j=1

  case "$cmd" in
    cd)
      local dest="${args[1]:-$HOME}"
      if [[ "$dest" == "-" ]]; then
        CURRENT_DIR="$WORK_DIR"
      elif [[ "$dest" == *'$'* || "$dest" == *'`'* ]]; then
        block_action "Changement de répertoire dynamique (cd)" "${args[*]}"
      elif [[ "$dest" = /* ]]; then
        CURRENT_DIR="$(resolve_path "$dest")"
      else
        CURRENT_DIR="$(resolve_path "$CURRENT_DIR/$dest")"
      fi
      ;;

    eval)
      if (( argc > 1 )); then
        inspect_bash_command "${args[*]:1}" "$((depth + 1))" "$CURRENT_DIR"
      fi
      ;;

    bash|sh|zsh|dash)
      local has_script=0
      while (( j < argc )); do
        if [[ "${args[$j]}" == "-c" || "${args[$j]}" == "-lc" || "${args[$j]}" == "-ec" ]]; then
          if (( j + 1 < argc )); then
            inspect_bash_command "${args[$((j + 1))]}" "$((depth + 1))" "$CURRENT_DIR"
          fi
          has_script=1
          break
        fi
        if [[ "${args[$j]}" == "-s" ]]; then
          break
        fi
        if [[ "${args[$j]}" != -* ]]; then
          has_script=1 # un fichier de script : exécuté sans être lu (limite documentée)
          break
        fi
        j=$((j + 1))
      done
      if (( !has_script )); then
        block_action "Script shell lu sur l'entrée standard, invérifiable (utilise bash -c ou Edit/Write)" "${args[*]}"
      fi
      ;;

    tee|sponge|rm|rmdir|touch)
      while (( j < argc )); do
        local a="${args[$j]}"
        if [[ "$a" == "--" ]]; then
          j=$((j + 1))
          while (( j < argc )); do
            check_target "${args[$j]}" "$CURRENT_DIR" "commande $cmd"
            j=$((j + 1))
          done
          break
        elif [[ "$a" != -* ]]; then
          check_target "$a" "$CURRENT_DIR" "commande $cmd"
        fi
        j=$((j + 1))
      done
      ;;

    mkdir)
      while (( j < argc )); do
        local a="${args[$j]}"
        case "$a" in
          -m|--mode) j=$((j + 2)); continue ;;
          -*) ;;
          *) check_target "$a" "$CURRENT_DIR" "commande mkdir" ;;
        esac
        j=$((j + 1))
      done
      ;;

    truncate)
      while (( j < argc )); do
        local a="${args[$j]}"
        case "$a" in
          -s|--size|-r|--reference) j=$((j + 2)); continue ;;
          -*) ;;
          *) check_target "$a" "$CURRENT_DIR" "commande truncate" ;;
        esac
        j=$((j + 1))
      done
      ;;

    cp|mv|ln|install)
      local target_dir=""
      local -a pos=()
      while (( j < argc )); do
        local a="${args[$j]}"
        case "$a" in
          --)
            j=$((j + 1))
            while (( j < argc )); do pos+=("${args[$j]}"); j=$((j + 1)); done
            break
            ;;
          -t|--target-directory)
            if (( j + 1 < argc )); then target_dir="${args[$((j + 1))]}"; fi
            j=$((j + 2)); continue
            ;;
          --target-directory=*)
            target_dir="${a#*=}"
            ;;
          -S|--suffix|-m|-o|-g)
            j=$((j + 2)); continue
            ;;
          -*) ;;
          *) pos+=("$a") ;;
        esac
        j=$((j + 1))
      done

      if [[ -n "$target_dir" ]]; then
        check_target "$target_dir" "$CURRENT_DIR" "commande $cmd -t"
      elif (( ${#pos[@]} >= 2 )); then
        check_target "${pos[$((${#pos[@]} - 1))]}" "$CURRENT_DIR" "destination $cmd"
      fi

      if [[ "$cmd" == "mv" ]] && (( ${#pos[@]} > 0 )); then
        local p
        for p in "${pos[@]}"; do
          check_target "$p" "$CURRENT_DIR" "source/destination mv"
        done
      fi
      ;;

    chmod|chown)
      local -a pos=()
      while (( j < argc )); do
        local a="${args[$j]}"
        case "$a" in
          --reference=*) ;;
          -*) ;;
          *) pos+=("$a") ;;
        esac
        j=$((j + 1))
      done
      if (( ${#pos[@]} > 1 )); then
        local k
        for (( k=1; k < ${#pos[@]}; k++ )); do
          check_target "${pos[$k]}" "$CURRENT_DIR" "commande $cmd"
        done
      fi
      ;;

    dd)
      while (( j < argc )); do
        if [[ "${args[$j]}" == of=* ]]; then
          check_target "${args[$j]#of=}" "$CURRENT_DIR" "commande dd"
        fi
        j=$((j + 1))
      done
      ;;

    sed)
      local in_place=0 has_script=0 skip_next=0
      local -a pos=()
      while (( j < argc )); do
        local a="${args[$j]}"
        if (( skip_next )); then
          skip_next=0; j=$((j + 1)); continue
        fi
        case "$a" in
          --)
            j=$((j + 1))
            while (( j < argc )); do pos+=("${args[$j]}"); j=$((j + 1)); done
            break
            ;;
          -i)
            in_place=1
            if (( j + 1 < argc )) && [[ -z "${args[$((j + 1))]}" ]]; then
              skip_next=1
            fi
            ;;
          -i*|--in-place|--in-place=*)
            in_place=1
            ;;
          -e|-f|--expression|--file)
            has_script=1; skip_next=1
            ;;
          -e*|-f*|--expression=*|--file=*)
            has_script=1
            ;;
          -[!-]*)
            [[ "$a" == *i* ]] && in_place=1
            [[ "$a" == *e* || "$a" == *f* ]] && has_script=1
            ;;
          *)
            pos+=("$a")
            ;;
        esac
        j=$((j + 1))
      done

      if (( in_place )); then
        local start_idx=0
        (( has_script == 0 )) && start_idx=1
        if (( ${#pos[@]} <= start_idx )); then
          block_action "sed -i sans cible vérifiable" "${args[*]}"
        fi
        local k
        for (( k=start_idx; k < ${#pos[@]}; k++ )); do
          check_target "${pos[$k]}" "$CURRENT_DIR" "sed -i"
        done
      fi
      ;;

    gofmt|goimports|prettier)
      local write_mode=0
      local -a pos=()
      while (( j < argc )); do
        local a="${args[$j]}"
        case "$a" in
          -w|--write) write_mode=1 ;;
          -*) [[ "$a" == -[!-]*w* ]] && write_mode=1 ;;
          *) pos+=("$a") ;;
        esac
        j=$((j + 1))
      done
      if (( write_mode )); then
        if (( ${#pos[@]} == 0 )); then
          check_target "." "$CURRENT_DIR" "$cmd -w"
        else
          local p
          for p in "${pos[@]}"; do
            check_target "$p" "$CURRENT_DIR" "$cmd -w"
          done
        fi
      fi
      ;;

    find)
      local has_mutation=0
      local -a roots=()
      local in_roots=1
      while (( j < argc )); do
        local a="${args[$j]}"
        if (( in_roots )); then
          if [[ "$a" == -* || "$a" == "!" || "$a" == "(" ]]; then
            in_roots=0
          else
            roots+=("$a")
          fi
        fi
        case "$a" in
          -delete) has_mutation=1 ;;
          -exec|-execdir)
            if (( j + 1 < argc )); then
              case "${args[$((j + 1))]##*/}" in
                rm|mv|cp|sed|tee|chmod|chown|truncate|perl|python|python3|node)
                  has_mutation=1
                  ;;
              esac
            fi
            ;;
        esac
        j=$((j + 1))
      done
      if (( has_mutation )); then
        if (( ${#roots[@]} == 0 )); then roots=("."); fi
        local r
        for r in "${roots[@]}"; do
          check_target "$r" "$CURRENT_DIR" "find avec mutation"
        done
      fi
      ;;

    xargs)
      while (( j < argc )); do
        local a="${args[$j]}"
        case "$a" in
          -I|-L|-n|-P|-d|-E|-s) j=$((j + 2)); continue ;;
          -*) j=$((j + 1)); continue ;;
          *)
            case "${a##*/}" in
              rm|rmdir|mv|cp|tee|sponge|sed|perl|touch|chmod|chown|truncate|install|dd)
                block_action "Mutation dynamique via xargs $a" "${args[*]}"
                ;;
            esac
            break
            ;;
        esac
      done
      ;;

    patch)
      block_action "Application de patch hors contrôle de périmètre (utilise Edit/Write)" "${args[*]}"
      ;;

    git)
      local git_dir="$CURRENT_DIR"
      local subcmd=""
      while (( j < argc )); do
        local a="${args[$j]}"
        case "$a" in
          -C)
            if (( j + 1 < argc )); then
              local next_dir="${args[$((j + 1))]}"
              if [[ "$next_dir" == *'$'* || "$next_dir" == *'`'* ]]; then
                block_action "Chemin dynamique dans git -C" "${args[*]}"
              fi
              if [[ "$next_dir" = /* ]]; then
                git_dir="$(resolve_path "$next_dir")"
              else
                git_dir="$(resolve_path "$git_dir/$next_dir")"
              fi
              j=$((j + 2)); continue
            fi
            ;;
          -c|--git-dir|--work-tree) j=$((j + 2)); continue ;;
          -*) j=$((j + 1)); continue ;;
          *) subcmd="$a"; j=$((j + 1)); break ;;
        esac
        j=$((j + 1))
      done

      case "$subcmd" in
        apply)
          block_action "git apply peut modifier des fichiers hors périmètre (utilise Edit/Write)" "${args[*]}"
          ;;
        clean)
          if [[ ! " ${args[*]} " =~ [[:space:]](-n|--dry-run)[[:space:]] ]]; then
            block_action "git clean supprime des fichiers hors périmètre" "${args[*]}"
          fi
          ;;
        reset)
          if [[ " ${args[*]} " == *" --hard "* ]]; then
            block_action "git reset --hard réécrit des fichiers hors périmètre" "${args[*]}"
          fi
          ;;
        rm|mv)
          while (( j < argc )); do
            local a="${args[$j]}"
            if [[ "$a" == "--" ]]; then
              j=$((j + 1))
              while (( j < argc )); do check_target "${args[$j]}" "$git_dir" "git $subcmd"; j=$((j + 1)); done
              break
            elif [[ "$a" != -* ]]; then
              check_target "$a" "$git_dir" "git $subcmd"
            fi
            j=$((j + 1))
          done
          ;;
        restore)
          local staged_only=0 worktree_flag=0
          local -a paths=()
          while (( j < argc )); do
            local a="${args[$j]}"
            case "$a" in
              --) j=$((j + 1)); while (( j < argc )); do paths+=("${args[$j]}"); j=$((j + 1)); done; break ;;
              -S|--staged) staged_only=1 ;;
              -W|--worktree) worktree_flag=1 ;;
              -s|--source) j=$((j + 2)); continue ;;
              -*) ;;
              *) paths+=("$a") ;;
            esac
            j=$((j + 1))
          done
          if (( !staged_only || worktree_flag )) && (( ${#paths[@]} > 0 )); then
            local p
            for p in "${paths[@]}"; do
              check_target "$p" "$git_dir" "git restore"
            done
          fi
          ;;
        checkout)
          local after_dd=0
          while (( j < argc )); do
            if (( after_dd )); then
              check_target "${args[$j]}" "$git_dir" "git checkout --"
            elif [[ "${args[$j]}" == "--" ]]; then
              after_dd=1
            fi
            j=$((j + 1))
          done
          ;;
      esac
      ;;

    python|python3|node|perl|ruby|php)
      local full_args="${args[*]}"
      local is_inline=0
      while (( j < argc )); do
        case "${args[$j]}" in
          -c|-e|-r|-i|-i*|-p*|-n*) is_inline=1; break ;;
        esac
        j=$((j + 1))
      done

      if (( !is_inline )); then
        # Sans -c/-e : un fichier de script (exécuté sans être lu, limite documentée), un module
        # (python -m), ou l'entrée standard — un heredoc, invérifiable : refusé.
        local k=1 script_seen=0
        while (( k < argc )); do
          case "${args[$k]}" in
            -m) script_seen=1; break ;;
            -) break ;;
            -*) ;;
            *) script_seen=1; break ;;
          esac
          k=$((k + 1))
        done
        if (( !script_seen )); then
          block_action "Script $cmd lu sur l'entrée standard, invérifiable (utilise Edit/Write)" "$full_args"
        fi
      fi
      if (( is_inline )); then
        if [[ "$cmd" == "perl" && "$full_args" =~ [[:space:]]-[a-zA-Z]*i ]]; then
          block_action "Édition inline perl -i non autorisée (utilise Edit/Write)" "$full_args"
        fi
        # Une chaîne et non un tube : sous pipefail, grep -q qui sort tôt ferait échouer printf
        # (SIGPIPE), et l'écriture détectée passerait.
        if grep -qiE '(open\s*\(|write_text|write_bytes|writeFile|appendFile|createWriteStream|fs\.|unlink|os\.remove|os\.rename|os\.replace|shutil\.|rmtree|File\.write|IO\.write|file_put_contents)' <<< "$full_args"; then
          block_action "Écriture de fichier via script inline $cmd bloquée (utilise Edit/Write)" "$full_args"
        fi
      fi
      ;;

    awk|gawk)
      if grep -qE '(^|[[:space:]])-i[[:space:]]+inplace' <<< "${args[*]}"; then
        block_action "Édition en place awk -i inplace bloquée (utilise Edit/Write)" "${args[*]}"
      fi
      ;;
  esac
}

# Lexer Bash léger : découpe en commandes simples en respectant guillemets et opérateurs
inspect_bash_command() {
  local raw_cmd="$1"
  local depth="${2:-0}"
  local CURRENT_DIR="${3:-$WORK_DIR}"

  if (( depth > 3 )); then
    block_action "Imbrication excessive de sous-shells (bash -c / eval)" "$raw_cmd"
  fi

  local sanitized
  sanitized="$(printf '%s\n' "$raw_cmd" | strip_heredoc_bodies)"

  local len=${#sanitized}
  # Le lexer ci-dessous est quadratique (${s:i:1} coûte O(i) en bash) : 10 Kio prennent ~4 s,
  # 40 Kio ~54 s. Or un hook qui dépasse son délai laisse passer l'appel. Au-delà de la borne,
  # refus : les corps de heredoc, déjà retirés, n'y comptent pas, et Write écrit un gros fichier.
  if (( len > 16384 )); then
    block_action "Commande de plus de 16 Kio hors corps de heredoc : trop longue pour être vérifiée à temps (utilise Write)" "${sanitized:0:120}…"
  fi
  local i=0
  local ch="" next="" third=""
  local in_sq=0 in_dq=0 escaped=0
  local tok="" tok_started=0 tok_quoted=0
  local -a tokens=()
  local -a token_quoted=()

  while (( i < len )); do
    ch="${sanitized:$i:1}"
    next=""
    third=""
    (( i + 1 < len )) && next="${sanitized:$((i + 1)):1}"
    (( i + 2 < len )) && third="${sanitized:$((i + 2)):1}"

    if (( escaped )); then
      tok+="$ch"
      tok_started=1
      escaped=0
      i=$((i + 1))
      continue
    fi

    if (( in_sq )); then
      if [[ "$ch" == "'" ]]; then
        in_sq=0
      else
        tok+="$ch"
      fi
      tok_started=1
      i=$((i + 1))
      continue
    fi

    if (( in_dq )); then
      if [[ "$ch" == "\\" ]]; then
        escaped=1
      elif [[ "$ch" == '"' ]]; then
        in_dq=0
      else
        tok+="$ch"
      fi
      tok_started=1
      i=$((i + 1))
      continue
    fi

    case "$ch" in
      "\\")
        escaped=1
        tok_started=1
        i=$((i + 1))
        ;;
      "'")
        in_sq=1
        tok_started=1
        tok_quoted=1
        i=$((i + 1))
        ;;
      '"')
        in_dq=1
        tok_started=1
        tok_quoted=1
        i=$((i + 1))
        ;;
      "#")
        if (( !tok_started )); then
          while (( i < len )) && [[ "${sanitized:$i:1}" != $'\n' ]]; do
            i=$((i + 1))
          done
        else
          tok+="$ch"
          i=$((i + 1))
        fi
        ;;
      # $'\t' et $'\r' : écrits \t et \r, ces motifs reconnaîtraient les lettres t et r
      # comme séparateurs (« rm » lu « m ») — tout le contrôle tomberait.
      " "|$'\t'|$'\r')
        if (( tok_started )); then
          tokens+=("$tok")
          token_quoted+=("$tok_quoted")
          tok=""; tok_started=0; tok_quoted=0
        fi
        i=$((i + 1))
        ;;
      ";"|"(" |")"|$'\n')
        if (( tok_started )); then
          tokens+=("$tok")
          token_quoted+=("$tok_quoted")
          tok=""; tok_started=0; tok_quoted=0
        fi
        if (( ${#tokens[@]} > 0 )); then
          inspect_simple_command "$depth" "${#tokens[@]}" "${tokens[@]}" "${token_quoted[@]}"
          tokens=(); token_quoted=()
        fi
        i=$((i + 1))
        ;;
      "|")
        if (( tok_started )); then
          tokens+=("$tok")
          token_quoted+=("$tok_quoted")
          tok=""; tok_started=0; tok_quoted=0
        fi
        if (( ${#tokens[@]} > 0 )); then
          inspect_simple_command "$depth" "${#tokens[@]}" "${tokens[@]}" "${token_quoted[@]}"
          tokens=(); token_quoted=()
        fi
        if [[ "$next" == "|" ]]; then i=$((i + 2)); else i=$((i + 1)); fi
        ;;
      "&")
        if [[ "$next" == ">" ]]; then
          if (( tok_started )); then
            tokens+=("$tok"); token_quoted+=("$tok_quoted")
            tok=""; tok_started=0; tok_quoted=0
          fi
          if [[ "$third" == ">" ]]; then
            tokens+=("&>>"); token_quoted+=(0); i=$((i + 3))
          else
            tokens+=("&>"); token_quoted+=(0); i=$((i + 2))
          fi
        else
          if (( tok_started )); then
            tokens+=("$tok"); token_quoted+=("$tok_quoted")
            tok=""; tok_started=0; tok_quoted=0
          fi
          if (( ${#tokens[@]} > 0 )); then
            inspect_simple_command "$depth" "${#tokens[@]}" "${tokens[@]}" "${token_quoted[@]}"
            tokens=(); token_quoted=()
          fi
          if [[ "$next" == "&" ]]; then i=$((i + 2)); else i=$((i + 1)); fi
        fi
        ;;
      ">")
        local fd=""
        if (( tok_started && !tok_quoted )) && [[ "$tok" =~ ^[0-9]+$ ]]; then
          fd="$tok"; tok=""; tok_started=0; tok_quoted=0
        elif (( tok_started )); then
          tokens+=("$tok"); token_quoted+=("$tok_quoted")
          tok=""; tok_started=0; tok_quoted=0
        fi

        if [[ "$next" == ">" ]]; then
          tokens+=("${fd}>>"); token_quoted+=(0); i=$((i + 2))
        elif [[ "$next" == "|" ]]; then
          tokens+=("${fd}>|"); token_quoted+=(0); i=$((i + 2))
        elif [[ "$next" == "&" ]]; then
          tokens+=("${fd}>&"); token_quoted+=(0); i=$((i + 2))
        else
          tokens+=("${fd}>"); token_quoted+=(0); i=$((i + 1))
        fi
        ;;
      "<")
        local fd=""
        if (( tok_started && !tok_quoted )) && [[ "$tok" =~ ^[0-9]+$ ]]; then
          fd="$tok"; tok=""; tok_started=0; tok_quoted=0
        elif (( tok_started )); then
          tokens+=("$tok"); token_quoted+=("$tok_quoted")
          tok=""; tok_started=0; tok_quoted=0
        fi

        if [[ "$next" == "<" && "$third" == "<" ]]; then
          tokens+=("${fd}<<<"); token_quoted+=(0); i=$((i + 3))
        elif [[ "$next" == "<" && "$third" == "-" ]]; then
          tokens+=("${fd}<<-"); token_quoted+=(0); i=$((i + 3))
        elif [[ "$next" == "<" ]]; then
          tokens+=("${fd}<<"); token_quoted+=(0); i=$((i + 2))
        elif [[ "$next" == ">" ]]; then
          tokens+=("${fd}<>"); token_quoted+=(0); i=$((i + 2))
        elif [[ "$next" == "&" ]]; then
          tokens+=("${fd}<&"); token_quoted+=(0); i=$((i + 2))
        else
          tokens+=("${fd}<"); token_quoted+=(0); i=$((i + 1))
        fi
        ;;
      *)
        tok+="$ch"
        tok_started=1
        i=$((i + 1))
        ;;
    esac
  done

  if (( tok_started )); then
    tokens+=("$tok")
    token_quoted+=("$tok_quoted")
  fi
  if (( ${#tokens[@]} > 0 )); then
    inspect_simple_command "$depth" "${#tokens[@]}" "${tokens[@]}" "${token_quoted[@]}"
  fi
}

# ------------------------------------------------------------------------------
# Dispatch selon l'outil Claude Code appelé
# ------------------------------------------------------------------------------
case "$TOOL_NAME" in
  Edit|MultiEdit|Write|NotebookEdit)
    TARGET_PATH="$(printf '%s' "$PAYLOAD" | jq -r '
      .tool_input.file_path
      // .tool_input.notebook_path
      // .tool_input.path
      // empty
    ')"
    [[ -n "$TARGET_PATH" ]] && check_target "$TARGET_PATH" "$WORK_DIR" "outil $TOOL_NAME"
    ;;

  Bash)
    BASH_CMD="$(printf '%s' "$PAYLOAD" | jq -r '.tool_input.command // empty')"
    [[ -n "$BASH_CMD" ]] && inspect_bash_command "$BASH_CMD" 0 "$WORK_DIR"
    ;;

  *)
    exit 0
    ;;
esac

exit 0

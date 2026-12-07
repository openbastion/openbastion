#!/usr/bin/env bash
# Les kits sbx (ADR-0182) installent les mêmes outils que la CI et que `make proto-tools` : chaque
# version d'un kit doit égaler sa source. Un agent qui construirait avec un autre Go ou un autre buf
# que la CI verrait passer ce qui échoue en CI, ou l'inverse. Lancé par `make agent-tooling-test`.
#
# ROOT=<dossier> éprouve une autre copie du dépôt (le banc d'essai y modifie une version).
set -Eeuo pipefail

root="${ROOT:-$(git rev-parse --show-toplevel)}"
backend="$root/kits/openbastion-backend/openbastion-backend.yaml"
frontend="$root/kits/openbastion-frontend/openbastion-frontend.yaml"
fails=0

# kit_default FICHIER ARG : la valeur par défaut de l'argument ARG du kit.
kit_default() {
  awk -v arg="$2" '
    /^args:/ { in_args = 1; next }
    in_args && /^[^ #]/ { in_args = 0 }
    in_args && $0 ~ "^  " arg ":[[:space:]]*$" { in_arg = 1; next }
    in_arg && /^  [A-Za-z]/ { in_arg = 0 }
    in_arg && /^    default:/ { v = $0; sub(/^    default:[[:space:]]*/, "", v); gsub(/"/, "", v); print v; exit }
  ' "$1"
}

# make_var NOM : la valeur de NOM := … dans le Makefile, sans le « v » de tête.
make_var() {
  awk -v name="$1" '$1 == name && $2 == ":=" { v = $3; sub(/^v/, "", v); print v; exit }' "$root/Makefile"
}

# same LIBELLÉ VALEUR_DU_KIT VALEUR_DE_RÉFÉRENCE SOURCE
same() {
  if [[ -z "$2" || -z "$3" ]]; then
    printf 'ÉCHEC  %s : valeur introuvable (kit « %s », %s « %s »)\n' "$1" "$2" "$4" "$3"
    fails=$((fails + 1))
  elif [[ "$2" != "$3" ]]; then
    printf 'ÉCHEC  %s : le kit dit %s, %s dit %s\n' "$1" "$2" "$4" "$3"
    fails=$((fails + 1))
  else
    printf 'ok     %s %s\n' "$1" "$2"
  fi
}

same "buf" "$(kit_default "$backend" bufVersion)" "$(make_var BUF_VERSION)" "Makefile (BUF_VERSION)"
same "protoc-gen-go" "$(kit_default "$backend" protobufGoVersion)" "$(make_var PROTOBUF_GO_VERSION)" "Makefile (PROTOBUF_GO_VERSION)"
same "protoc-gen-go-grpc" "$(kit_default "$backend" protobufGrpcVersion)" "$(make_var PROTOBUF_GRPC_VERSION)" "Makefile (PROTOBUF_GRPC_VERSION)"

# Chaque workflow qui fixe GO_VERSION ou NODE_VERSION : aucun ne doit diverger du kit.
check_workflows() {
  local label="$1" kit_value="$2" var="$3" wf value seen=0
  for wf in "$root"/.github/workflows/*.yml; do
    value="$(awk -v var="$var" '$1 == var":" { v = $2; gsub(/"/, "", v); print v; exit }' "$wf")"
    [[ -n "$value" ]] || continue
    seen=1
    same "$label" "$kit_value" "$value" "$(basename "$wf") ($var)"
  done
  (( seen )) || same "$label" "$kit_value" "" ".github/workflows ($var)"
}
check_workflows "go" "$(kit_default "$backend" goVersion)" GO_VERSION
check_workflows "node" "$(kit_default "$frontend" nodeVersion)" NODE_VERSION

(( fails == 0 )) || { printf 'versions des kits : %d écart(s)\n' "$fails"; exit 1; }
echo "versions des kits : alignées sur la CI et le Makefile"

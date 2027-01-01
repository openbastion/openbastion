#!/usr/bin/env bash
# Fail-closed gate for the reusable CI workflows (ADR-0077, ADR-0174).
#
# CHANGES_RESULT must be success, and CODE must say what the run had to check:
# - CODE=true: every required workflow succeeded;
# - CODE=false (documentation only): every required workflow was skipped, and the documentation
#   check (DOCS_RESULT) succeeded.
# Any other value, or a result missing, fails.
set -euo pipefail

failed=0
workflows=(GO INTEGRATION COMPOSE HELM AGENT POSTGRES FRONTEND SECURITY CONTAINERS)
declare -A names=([GO]="Go" [INTEGRATION]="Integration" [COMPOSE]="Docker Compose" [HELM]="Kubernetes chart" [AGENT]="Agent" [POSTGRES]="PostgreSQL"
  [FRONTEND]="Frontend" [SECURITY]="Security" [CONTAINERS]="Containers")

require() {
  local name="$1" want="$2" result="$3"
  if [[ "$result" == "$want" ]]; then
    printf 'PASS: %s (%s)\n' "$name" "$result"
  else
    printf '::error title=Required workflow did not conclude as expected::%s returned %s, expected %s\n' "$name" "${result:-<none>}" "$want"
    failed=1
  fi
}

require "Changes" success "${CHANGES_RESULT-}"

case "${CODE-}" in
  true)
    for w in "${workflows[@]}"; do
      var="${w}_RESULT"
      require "${names[$w]}" success "${!var-}"
    done
    ;;
  false)
    printf 'Documentation only (ADR-0174): the required workflows must be skipped, the documentation check must pass\n'
    for w in "${workflows[@]}"; do
      var="${w}_RESULT"
      require "${names[$w]}" skipped "${!var-}"
    done
    require "Documentation" success "${DOCS_RESULT-}"
    ;;
  *)
    printf '::error title=Unknown CI scope::CODE is %q, neither true nor false\n' "${CODE-}"
    failed=1
    ;;
esac

exit "$failed"

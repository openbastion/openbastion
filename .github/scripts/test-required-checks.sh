#!/usr/bin/env bash
# Exercise every gate input, in both scopes, against every conclusion (ADR-0077, ADR-0174).
set -euo pipefail

script="$(dirname "$0")/required-checks.sh"
workflows=(GO_RESULT INTEGRATION_RESULT COMPOSE_RESULT HELM_RESULT AGENT_RESULT POSTGRES_RESULT FRONTEND_RESULT SECURITY_RESULT CONTAINERS_RESULT)
states=(success failure cancelled skipped neutral timed_out action_required stale '')

# gate <CODE> <CHANGES> <DOCS> <workflow result>: every workflow at that result.
gate() {
  local code="$1" changes="$2" docs="$3" each="$4" assignments=() w
  for w in "${workflows[@]}"; do assignments+=("$w=$each"); done
  env CODE="$code" CHANGES_RESULT="$changes" DOCS_RESULT="$docs" "${assignments[@]}" bash "$script"
}
must_pass() { "$@" >/dev/null 2>&1 || { printf 'FAIL: %s unexpectedly failed\n' "$*" >&2; exit 1; }; }
must_fail() { if "$@" >/dev/null 2>&1; then printf 'FAIL: %s unexpectedly passed\n' "$*" >&2; exit 1; fi; }

# The two ways through.
must_pass gate true success skipped success
must_pass gate false success success skipped

# Code: the documentation check does not matter; each workflow must succeed.
for docs in "${states[@]}"; do must_pass gate true success "$docs" success; done
for code in true false; do
  if [[ "$code" == true ]]; then ok=success; docs=skipped; else ok=skipped; docs=success; fi
  for state in "${states[@]}"; do
    [[ "$state" == "$ok" ]] && continue
    for index in "${!workflows[@]}"; do
      assignments=()
      for w in "${!workflows[@]}"; do
        if [[ "$w" == "$index" ]]; then assignments+=("${workflows[$w]}=$state"); else assignments+=("${workflows[$w]}=$ok"); fi
      done
      if env CODE="$code" CHANGES_RESULT=success DOCS_RESULT="$docs" "${assignments[@]}" bash "$script" >/dev/null 2>&1; then
        printf 'FAIL: CODE=%s %s=%q unexpectedly passed\n' "$code" "${workflows[$index]}" "$state" >&2
        exit 1
      fi
    done
  done
  # A workflow result missing.
  for index in "${!workflows[@]}"; do
    assignments=()
    for w in "${!workflows[@]}"; do [[ "$w" == "$index" ]] || assignments+=("${workflows[$w]}=$ok"); done
    if env -u "${workflows[$index]}" CODE="$code" CHANGES_RESULT=success DOCS_RESULT="$docs" "${assignments[@]}" bash "$script" >/dev/null 2>&1; then
      printf 'FAIL: CODE=%s missing %s unexpectedly passed\n' "$code" "${workflows[$index]}" >&2
      exit 1
    fi
  done
done

# Documentation only: the documentation check must succeed.
for docs in "${states[@]}"; do [[ "$docs" == success ]] || must_fail gate false success "$docs" skipped; done
must_fail env -u DOCS_RESULT CODE=false CHANGES_RESULT=success GO_RESULT=skipped INTEGRATION_RESULT=skipped COMPOSE_RESULT=skipped HELM_RESULT=skipped AGENT_RESULT=skipped \
  POSTGRES_RESULT=skipped FRONTEND_RESULT=skipped SECURITY_RESULT=skipped CONTAINERS_RESULT=skipped bash "$script"

# The scope itself: established, and true or false.
for changes in "${states[@]}"; do
  [[ "$changes" == success ]] && continue
  must_fail gate true "$changes" skipped success
  must_fail gate false "$changes" success skipped
done
for code in '' TRUE False 1 0 yes 'true ' docs; do
  must_fail gate "$code" success success success
  must_fail gate "$code" success success skipped
done
must_fail env -u CODE CHANGES_RESULT=success DOCS_RESULT=success GO_RESULT=success INTEGRATION_RESULT=success COMPOSE_RESULT=success HELM_RESULT=success AGENT_RESULT=success \
  POSTGRES_RESULT=success FRONTEND_RESULT=success SECURITY_RESULT=success CONTAINERS_RESULT=success bash "$script"

printf 'PASS: required-checks gate rejects every unexpected, missing or unknown result, in both scopes\n'

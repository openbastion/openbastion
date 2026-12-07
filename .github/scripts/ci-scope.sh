#!/usr/bin/env bash
# What a CI run must check (ADR-0174): `code=true` runs every required workflow; `code=false`
# says that the change touches only docs/, .agents/ and NOTES_SANDBOX.md, which no build, test or
# image reads (the one file of them a check reads, the licence metadata, keeps its check). Fail
# closed: anything it cannot establish (an event other than a pull request or a push to a branch,
# a tag, no base, a diff that fails, nothing changed) is code.
#
# Input (environment): EVENT (github.event_name), REF_TYPE (github.ref_type), BASE and HEAD, the
# two commits the change goes from and to. Output: `code=true` or `code=false` on stdout, for
# $GITHUB_OUTPUT; the reason on stderr.
set -uo pipefail

code() {
  printf 'ci-scope: full CI — %s\n' "$1" >&2
  printf 'code=true\n'
  exit 0
}

case "${EVENT-}" in
  pull_request | push) ;;
  *) code "event ${EVENT-<none>} always runs everything" ;;
esac
[[ "${REF_TYPE-}" == "tag" ]] && code "a tag is a release"
[[ -n "${BASE-}" && -n "${HEAD-}" ]] || code "no base or head to compare"
[[ "$BASE" =~ ^0+$ ]] && code "a new branch has no base"

files="$(mktemp)"
trap 'rm -f "$files"' EXIT
# --no-renames: a file moved lists both its paths, so moving code into docs/ is a code change.
git diff --name-only -z --no-renames "$BASE...$HEAD" >"$files" 2>/dev/null || code "the diff $BASE...$HEAD failed"
[[ -s "$files" ]] || code "the diff lists no file"

while IFS= read -r -d '' path; do
  case "$path" in
    docs/* | .agents/* | NOTES_SANDBOX.md) ;;
    *) code "$(printf '%q' "$path") is not documentation" ;;
  esac
done <"$files"

printf 'ci-scope: documentation only (docs/, .agents/, NOTES_SANDBOX.md) — the required workflows are skipped\n' >&2
printf 'code=false\n'

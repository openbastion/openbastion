#!/usr/bin/env bash
# ci-scope.sh against a real repository: documentation only is `code=false`; anything else, and
# anything it cannot establish, is `code=true` (ADR-0174).
set -euo pipefail

script="$(cd "$(dirname "$0")" && pwd)/ci-scope.sh"
repo="$(mktemp -d)"
trap 'rm -rf "$repo"' EXIT
cd "$repo"
git init -q -b main
git config user.email ci@example.invalid
git config user.name ci
mkdir -p docs/adr .agents/rules services/x
echo a >docs/adr/a.md
echo a >.agents/rules/a.md
echo a >NOTES_SANDBOX.md
echo a >services/x/main.go
echo a >README.md
git add -A
git commit -qm base
base="$(git rev-parse HEAD)"

failed=0
# expect <want> <label> <change...>: on a branch from base, apply the change, commit, classify.
expect() {
  local want="$1" label="$2"
  shift 2
  git checkout -q -B case "$base"
  "$@"
  git add -A
  git commit -qm case --allow-empty
  local got
  got="$(EVENT=pull_request REF_TYPE=branch BASE="$base" HEAD="$(git rev-parse HEAD)" bash "$script" 2>/dev/null)"
  if [[ "$got" == "code=$want" ]]; then
    printf 'PASS: %s → code=%s\n' "$label" "$want"
  else
    printf 'FAIL: %s → %s, want code=%s\n' "$label" "$got" "$want" >&2
    failed=1
  fi
}

expect false "an ADR" sh -c 'echo b >>docs/adr/a.md'
expect false "a new doc in a new directory" sh -c 'mkdir -p docs/new && echo b >docs/new/b.md'
expect false "an agent rule" sh -c 'echo b >>.agents/rules/a.md'
expect false "the sandbox notes" sh -c 'echo b >>NOTES_SANDBOX.md'
expect false "all three together" sh -c 'echo b >>docs/adr/a.md; echo b >>.agents/rules/a.md; echo b >>NOTES_SANDBOX.md'
expect false "a doc deleted" git rm -q docs/adr/a.md
expect true "code" sh -c 'echo b >>services/x/main.go'
expect true "docs and code" sh -c 'echo b >>docs/adr/a.md; echo b >>services/x/main.go'
expect true "the root README" sh -c 'echo b >>README.md'
expect true "a code file moved into docs/" git mv services/x/main.go docs/main.go
expect true "a doc moved out of docs/" git mv docs/adr/a.md a.md
expect true "a directory named like docs" sh -c 'mkdir -p docsx && echo b >docsx/a.md'
expect true "a file named docs" sh -c 'echo b >docs.md'
expect true "NOTES_SANDBOX.md in a subdirectory" sh -c 'echo b >services/x/NOTES_SANDBOX.md'
expect true "a name that begins like the notes" sh -c 'echo b >NOTES_SANDBOX.md.orig'
expect true "a .github change" sh -c 'mkdir -p .github && echo b >.github/x.yml'
# A newline in a name is read as part of the name (-z), not as a second path.
expect false "a doc whose name holds a newline" sh -c 'printf b >"docs/adr/a
b.md"'
expect true "a code file whose name holds a newline and docs/" sh -c 'mkdir -p "services/x/a
docs" && printf b >"services/x/a
docs/b.md"'
expect true "nothing changed" true

# run <want> <label> <env...>: classify with the environment given.
run() {
  local want="$1" label="$2"
  shift 2
  local got
  got="$(env -i PATH="$PATH" "$@" bash "$script" 2>/dev/null)"
  if [[ "$got" == "code=$want" ]]; then
    printf 'PASS: %s → code=%s\n' "$label" "$want"
  else
    printf 'FAIL: %s → %s, want code=%s\n' "$label" "$got" "$want" >&2
    failed=1
  fi
}
git checkout -q -B docs "$base"
echo b >>docs/adr/a.md
git commit -qam docs
docs="$(git rev-parse HEAD)"
run false "a docs-only push to a branch" EVENT=push REF_TYPE=branch BASE="$base" HEAD="$docs"
run true "the weekly schedule" EVENT=schedule REF_TYPE=branch BASE="$base" HEAD="$docs"
run true "a manual run" EVENT=workflow_dispatch REF_TYPE=branch BASE="$base" HEAD="$docs"
run true "no event" REF_TYPE=branch BASE="$base" HEAD="$docs"
run true "a tag" EVENT=push REF_TYPE=tag BASE="$base" HEAD="$docs"
run true "no base" EVENT=push REF_TYPE=branch HEAD="$docs"
run true "no head" EVENT=push REF_TYPE=branch BASE="$base"
run true "a new branch (zero base)" EVENT=push REF_TYPE=branch BASE=0000000000000000000000000000000000000000 HEAD="$docs"
run true "a base that does not exist" EVENT=pull_request REF_TYPE=branch BASE=1111111111111111111111111111111111111111 HEAD="$docs"
run true "an option for a base" EVENT=pull_request REF_TYPE=branch BASE=--output=/dev/null HEAD="$docs"
exit "$failed"

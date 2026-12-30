#!/bin/sh
# Compares the env files of several installations of one host (ADR-0239) and fails when two of them
# share anything that must separate their clients:
#   deploy/docker-compose/check-installations.sh <env file> <env file> [...]
# It names the variables, never their values. It reads files: what is running may differ.
set -eu
if [ $# -lt 2 ]; then echo "check-installations.sh: give at least two env files" >&2; exit 2; fi
seen=""
for f in "$@"; do
  if [ ! -r "$f" ] || [ ! -s "$f" ]; then echo "check-installations.sh: $f is empty or cannot be read" >&2; exit 2; fi
  real="$(readlink -f "$f")"
  case "$seen" in *"|$real|"*) echo "check-installations.sh: $f is given twice" >&2; exit 2 ;; esac
  seen="$seen|$real|"
done
awk '
function problem(text) { print "check-installations.sh: " text; bad = 1 }
FNR == 1 { files[++n] = FILENAME }
/^[ \t]*(#|$)/ { next }
{
  line = $0; sub(/\r$/, "", line); sub(/^[ \t]*(export[ \t]+)?/, "", line)
  i = index(line, "="); if (!i) next
  key = substr(line, 1, i - 1); value = substr(line, i + 1)
  # One pair of quotes, and the blanks around, as Compose reads them.
  gsub(/^[ \t]+|[ \t]+$/, "", value)
  if (value ~ /^".*"$/ || value ~ /^\047.*\047$/) value = substr(value, 2, length(value) - 2)
  v[n, key] = value # the last one wins, as for Compose
  keys[key] = 1
}
END {
  split("INSTALLATION_NAME COMPOSE_PROJECT_NAME OB_TRUST_DOMAIN", required, " ")
  for (f = 1; f <= n; f++) {
    for (r = 1; r in required; r++)
      if (v[f, required[r]] == "") problem(files[f] ": " required[r] " is not set (init.sh --name draws it)")
    # What identifies or opens the installation: no value of one file in another, whatever its name there.
    for (key in keys) {
      value = v[f, key]; if (value == "") continue
      unique = key ~ /^(INSTALLATION_NAME|COMPOSE_PROJECT_NAME|OB_TRUST_DOMAIN|WEBAUTHN_RP_ID|WEBAUTHN_ORIGINS|DATABASE_NATIVE_HOST)$/
      secret = key ~ /(PASSWORD|_KEY|SECRET|TOKEN)(_|$)/ # and the path of a file that holds one
      if (key == "VIDEO_RECORDER_TRANSIT_KEY") { secret = 0; value = v[f, "VIDEO_RECORDER_TRANSIT_ADDR"] " " value; unique = 1 }
      if (key ~ /_PORT$/ && key ~ /^(OB|DATABASE_NATIVE)_/) { port[f, key] = value; continue }
      if (!unique && !secret) continue
      kind = secret ? "secret" : key
      if (((kind, value) in owner) && owner[kind, value] != f)
        problem(key " of " files[f] " has the value of " name[kind, value] " of " files[owner[kind, value]])
      else { owner[kind, value] = f; name[kind, value] = key }
    }
  }
  split("OB_GATEWAY_PORT=8080 OB_SSH_PORT=2222", defaults, " ")
  for (f = 1; f <= n; f++) {
    for (d = 1; d in defaults; d++) { split(defaults[d], kv, "="); if (port[f, kv[1]] == "") port[f, kv[1]] = kv[2]; keys[kv[1]] = 1 }
    for (key in keys) {
      p = port[f, key]; if (p == "") continue
      if ((p in taken) && taken[p] != f) problem(key " of " files[f] " is the port " p ", which " files[taken[p]] " uses")
      else taken[p] = f
    }
  }
  exit bad
}' "$@" >&2 && echo "check-installations.sh: $# installations, nothing shared"

#!/usr/bin/env bash
# The check on Microsoft Edge's updates, against pulses as the guest writes them.
set -euo pipefail
cd "$(dirname "$0")/../.."
script=.github/scripts/check-windows-edge-update.sh
quiet='cpu[MsMpEng#2824/s0=17%] top-path[] TermService=Running'

expect() { # expect pass|fail "text" "what" < log
  local want=$1 text=$2 what=$3 output status=0
  output=$(bash "$script" 2>&1) || status=$?
  if [[ $want == pass && $status -ne 0 ]] || [[ $want == fail && $status -eq 0 ]] || [[ $output != *"$text"* ]]; then
    echo "FAIL: $what: exit $status: $output" >&2
    exit 1
  fi
}

pulses() { # pulses N: N quiet lines, CRLF as COM1 sends them
  local i
  for (( i = 0; i < $1; i++ )); do printf 'OBPULSE 2026-12-24T18:19:49Z %s\r\n' "$quiet"; done
}

expect pass 'no Microsoft Edge update in 72 guest pulses' 'a quiet guest' < <(echo 'dockur: booting'; pulses 72)
expect fail 'updates itself' 'the updater itself' < <(pulses 40
  echo 'OBPULSE 2026-12-24T18:21:59Z cpu[mscorsvw#3460/s0=100% MicrosoftEdgeUpdate#2336/s0=27%] top-path[] TermService=Running'
  pulses 40)
expect fail 'updates itself' 'its installer, known by its path alone' < <(pulses 40
  echo 'OBPULSE 2026-12-24T18:22:22Z cpu[setup#5532/s0=99%] top-path[C:\Program Files (x86)\Microsoft\EdgeUpdate\Install\{CF71322F}\setup.exe] TermService=Running'
  pulses 40)
expect fail '71 guest pulse(s)' 'a pulse too short to tell' < <(pulses 71)
expect fail 'no guest pulse' 'a guest that says nothing' <<< 'dockur: booting'
echo 'PASS: Microsoft Edge update check'

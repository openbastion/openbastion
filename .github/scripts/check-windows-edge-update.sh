#!/usr/bin/env bash
# check-windows-edge-update.sh < LOG: fail when Microsoft Edge updates itself in the Windows guest.
# LOG is the container's whole output (docker logs, no --tail), where the guest's pulse
# (oem/rdp-setup.ps1) writes one OBPULSE line every 5 s with the programs that used at least 5 % of
# a core and the path of the busiest one. The updater wakes 2 to 4 minutes after a start (24 December
# 2026): under 6 minutes of pulse, 72 lines, nothing is proven, and that is a failure too. Lines are
# counted, not dates: the guest's clock jumps by hours when it sets its time zone.
set -euo pipefail

pulses=$(tr -d '\r\000' | grep -a 'OBPULSE ' || true)
if [[ -z $pulses ]]; then
  echo "::error::no guest pulse in the Windows log: nothing says whether Microsoft Edge updated itself" >&2
  exit 1
fi
updates=$(grep -a 'EdgeUpdate' <<< "$pulses" || true)
if [[ -n $updates ]]; then
  echo "::error::Microsoft Edge updates itself in the Windows guest: oem/rdp-setup.ps1 no longer stops it" >&2
  sed -n 1,5p <<< "$updates" | cut -c1-300 >&2
  exit 1
fi
count=$(wc -l <<< "$pulses")
if (( count < 72 )); then
  echo "::error::$count guest pulse(s), less than 72 (6 minutes): too few to rule out an Edge update" >&2
  exit 1
fi
echo "PASS: no Microsoft Edge update in $count guest pulses"

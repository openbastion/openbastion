#!/bin/sh
# Installs the OpenBastion agent on macOS, updates it, or removes it (ADR-0250).
#   ./install.sh               installs or updates; an enrolled agent stays enrolled
#   ./install.sh --uninstall   removes it, and keeps its key and its list
#   ./install.sh --purge       removes everything: the agent must be enrolled again
set -eu

name=openbastion-agent
label=it.openbastion.agent
account=_openbastion-agent
program=/usr/local/bin/$name
plist=/Library/LaunchDaemons/$label.plist
dir=/etc/$name
logs=/var/log/$name

[ "$(id -u)" = 0 ] || { echo "install.sh: run it as root" >&2; exit 1; }

# launchd answers before it has stopped the agent, and refuses to start one that is still stopping.
stop() {
	launchctl bootout system/$label 2>/dev/null || true
	for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
		launchctl print system/$label >/dev/null 2>&1 || return 0
		sleep 1
	done
	echo "install.sh: the agent does not stop" >&2
	exit 1
}

case "${1:-}" in
--uninstall | --purge)
	stop
	rm -f "$plist" "$program"
	if [ "$1" = --purge ]; then
		rm -rf "$dir" "$logs"
		dscl . -delete /Users/$account 2>/dev/null || true
		dscl . -delete /Groups/$account 2>/dev/null || true
		echo "The agent is removed, with its key. Revoke it in OpenBastion."
	else
		echo "The agent is removed. $dir still holds its key: --purge removes it."
	fi
	exit 0
	;;
"") ;;
*) echo "install.sh: unknown option $1" >&2; exit 1 ;;
esac

cd "$(dirname "$0")"
if ! dscl . -read /Users/$account >/dev/null 2>&1; then
	# A number of the system's range that neither an account nor a group has.
	id=400
	while dscl . -list /Users UniqueID | grep -q " $id\$" || dscl . -list /Groups PrimaryGroupID | grep -q " $id\$"; do
		id=$((id - 1))
		[ "$id" -gt 200 ] || { echo "install.sh: no number is left for the account $account" >&2; exit 1; }
	done
	dscl . -create /Groups/$account
	dscl . -create /Groups/$account PrimaryGroupID $id
	dscl . -create /Groups/$account RealName "OpenBastion agent"
	dscl . -create /Users/$account
	dscl . -create /Users/$account UniqueID $id
	dscl . -create /Users/$account PrimaryGroupID $id
	dscl . -create /Users/$account RealName "OpenBastion agent"
	dscl . -create /Users/$account UserShell /usr/bin/false
	dscl . -create /Users/$account NFSHomeDirectory /var/empty
	dscl . -create /Users/$account IsHidden 1
fi
install -d -m 0700 -o $account -g $account "$dir"
install -d -m 0750 -o $account -g $account "$logs"
install -d -m 0755 -o root -g wheel /usr/local/bin
install -m 0755 -o root -g wheel $name "$program.new"
mv -f "$program.new" "$program"
install -m 0644 -o root -g wheel $label.plist "$plist"

if [ -e "$dir/agent.json" ]; then
	stop
	launchctl bootstrap system "$plist"
	echo "Updated to $("$program" version --short), and restarted."
	exit 0
fi
cat <<TEXT
Installed: $("$program" version --short). Now:
  1. sudo -u $account $program enroll   and paste the enrolment
  2. sudo nano $dir/allowed-targets      what this agent may reach; empty, nothing
  3. sudo launchctl bootstrap system $plist
TEXT

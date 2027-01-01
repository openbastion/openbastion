#!/bin/sh
# Installs the OpenBastion Security Agent on macOS, updates it, or removes it (ADR-0251).
#   ./install.sh               installs or updates; an enrolled agent stays enrolled
#   ./install.sh --log-sudo    also has sudo write in the system's log what it allows: macOS keeps only what it
#                              refuses. An update keeps it
#   ./install.sh --watch-keys  also watches the authorized SSH keys: a helper that may read every file of this
#                              host gives their fingerprints. An update keeps it
#   ./install.sh --no-log-sudo, --no-watch-keys   stop that
#   ./install.sh --uninstall   removes it, and keeps its key
#   ./install.sh --purge       removes everything: the agent must be enrolled again
set -eu

name=openbastion-security-agent
label=it.openbastion.security-agent
account=_openbastion-security-agent
program=/usr/local/bin/$name
daemons=/Library/LaunchDaemons
dir=/etc/$name
data=/var/db/$name
logs=/var/log/$name
sudoers=/etc/sudoers.d/$name

[ "$(id -u)" = 0 ] || { echo "install.sh: run it as root" >&2; exit 1; }

# launchd answers before it has stopped a service, and refuses to start one that is still stopping.
stop() {
	launchctl bootout "system/$1" 2>/dev/null || true
	for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
		launchctl print "system/$1" >/dev/null 2>&1 || return 0
		sleep 1
	done
	echo "install.sh: $1 does not stop" >&2
	exit 1
}
# start [label]: the account it runs under may be a second old, and the directory of accounts not know it yet.
start() {
	for _ in 1 2 3 4 5 6 7 8 9 10; do
		launchctl bootstrap system "$daemons/$1.plist" 2>/dev/null && return 0
		sleep 1
	done
	launchctl bootstrap system "$daemons/$1.plist"
}

log_sudo= watch_keys=
[ -e "$sudoers" ] && log_sudo=yes
[ -e "$daemons/$label-keys.plist" ] && watch_keys=yes
for option in "$@"; do
	case "$option" in
	--uninstall | --purge)
		stop $label
		stop $label-log
		stop $label-keys
		rm -f "$daemons/$label.plist" "$daemons/$label-log.plist" "$daemons/$label-keys.plist" "$program" "$sudoers"
		rm -rf "$data/log" "$data/keys"
		if [ "$option" = --purge ]; then
			rm -rf "$dir" "$data" "$logs"
			dscl . -delete /Users/$account 2>/dev/null || true
			dscl . -delete /Groups/$account 2>/dev/null || true
			echo "The Security Agent is removed, with its key. Revoke this host in OpenBastion."
		else
			echo "The Security Agent is removed. $dir still holds its key: --purge removes it."
		fi
		exit 0
		;;
	--log-sudo) log_sudo=yes ;;
	--no-log-sudo) log_sudo= ;;
	--watch-keys) watch_keys=yes ;;
	--no-watch-keys) watch_keys= ;;
	*) echo "install.sh: unknown option $option" >&2; exit 1 ;;
	esac
done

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
	dscl . -create /Groups/$account RealName "OpenBastion Security Agent"
	dscl . -create /Users/$account
	dscl . -create /Users/$account UniqueID $id
	dscl . -create /Users/$account PrimaryGroupID $id
	dscl . -create /Users/$account RealName "OpenBastion Security Agent"
	dscl . -create /Users/$account UserShell /usr/bin/false
	dscl . -create /Users/$account NFSHomeDirectory /var/empty
	dscl . -create /Users/$account IsHidden 1
fi
install -d -m 0700 -o $account -g $account "$dir"
install -d -m 0755 -o root -g wheel "$data"
install -d -m 0700 -o $account -g $account "$data/state"
# Whoever owns the first is who reads the log of this host for the agent: never root. The second is written by the
# helper of the keys, and the agent only reads it.
install -d -m 0700 -o $account -g $account "$data/log"
install -d -m 0750 -o root -g $account "$data/keys"
install -d -m 0755 -o root -g wheel "$logs" "$logs/log"
install -d -m 0750 -o $account -g $account "$logs/agent"
install -d -m 0755 -o root -g wheel /usr/local/bin
install -m 0755 -o root -g wheel $name "$program.new"
mv -f "$program.new" "$program"

if [ -n "$log_sudo" ]; then
	printf '# Put there by the OpenBastion Security Agent, which its install.sh --no-log-sudo removes.\nDefaults log_allowed\n' >"$data/sudoers.new"
	visudo -cqf "$data/sudoers.new" || { rm -f "$data/sudoers.new"; echo "install.sh: this sudo does not know log_allowed" >&2; exit 1; }
	install -m 0440 -o root -g wheel "$data/sudoers.new" "$sudoers"
	rm -f "$data/sudoers.new"
else
	rm -f "$sudoers"
fi

install -m 0644 -o root -g wheel $label-log.plist "$daemons/"
stop $label-log
start $label-log
stop $label-keys
if [ -n "$watch_keys" ]; then
	install -m 0644 -o root -g wheel $label-keys.plist "$daemons/"
	start $label-keys
	echo "The authorized SSH keys are watched: a helper may read every file of this host, and has no network."
else
	rm -f "$daemons/$label-keys.plist" "$data/keys/keys.json"
fi
install -m 0644 -o root -g wheel $label.plist "$daemons/"
[ -n "$log_sudo" ] || echo "sudo says here only what it refuses. ./install.sh --log-sudo has it say what it allows."

if [ -e "$dir/agent.json" ]; then
	stop $label
	start $label
	echo "Updated to $("$program" version --short), and restarted."
	exit 0
fi
cat <<TEXT
Installed: $("$program" version --short). Now:
  1. sudo -u $account $program enroll   and paste the enrolment
  2. sudo launchctl bootstrap system $daemons/$label.plist
TEXT

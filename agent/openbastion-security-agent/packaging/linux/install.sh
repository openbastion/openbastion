#!/bin/sh
# Installs the OpenBastion Security Agent on Linux with systemd, updates it, or removes it (ADR-0251).
#   ./install.sh               installs or updates; an enrolled agent stays enrolled
#   ./install.sh --watch-keys  also watches the authorized SSH keys: a helper that may read every file of this
#                              host, without network, gives their fingerprints. An update keeps it
#   ./install.sh --no-watch-keys   stops that
#   ./install.sh --uninstall   removes it, and keeps its key
#   ./install.sh --purge       removes everything: the agent must be enrolled again
set -eu

name=openbastion-security-agent
program=/usr/local/bin/$name
unit=/etc/systemd/system/$name.service
dir=/etc/$name
state=/var/lib/$name
keys=$name-keys # the privileged helper, and its account

[ "$(id -u)" = 0 ] || { echo "install.sh: run it as root" >&2; exit 1; }
[ -d /run/systemd/system ] && [ -x /usr/bin/journalctl ] || { echo "install.sh: this host does not run systemd" >&2; exit 1; }

case "${1:-}" in
--uninstall | --purge)
	systemctl disable --now $keys.timer $name >/dev/null 2>&1 || true
	systemctl stop $keys.service >/dev/null 2>&1 || true
	rm -f "$unit" "$program" /etc/systemd/system/$keys.service /etc/systemd/system/$keys.timer
	rm -rf /run/$keys
	systemctl daemon-reload
	if [ "$1" = --purge ]; then
		rm -rf "$dir" "$state"
		userdel $keys 2>/dev/null || true
		userdel $name 2>/dev/null || true
		echo "The Security Agent is removed, with its key. Revoke this host in OpenBastion."
	else
		echo "The Security Agent is removed. $dir still holds its key: --purge removes it."
	fi
	exit 0
	;;
"" | --watch-keys | --no-watch-keys) ;;
*) echo "install.sh: unknown option $1" >&2; exit 1 ;;
esac

cd "$(dirname "$0")"
getent passwd $name >/dev/null || useradd --system --user-group --no-create-home --home-dir / --shell /usr/sbin/nologin $name
install -d -m 0700 -o $name -g $name "$dir"
install -d -m 0755 -o root -g root /usr/local/bin
# Beside, then in its place: a running program cannot be written over.
install -m 0755 -o root -g root $name "$program.new"
mv -f "$program.new" "$program"
install -m 0644 -o root -g root $name.service "$unit"
watch=${1:-}
if [ -z "$watch" ] && [ -e /etc/systemd/system/$keys.timer ]; then
	watch=--watch-keys
fi
if [ "$watch" = --watch-keys ]; then
	getent passwd $keys >/dev/null || useradd --system --gid $name --no-create-home --home-dir / --shell /usr/sbin/nologin $keys
	install -m 0644 -o root -g root $keys.service $keys.timer /etc/systemd/system/
	systemctl daemon-reload
	systemctl enable $keys.timer >/dev/null 2>&1
	systemctl restart $keys.timer
	echo "The authorized SSH keys are watched: $keys may read every file of this host, and has no network."
elif [ "$watch" = --no-watch-keys ]; then
	systemctl disable --now $keys.timer >/dev/null 2>&1 || true
	systemctl stop $keys.service >/dev/null 2>&1 || true
	rm -f /etc/systemd/system/$keys.service /etc/systemd/system/$keys.timer
	rm -rf /run/$keys
	userdel $keys 2>/dev/null || true
fi
systemctl daemon-reload
systemctl enable $name >/dev/null 2>&1

if [ -e "$dir/agent.json" ]; then
	# An agent that has just failed several times may not start, for systemd, until this.
	systemctl reset-failed $name 2>/dev/null || true
	systemctl restart $name
	echo "Updated to $("$program" version --short), and restarted."
	exit 0
fi
cat <<TEXT
Installed: $("$program" version --short). Now:
  1. sudo -u $name $program enroll   and paste the enrolment
  2. sudo systemctl start $name
TEXT

#!/bin/sh
# Installs the OpenBastion agent on Linux with systemd, updates it, or removes it (ADR-0250).
#   ./install.sh               installs or updates; an enrolled agent stays enrolled
#   ./install.sh --uninstall   removes it, and keeps its key and its list
#   ./install.sh --purge       removes everything: the agent must be enrolled again
set -eu

name=openbastion-agent
program=/usr/local/bin/$name
unit=/etc/systemd/system/$name.service
dir=/etc/$name

[ "$(id -u)" = 0 ] || { echo "install.sh: run it as root" >&2; exit 1; }
[ -d /run/systemd/system ] || { echo "install.sh: this host does not run systemd" >&2; exit 1; }

case "${1:-}" in
--uninstall | --purge)
	systemctl disable --now $name >/dev/null 2>&1 || true
	rm -f "$unit" "$program"
	systemctl daemon-reload
	if [ "$1" = --purge ]; then
		rm -rf "$dir"
		userdel $name 2>/dev/null || true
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
getent passwd $name >/dev/null || useradd --system --user-group --no-create-home --home-dir / --shell /usr/sbin/nologin $name
install -d -m 0700 -o $name -g $name "$dir"
install -d -m 0755 -o root -g root /usr/local/bin
# Beside, then in its place: a running program cannot be written over.
install -m 0755 -o root -g root $name "$program.new"
mv -f "$program.new" "$program"
install -m 0644 -o root -g root $name.service "$unit"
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
  2. sudoedit $dir/allowed-targets       what this agent may reach; empty, nothing
  3. sudo systemctl start $name
TEXT

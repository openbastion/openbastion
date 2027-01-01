#!/usr/bin/env bash
# The Security Agent on a real host (ADR-0251): TestRealHost, TestRealMac or TestRealWindows, which installs it,
# adds accounts and erases the journal. Linux: it wants systemd, OpenSSH, sudo, and root. macOS and Windows
# (Git Bash, as an administrator, with a service sshd): --on-this-host only.
#   scripts/ci/test-security-agent.sh                  in a systemd of its own, over a copy of this root that
#                                                      is gone at the end
#   scripts/ci/test-security-agent.sh --on-this-host   on this one: a machine that is thrown away
# OPENBASTION_SECURITY_AGENT_PACKAGE is the directory of an unpacked package; without it, one is made here.
set -euo pipefail
cd "$(dirname "$0")/../.."
test=TestRealHost packaging=linux program=openbastion-security-agent base=/var/tmp
case $(uname -s) in
Darwin) test=TestRealMac packaging=macos ;;
MINGW* | MSYS*) test=TestRealWindows packaging=windows program+=.exe base=$(cygpath "$TEMP") ;;
esac
[[ $packaging == linux || ${1:-} == --on-this-host ]] || { echo "here, only --on-this-host: it changes this host" >&2; exit 1; }
work=$(mktemp -d "$base/security-agent-XXXXXX")
trap 'rm -rf "$work"' EXIT
mkdir "$work/package"
if [[ -n ${OPENBASTION_SECURITY_AGENT_PACKAGE:-} ]]; then
	cp -p "$OPENBASTION_SECURITY_AGENT_PACKAGE"/* "$work/package/"
else
	cp -p agent/openbastion-security-agent/packaging/$packaging/* "$work/package/"
	CGO_ENABLED=0 go build -trimpath -o "$work/package/$program" ./agent/openbastion-security-agent/cmd/openbastion-security-agent
fi
go test -c -o "$work/real-host.test.exe" ./services/recording-audit/host-telemetry/internal/interfaces
chmod -R a+rX "$work"
export OPENBASTION_SECURITY_AGENT_PACKAGE=$work/package
run=("$work/real-host.test.exe" -test.v -test.timeout 15m -test.run "^$test\$")

if [[ $packaging == windows ]]; then
	OPENBASTION_SECURITY_AGENT_PACKAGE=$(cygpath -w "$work/package")
	# Our client opens a desktop on Windows Server 2022. The later ones of GitHub end its CredSSP.
	if [[ $(uname -s) == *-20348* ]]; then
		go test -c -o "$work/rdp.test.exe" ./pkg/rdp
		OPENBASTION_RDP_CLIENT=$(cygpath -w "$work/rdp.test.exe") && export OPENBASTION_RDP_CLIENT
	fi
	"${run[@]}" | tee "$work/log"
elif [[ ${1:-} == --on-this-host ]]; then
	sudo --preserve-env=OPENBASTION_SECURITY_AGENT_PACKAGE "${run[@]}" | tee "$work/log"
else
	cat >"$work/boot" <<'BOOT'
set -euo pipefail
work=$1 top=/dev/shm/security-agent
mount --make-rprivate /
mkdir -p $top && mount -t tmpfs none $top && mkdir $top/{up,work,root}
mount -t overlay none -o lowerdir=/,upperdir=$top/up,workdir=$top/work $top/root
root=$top/root
mount -t proc none $root/proc
mount --rbind /sys $root/sys
mount -t cgroup2 none $root/sys/fs/cgroup
mount --rbind /dev $root/dev
mount -t tmpfs none $root/run
mount -t tmpfs none $root/tmp
mount --bind "$work" "$root$work"
ip link set lo up
# A target of its own: nothing of what this machine starts.
mkdir -p $root/etc/systemd/system/real-host.target.wants
printf '[Unit]\nRequires=sysinit.target systemd-user-sessions.service\nAfter=sysinit.target systemd-user-sessions.service\n' >$root/etc/systemd/system/real-host.target
printf '[Unit]\nAfter=systemd-user-sessions.service\n[Service]\nType=oneshot\nExecStart=/bin/bash %s/run\nExecStopPost=/bin/systemctl poweroff --force --force\nStandardOutput=append:%s/log\nStandardError=append:%s/log\n' "$work" "$work" "$work" >$root/etc/systemd/system/real-host.service
ln -s ../real-host.service $root/etc/systemd/system/real-host.target.wants/
# Not a chroot: a user would have no namespace of their own in it, and one of the attacks needs it.
mkdir $root/old && cd $root && pivot_root . old && umount -l /old
exec env -i container=sandbox PATH="$PATH" /lib/systemd/systemd --unit=real-host.target --log-target=null
BOOT
	printf 'export HOME=/root PATH=%q OPENBASTION_SECURITY_AGENT_PACKAGE=%q\n%s\n' "$PATH" "$work/package" "${run[*]@Q}" >"$work/run"
	: >"$work/log"
	tail -f "$work/log" &
	shown=$!
	timeout 600 unshare --mount --pid --fork --kill-child --ipc --uts --net --cgroup bash "$work/boot" "$work" </dev/null >"$work/boot.log" 2>&1 || true
	sleep .3
	kill $shown
	[[ -s $work/log ]] || cat "$work/boot.log"
fi
grep -q -- "^--- PASS: $test" "$work/log"

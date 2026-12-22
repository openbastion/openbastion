#!/usr/bin/env bash
# Makes, in DIR, what docker-compose.yml and the Windows interop test need (ADR-0071):
#   - a test authority and the RDP certificate of "rdp-windows.test", signed by it;
#   - oem/: install.bat, rdp-setup.ps1, rdp-video.ps1 and .vbs, the certificate as a PFX and its password, for Windows;
#   - shared/: where Windows copies its RDP event logs (oem/rdp-setup.ps1);
#   - compose.env (for docker compose) and test.env (for make test-rdp-windows).
# DEPTH, 16 by default, is the colour depth the target allows a client without the graphics
# pipeline: 16 is Windows as installed (ADR-0086); 32 allows 32 bpp by policy, to try the 32-bpp
# path (RDP 6.0 planar) against Windows.
# SESSION, none by default: the target is ready with no session open, a server's common case.
# console keeps the session dockur opens at the console for the user, to take it over by RDP.
# KEYBOARD, en-US by default: the user's keyboard layout; fr-FR is AZERTY. The operator types
# physical keys (scancodes) and the target reads them with its own layout (ADR-0088).
# VERSION, 2022 by default: the Windows Server dockur installs; 2019 is the other one ADR-0071's
# matrix asks for (increment 4).
# DOMAIN, none by default: kerberos makes this Windows its own domain controller, openbastion.test
# (ADR-0100, increment 4), with incoming NTLM refused. A base Kerberos image promotes AD DS during
# the image build but contains no krbop password; each clone receives a fresh password on shared/run.
# The legacy install still creates its test user from a one-time OEM password. rdsh makes this
# Windows a Remote Desktop Session Host with its own license server (ADR-0099, increment 2).
# WINDOWS_IMAGE (ADR-0173), empty by default: Windows is installed by this run, as always. base
# makes the image the CI clones: no certificate in oem/, the user's password thrown away, and
# run-setup.ps1 left to run at every start. clone starts from that image: the certificate, its
# password, the user's password, colour depth and session request go to shared/run/, where
# run-setup.ps1 takes them, instead of oem/, which a started image never reads. One image per
# VERSION/keyboard; base is DEPTH 16; a clone may set DEPTH 16 or 32 for that run (32 is allowed by
# policy before first logon). A console clone uses a one-time AutoAdminLogon with this run's password.
# The Kerberos base/clone profile is 2022 en-US, 16 bpp, no session. The base image has the forest,
# SPN and NTLM policy; the clone creates/resets krbop with this run's password before readiness.
# The pin and the roots are known before Windows starts: nothing is learnt from the target.
# Everything here is for one run and is never committed.
set -euo pipefail
dir=${1:?usage: prepare.sh DIR [DEPTH] [SESSION] [KEYBOARD] [VERSION] [DOMAIN]}
depth=${2:-16}
case "$depth" in 16 | 32) ;; *) echo "DEPTH must be 16 or 32, not $depth" >&2; exit 2 ;; esac
session=${3:-none}
case "$session" in none | console) ;; *) echo "SESSION must be none or console, not $session" >&2; exit 2 ;; esac
keyboard=${4:-en-US}
case "$keyboard" in en-US | fr-FR) ;; *) echo "KEYBOARD must be en-US or fr-FR, not $keyboard" >&2; exit 2 ;; esac
version=${5:-2022}
case "$version" in 2022 | 2019) ;; *) echo "VERSION must be 2022 or 2019, not $version" >&2; exit 2 ;; esac
domain=${6:-none}
case "$domain" in none | kerberos | rdsh) ;; *) echo "DOMAIN must be none, kerberos or rdsh, not $domain" >&2; exit 2 ;; esac
if [ "$domain" = kerberos ] && [ "$version" != 2022 ]; then
  echo "DOMAIN=kerberos runtime images require Windows Server 2022, not $version" >&2
  exit 2
fi
image=${WINDOWS_IMAGE:-}
case "$image" in "" | base | clone) ;; *) echo "WINDOWS_IMAGE must be empty, base or clone, not $image" >&2; exit 2 ;; esac
# What a started image can still change is set by run-setup.ps1 at its start: the certificate, the
# passwords, the colour depth and (for the console profile) a one-time interactive logon. The
# keyboard of the installation and a domain are baked while Windows installs.
case "$image/$depth/$session/$keyboard/$domain" in
"/"*) ;;
base/16/none/en-US/none | base/16/none/fr-FR/none | clone/16/none/en-US/none | clone/32/none/en-US/none | clone/16/console/en-US/none | base/16/none/en-US/kerberos | clone/16/none/en-US/kerberos) ;;
*)
  echo "unsupported WINDOWS_IMAGE profile: image=$image depth=$depth session=$session keyboard=$keyboard domain=$domain" >&2
  exit 2
  ;;
esac
here=$(cd "$(dirname "$0")" && pwd)
name=rdp-windows.test
mkdir -p "$dir/oem" "$dir/storage" "$dir/dump" "$dir/shared"
umask 077
cd "$dir"

openssl req -x509 -newkey rsa:3072 -nodes -days 2 -subj "/CN=OpenBastion Windows RDP test authority" \
  -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign" \
  -keyout ca.key -out ca.pem 2>/dev/null
openssl req -newkey rsa:2048 -nodes -subj "/CN=$name" -keyout rdp.key -out rdp.csr 2>/dev/null
printf 'subjectAltName=DNS:%s\nextendedKeyUsage=serverAuth\nkeyUsage=critical,digitalSignature,keyEncipherment\nbasicConstraints=critical,CA:FALSE\n' "$name" > rdp.ext
openssl x509 -req -in rdp.csr -CA ca.pem -CAkey ca.key -CAcreateserial -days 2 -extfile rdp.ext -out rdp.pem 2>/dev/null

pfx_password=$(openssl rand -hex 24)
# SHA1/3DES: what every Windows Server imports, for a key that lives two days.
openssl pkcs12 -export -in rdp.pem -inkey rdp.key -out oem/rdp.pfx -passout "pass:$pfx_password" \
  -certpbe PBE-SHA1-3DES -keypbe PBE-SHA1-3DES -macalg sha1
printf '%s' "$pfx_password" > oem/rdp.pfx.pass
# cmd.exe reads a batch file line by line on CRLF: the copy is converted, the source stays LF.
sed 's/$/\r/' "$here/oem/install.bat" > oem/install.bat
cp "$here/oem/rdp-setup.ps1" oem/
cp "$here/oem/rdp-session-utils.ps1" oem/
cp "$here/oem/rdp-video.ps1" oem/
sed 's/$/\r/' "$here/oem/rdp-video.vbs" > oem/rdp-video.vbs
printf '%s' "$depth" > oem/color-depth
printf '%s' "$session" > oem/session
printf '%s' "$keyboard" > oem/keyboard
printf '%s' "$name" > oem/server-name
if [ "$domain" = rdsh ]; then
  printf '%s' rdsh > oem/rdsh
  cp "$here/oem/rdsh-setup.ps1" "$here/oem/rdsh-ready.ps1" oem/
fi
if [ "$domain" = kerberos ]; then
  printf '%s' openbastion.test > oem/domain
  cp "$here/oem/kerberos-dc.ps1" "$here/oem/kerberos-ready.ps1" "$here/oem/kerberos-clone-setup.ps1" oem/
  if [ "$image" != base ]; then
    # A legacy install carries the password through OEM until first readiness. A runtime clone
    # receives a fresh password on its private share; no account credential is baked into the image.
    kerberos_auth="Kb-$(openssl rand -hex 12)-K1"
    printf '%s' "$kerberos_auth" > kerberos-auth
    chmod 600 kerberos-auth
    if [ "$image" = clone ]; then
      mkdir -p shared/run
      printf '%s' "$kerberos_auth" > shared/run/kerberos-password
    else
      printf '%s' "$kerberos_auth" > oem/kerberos.pass
    fi
  fi
fi

pin=$(openssl x509 -in rdp.pem -outform DER | openssl dgst -sha256 | awk '{print $NF}')
# Windows rejects a password without three of: lower, upper, digit, symbol.
operator_auth="Ob-$(openssl rand -hex 12)-W1"
if [ "$image" != base ]; then
  printf '%s' "$operator_auth" > operator-auth
  chmod 600 operator-auth
fi
case "$image" in
base)
  # No secret in the image: no certificate; the installation's password (compose.env) goes with the
  # runner, and rdp-setup.ps1 removes it from where Setup leaves it.
  rm -f oem/rdp.pfx oem/rdp.pfx.pass
  printf base > oem/base
  cp "$here/oem/run-setup.ps1" oem/
  ;;
clone)
  # This run's secrets, for run-setup.ps1 in the started image; it removes them from the share.
  mkdir -p shared/run
  mv oem/rdp.pfx oem/rdp.pfx.pass shared/run/
  printf '%s' "$operator_auth" > shared/run/operator-password
  printf '%s' "$depth" > shared/run/color-depth
  printf '%s' "$session" > shared/run/session
  chmod 755 shared/run
  chmod 644 shared/run/*
  ;;
esac
chmod 755 oem storage shared
chmod 644 oem/*

# Only the image-build path still uses Docker Compose to install Windows. Runtime clones
# are already running as GitHub Actions services and must not create a second copy of the
# per-run operator password in an unused Compose environment file.
if [ "$image" != clone ]; then
  cat > compose.env <<ENV
WINDOWS_PASSWORD=$operator_auth
WINDOWS_STORAGE_DIR=$dir/storage
WINDOWS_OEM_DIR=$dir/oem
WINDOWS_SHARED_DIR=$dir/shared
WINDOWS_KEYBOARD=$keyboard
WINDOWS_VERSION=$version
ENV
fi
if [ "$image" != base ]; then
cat > test.env <<ENV
RDP_WINDOWS=1
RDP_WINDOWS_ADDRESS=127.0.0.1:3389
RDP_WINDOWS_USER=operator
RDP_WINDOWS_AUTH_FILE=$dir/operator-auth
RDP_WINDOWS_CA_FILE=$dir/ca.pem
RDP_WINDOWS_PIN=$pin
RDP_WINDOWS_SERVER_NAME=$name
RDP_WINDOWS_DUMP=$dir/dump
RDP_WINDOWS_BPP=$depth
RDP_WINDOWS_SESSION=$session
RDP_WINDOWS_KEYBOARD=$keyboard
RDP_WINDOWS_VERSION=$version
RDP_WINDOWS_SHARED=$dir/shared
RDP_WINDOWS_CONTAINER=openbastion-rdp-windows
RDP_WINDOWS_STORAGE=$dir/storage
ENV
# A clone has nothing to install: its wait ends soon after it presents the pinned certificate
# without saying it is ready (ADR-0173, readyWatch in the Windows tests).
if [ "$image" = clone ]; then
  echo RDP_WINDOWS_CLONE=1 >> test.env
fi
if [ "$domain" = rdsh ]; then
  echo RDP_WINDOWS_RDSH=1 >> test.env
fi
if [ "$domain" = kerberos ]; then
  cat >> test.env <<ENV
RDP_WINDOWS_KERBEROS=1
RDP_WINDOWS_KERBEROS_REALM=OPENBASTION.TEST
RDP_WINDOWS_KERBEROS_LOGON_DOMAIN=OPENBASTION
RDP_WINDOWS_KERBEROS_KDC=127.0.0.1:88
RDP_WINDOWS_KERBEROS_USER=krbop
RDP_WINDOWS_KERBEROS_AUTH_FILE=$dir/kerberos-auth
ENV
fi
fi
echo "prepared $dir: the RDP certificate of $name, pin $pin"

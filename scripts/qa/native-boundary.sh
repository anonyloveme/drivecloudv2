#!/usr/bin/env bash
# Standalone public data preflight. Must run ONLY in a fresh standard GitHub ARM runner.
set -euo pipefail; umask 077
[[ $# == 1 && "$1" == hosted-public-manual-arm64 && $EUID == 0 ]]
# Defense against accidental standalone use on a real server. Trust boundary is the
# manual hosted-only workflow, not self-asserted markers on an arbitrary host.
[[ -s /imagegeneration/imagedata.json && -d /opt/hostedtoolcache ]]
( . /etc/os-release; [[ "$ID" == ubuntu && "$VERSION_ID" == 24.04 ]] )
[[ "$(uname -m)" == aarch64 && "$(cat /proc/1/comm)" == systemd ]]
[[ "$(stat -fc %T /sys/fs/cgroup)" == cgroup2fs ]]
[[ $(df -PB1 /var/tmp | awk 'END{print $4}') -ge 8589934592 ]]
T=$(mktemp -d /var/tmp/dc-native-boundary.XXXXXXXX)
N="dcqa-${T##*.}"; D="$T/rootfs"; L=""; launcher=""
exec 3>&1; exec >"$T/private-log" 2>&1
stage=init
finish(){
 local rc=$?
 trap - EXIT
 if [[ -n "$launcher" ]]; then machinectl terminate "$N" || true; fi
 if [[ -n "$L" ]] && [[ "$(losetup -n -O BACK-FILE "$L")" == "$T/scratch.ext4" ]]; then losetup -d "$L" || true; fi
 if [[ $rc != 0 ]]; then printf 'NATIVE_BOUNDARY_FAIL stage=%s\n' "$stage" >&3; fi
 exit "$rc"
}
trap finish EXIT
stage=os-packages
export DEBIAN_FRONTEND=noninteractive
apt-get -o Acquire::Retries=1 update
apt-get install -y --no-install-recommends debootstrap debian-archive-keyring systemd-container e2fsprogs gnupg curl
stage=bootstrap
# Noble's 2023 Debian keyring predates Trixie. Fetch the exact Bookworm
# keyring package via authenticated apt metadata using trusted Bookworm keys.
# All apt source/list/cache/package files are isolated under this QA directory.
BW="$T/bookworm-apt"; install -d -m700 "$BW" "$BW/lists" "$BW/cache"
printf '%s\n' 'deb [arch=arm64 signed-by=/usr/share/keyrings/debian-archive-keyring.gpg,B8B80B5B623EAB6AD8775C45B7C5D7D6350947F8,4D64FEC119C2029067D6E791F8D2585B8783D481] https://deb.debian.org/debian bookworm main' >"$BW/source.list"
BWAPT=(apt-get -o "Dir::Etc::sourcelist=$BW/source.list" -o Dir::Etc::sourceparts=- -o "Dir::State::lists=$BW/lists" -o "Dir::Cache=$BW/cache" -o Acquire::AllowInsecureRepositories=false -o Acquire::AllowDowngradeToInsecureRepositories=false -o APT::Get::AllowUnauthenticated=false -o Acquire::Retries=1)
"${BWAPT[@]}" update
(cd "$BW"; "${BWAPT[@]}" download debian-archive-keyring=2023.3+deb12u2)
debfiles=("$BW"/debian-archive-keyring_*.deb)
[[ ${#debfiles[@]} == 1 && -f "${debfiles[0]}" && ! -L "${debfiles[0]}" ]]
[[ $(dpkg-deb -f "${debfiles[0]}" Package) == debian-archive-keyring && $(dpkg-deb -f "${debfiles[0]}" Version) == 2023.3+deb12u2 ]]
dpkg-deb -x "${debfiles[0]}" "$BW/keyring-package"
# Export only the exact official Debian 13 archive and release primary keys.
archive_fpr=04B54C3CDCA79751B16BC6B5225629DF75B188BD
release_fpr=41587F7DB8C774BCCF131416762F67A0B2C39DE4
install -d -m700 "$BW/gnupg"
gpg --homedir "$BW/gnupg" --batch --no-default-keyring --keyring "$BW/keyring-package/usr/share/keyrings/debian-archive-keyring.gpg" --export "$archive_fpr" "$release_fpr" >"$BW/trixie.gpg"
actual_fprs=$(gpg --homedir "$BW/gnupg" --batch --show-keys --with-colons "$BW/trixie.gpg" | awk -F: '$1=="pub"{p=1;next} p&&$1=="fpr"{print $10;p=0}' | sort)
[[ "$actual_fprs" == "$archive_fpr"$'\n'"$release_fpr" ]]
# Require successful OpenPGP verification, never fall back to HTTPS alone.
debootstrap --force-check-gpg --arch=arm64 --keyring="$BW/trixie.gpg" --include=systemd-sysv,dbus,ca-certificates,iproute2,iptables,busybox-static,python3-minimal,util-linux trixie "$D" https://deb.debian.org/debian
stage=docker-packages
curl --fail --silent --show-error --proto '=https' https://download.docker.com/linux/debian/gpg -o "$T/docker.asc"
[[ $(gpg --batch --show-keys --with-colons "$T/docker.asc" | awk -F: '$1=="pub"{p=1;next} p&&$1=="fpr"{print $10;p=0}') == 9DC858229FC7DD38854AE2D88D81803C0EBFCD88 ]]
install -m644 "$T/docker.asc" "$D/usr/share/keyrings/dc-docker.asc"
printf '%s\n' 'deb [arch=arm64 signed-by=/usr/share/keyrings/dc-docker.asc] https://download.docker.com/linux/debian trixie stable' >"$D/etc/apt/sources.list.d/dc-docker.list"
printf '#!/bin/sh\nexit 101\n' >"$D/usr/sbin/policy-rc.d"; chmod 755 "$D/usr/sbin/policy-rc.d"
# Package setup uses a fresh nspawn root, no secrets, no host Docker socket.
setup(){ systemd-nspawn -q --settings=no --register=no --directory="$D" --resolv-conf=copy-host -- "$@"; }
setup apt-get update
setup apt-get install -y --no-install-recommends 'docker-ce=5:29.4.3-1~debian.13~trixie' 'docker-ce-cli=5:29.4.3-1~debian.13~trixie' 'containerd.io=2.2.6*'
stage=isolated-boot
# policy-rc.d prevents install-time starts, not package-time enablement.
# Keep the synthetic root's network untouched until the pre-Docker proof.
systemctl --root="$D" disable docker.service docker.socket containerd.service
: >"$D/etc/machine-id"; rm "$D/usr/sbin/policy-rc.d"
truncate -s 64M "$T/scratch.ext4"; mkfs.ext4 -F "$T/scratch.ext4"
L=$(losetup --find --show "$T/scratch.ext4")
[[ "$L" =~ ^/dev/loop[0-9]+$ && -b "$L" ]]
# Host's /run/docker.sock, repo, tokens and home are NEVER bind-mounted.
# Permit only this owned loop dev, not loop-control/host disks; preserve default capability restrictions.
systemd-nspawn --quiet --settings=no --boot --directory="$D" --machine="$N" --private-network --resolv-conf=off --link-journal=no --bind="$L" --property="DeviceAllow=$L rw" & launcher=$!
ready=0
for ((i=0;i<60;i++));do
 if P=$(machinectl show "$N" -p Leader --value 2>/dev/null) && [[ "$P" =~ ^[1-9][0-9]*$ ]] && [[ -S "$D/run/systemd/private" || -S /proc/"$P"/root/run/systemd/private ]];then ready=1; break;fi
 kill -0 "$launcher" || exit 1; sleep 1
done
[[ $ready == 1 ]]
for ns in pid mnt net cgroup;do
 outer_ns=$(readlink "/proc/1/ns/$ns")
 inner_ns=$(readlink "/proc/$P/ns/$ns")
 [[ "$outer_ns" =~ ^${ns}:\[[0-9]+\]$ && "$inner_ns" =~ ^${ns}:\[[0-9]+\]$ && "$outer_ns" != "$inner_ns" ]]
done
# machinectl shell does not transport command status. systemd-run --wait does.
inner(){ systemd-run --quiet --machine="$N" --wait --pipe --collect --service-type=exec -- "$@"; }
stage=private-boundary
inner /bin/sh -ec 'test "$(cat /proc/1/comm)" = systemd; test "$(stat -fc %T /sys/fs/cgroup)" = cgroup2fs; r4=$(ip -4 route show default); r6=$(ip -6 route show default); test -z "$r4"; test -z "$r6"; set -- /sys/class/net/*; test "$#" -eq 1; test "$1" = /sys/class/net/lo; test ! -e /dev/loop-control'
stage=loop
inner /bin/sh -ec 'mkdir -p /mnt/dc-proof; mount -o nodev,nosuid "$1" /mnt/dc-proof; test "$(findmnt -n -o FSTYPE --target /mnt/dc-proof)" = ext4; printf test >/mnt/dc-proof/probe; sync; umount /mnt/dc-proof' sh "$L"
stage=inner-docker-start
inner systemctl start docker.service
stage=inner-docker-api
inner /bin/sh -ec 'test "$(docker version --format "{{.Server.Version}}/{{.Server.APIVersion}}")" = 29.4.3/1.54; total=$(dpkg-query -W -f="\${Version}" containerd.io); case "$total" in 2.2.6|2.2.6-*) ;; *) exit 1;; esac; test -S /run/docker.sock'
# SO_PEERCRED on a systemd-activated listener may legitimately identify inner PID 1.
stage=inner-docker-peer
inner python3 -c 'import socket,struct; s=socket.socket(socket.AF_UNIX);s.connect("/run/docker.sock");p,u,g=struct.unpack("3i",s.getsockopt(socket.SOL_SOCKET,socket.SO_PEERCRED,12));assert u==0 and (p==1 or open(f"/proc/{p}/comm").read().strip()=="dockerd");s.close()'
if [[ -S /run/docker.sock ]];then [[ $(stat -Lc '%d:%i' /run/docker.sock) != $(stat -Lc '%d:%i' "/proc/$P/root/run/docker.sock") ]];fi
stage=inner-container
inner /bin/bash -euc 'set -o pipefail; mkdir -p /tmp/img/bin; cp "$(command -v busybox)" /tmp/img/bin/busybox; tar -C /tmp/img -cf - . | docker image import - dcqa:probe >/dev/null; docker run --pull=never --rm --network none --read-only --cap-drop=ALL dcqa:probe /bin/busybox sh -ec "test -d /proc/self/ns; test ! -e /run/docker.sock; r4=\$(/bin/busybox ip -4 route show default); r6=\$(/bin/busybox ip -6 route show default); test -z \"\$r4\"; test -z \"\$r6\"; set -- /sys/class/net/*; test \"\$#\" -eq 1; test \"\$1\" = /sys/class/net/lo"; docker network create --internal dcqa-internal >/dev/null; docker run --pull=never --rm --network dcqa-internal --read-only --cap-drop=ALL dcqa:probe /bin/busybox true; docker network rm dcqa-internal >/dev/null'
stage=shutdown
machinectl poweroff "$N"; wait "$launcher"; launcher=""
losetup -d "$L"; L=""
printf 'NATIVE_BOUNDARY_PASS only; A-to-B NOT_RUN; rollback NOT_RUN\n' >&3

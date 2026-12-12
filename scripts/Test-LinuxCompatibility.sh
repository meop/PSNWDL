#!/usr/bin/env bash
set -euo pipefail

binary=$(realpath "${1:-bin/PSNWDL}")
test -x "$binary"
engine=${CONTAINER_ENGINE:-docker}
command -v "$engine" >/dev/null

required_glibc=$(readelf --version-info "$binary" | sed -nE 's/.*Name: GLIBC_([0-9.]+).*/\1/p' | sort -Vu | tail -n 1)
if [[ -n "$required_glibc" ]] && [[ $(printf '%s\n' "$required_glibc" 2.39 | sort -V | tail -n 1) != 2.39 ]]; then
  printf 'The binary requires glibc %s; the supported baseline is 2.39.\n' "$required_glibc" >&2
  exit 1
fi
printf 'Highest directly required glibc version: %s\n' "${required_glibc:-none}"

for distro in debian rocky; do
  case "$distro" in
    debian) image=docker.io/library/debian:13-slim ;;
    rocky) image=docker.io/rockylinux/rockylinux:10 ;;
  esac
  "$engine" run --rm --interactive --volume "$binary:/audit/PSNWDL:ro" "$image" /bin/bash -s -- "$distro" <<'CONTAINER'
set -euo pipefail
case "$1" in
  debian)
    apt-get update
    DEBIAN_FRONTEND=noninteractive apt-get install --yes --no-install-recommends libgtk-4-1 libwebkitgtk-6.0-4
    dpkg-query -W libc6 libgtk-4-1 libwebkitgtk-6.0-4
    ;;
  rocky)
    dnf install --assumeyes epel-release dnf-plugins-core
    dnf config-manager --set-enabled crb
    dnf install --assumeyes gtk4 webkitgtk6.0
    rpm -q glibc gtk4 webkitgtk6.0
    ;;
esac
cat /etc/os-release
ldd -r /audit/PSNWDL 2>&1 | tee /tmp/psnwdl-linked-libraries.txt
if grep -E 'not found|undefined symbol' /tmp/psnwdl-linked-libraries.txt; then
  exit 1
fi
CONTAINER
done

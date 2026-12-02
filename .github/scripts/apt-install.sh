#!/usr/bin/env bash
# Installs packages on a GitHub runner without hanging. apt on the hosted
# runners sometimes stalls (a mirror that stops answering mid-download, or
# man-db's trigger rebuilding every man page), and Acquire timeouts alone
# don't catch it. Each try gets a hard time limit; a stalled one is killed
# and run again.
set -u
echo 'set man-db/auto-update false' | sudo debconf-communicate >/dev/null 2>&1 || true
sudo rm -f /var/lib/man-db/auto-update
opts=(-o Acquire::Retries=3 -o Acquire::http::Timeout=30 -o Acquire::https::Timeout=30 -o DPkg::Lock::Timeout=60)
for try in 1 2 3; do
  if sudo timeout 180 apt-get "${opts[@]}" update &&
     sudo DEBIAN_FRONTEND=noninteractive timeout 300 apt-get "${opts[@]}" install -y --no-install-recommends "$@"; then
    exit 0
  fi
  echo "apt try $try failed or stalled; retrying" >&2
  sudo pkill -9 -x apt-get 2>/dev/null || true
  sudo dpkg --configure -a || true
  sleep $((try * 10))
done
exit 1

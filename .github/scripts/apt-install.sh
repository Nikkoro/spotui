#!/usr/bin/env bash
# Installs packages on a GitHub runner without hanging. apt on the hosted
# runners sometimes stalls or crawls (a mirror that stops answering or
# sends 50 KB/s, man-db's trigger rebuilding every man page), and Acquire
# timeouts alone don't catch it. So:
# - the .deb files are kept in $APT_CACHE (the workflow caches that folder),
#   and a run that finds them installs without downloading or even
#   updating the package lists;
# - each try has a hard time limit; a stalled one is killed and run again.
set -u
cache="${APT_CACHE:-$HOME/apt-cache}"
mkdir -p "$cache/partial"
echo 'set man-db/auto-update false' | sudo debconf-communicate >/dev/null 2>&1 || true
sudo rm -f /var/lib/man-db/auto-update
opts=(-o Acquire::Retries=3 -o Acquire::http::Timeout=30 -o Acquire::https::Timeout=30
      -o DPkg::Lock::Timeout=60 -o Dir::Cache::Archives="$cache" -o APT::Keep-Downloaded-Packages=true)
install() {
  sudo DEBIAN_FRONTEND=noninteractive timeout 300 apt-get "${opts[@]}" install -y --no-install-recommends "$@"
}
done_ok() {
  sudo chown -R "$(id -u):$(id -g)" "$cache"
  exit 0
}
# With the debs cached, the runner image's own package lists usually still
# match them: no update, nothing to download.
if compgen -G "$cache/*.deb" >/dev/null && install "$@"; then
  done_ok
fi
for try in 1 2 3; do
  if sudo timeout 180 apt-get "${opts[@]}" update && install "$@"; then
    done_ok
  fi
  echo "apt try $try failed or stalled; retrying" >&2
  sudo pkill -9 -x apt-get 2>/dev/null || true
  sudo dpkg --configure -a || true
  sleep $((try * 10))
done
exit 1

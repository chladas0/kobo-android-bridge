#!/bin/sh
# Saves the Android data volume (Google and app sign-ins, the app's settings) and keeps the newest KEEP copies.
# Android is paused while the copy runs, so its databases stay consistent; run it when nobody reads.
set -eu
cd "$(dirname "$0")"
dir=${BACKUP_DIR:-/var/backups/kobo-android-bridge}
keep=${KEEP:-4}

container=$(docker compose ps -q android)
if [ -z "$container" ]; then
    echo "the android container is not running" >&2
    exit 1
fi
volume=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Name}}{{end}}{{end}}' "$container")
file="android-data-$(date +%Y%m%d-%H%M%S).tar.gz"
mkdir -p "$dir"

docker compose pause android >/dev/null 2>&1
trap 'docker compose unpause android >/dev/null 2>&1' EXIT
docker run --rm -v "$volume":/data:ro -v "$dir":/backup:z alpine tar -czf "/backup/$file" -C /data .
docker compose unpause android >/dev/null 2>&1
trap - EXIT

# The names carry the time, so sorting them by name puts the newest first.
find "$dir" -maxdepth 1 -name 'android-data-*.tar.gz' | sort -r | tail -n +"$((keep + 1))" | while read -r old; do
    /bin/rm -f -- "$old"
done
echo "saved $dir/$file"

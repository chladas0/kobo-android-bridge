#!/bin/sh
# Replaces the Android data volume with an archive from backup.sh. Usage: ./restore.sh <archive.tar.gz>
set -eu
cd "$(dirname "$0")"
if [ $# -ne 1 ] || [ ! -f "$1" ]; then
    echo "usage: $0 <android-data-*.tar.gz>" >&2
    exit 1
fi
archive=$(realpath "$1")

printf 'This replaces all Android data with %s. Type yes to go on: ' "$(basename "$archive")"
read -r answer
[ "$answer" = yes ] || exit 1

container=$(docker compose ps -aq android)
volume=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Name}}{{end}}{{end}}' "$container")
docker compose stop android
docker run --rm -v "$volume":/data -v "$(dirname "$archive")":/backup:ro,z alpine \
    sh -c 'find /data -mindepth 1 -delete && tar -xzf "/backup/$1" -C /data' sh "$(basename "$archive")"
docker compose start android
echo "restored; Android is booting"

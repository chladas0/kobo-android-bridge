#!/bin/sh
# Builds dist/kobo: copy its contents onto the root of the Kobo's USB drive, eject, and the Kobo installs it.
set -eu

if [ $# -lt 2 ]; then
    echo "usage: $0 <bridge-url> <kobo-token> [menu-label]" >&2
    echo "example: $0 https://bridge.example.com \"\$KOBO_TOKEN\" Library" >&2
    exit 1
fi
url=$1 token=$2 label=${3:-Library}
case $label in *:*) echo "menu label cannot contain ':'" >&2; exit 1 ;; esac

here=$(cd "$(dirname "$0")" && pwd)
out=${OUT:-$(cd "$here/.." && pwd)/dist/kobo}
nickelmenu=${NICKELMENU_VERSION:-v0.6.0}
koreader=${KOREADER_VERSION:-$(curl -fsSL https://api.github.com/repos/koreader/koreader/releases/latest | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p')}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
rm -rf "$out"
mkdir -p "$out/.adds/nm" "$out/.kobo"

echo "KOReader $koreader, NickelMenu $nickelmenu"
curl -fsSL -o "$tmp/koreader.zip" "https://github.com/koreader/koreader/releases/download/$koreader/koreader-kobo-$koreader.zip"
unzip -q "$tmp/koreader.zip" -d "$out/.adds"
curl -fsSL -o "$out/.kobo/KoboRoot.tgz" "https://github.com/pgaskin/NickelMenu/releases/download/$nickelmenu/KoboRoot.tgz"

plugin="$out/.adds/koreader/plugins/androidbridge.koplugin"
mkdir -p "$plugin"
cp "$here/androidbridge.koplugin/_meta.lua" "$here/androidbridge.koplugin/main.lua" "$plugin/"
lua_str() { printf '"%s"' "$(printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g')"; }
printf 'return {\n    url = %s,\n    token = %s,\n    label = %s,\n}\n' \
    "$(lua_str "${url%/}")" "$(lua_str "$token")" "$(lua_str "$label")" > "$plugin/config.lua"

printf 'menu_item:main:%s:cmd_spawn:quiet:KAB_AUTOSTART=1 exec /mnt/onboard/.adds/koreader/koreader.sh\n' "$label" > "$out/.adds/nm/androidbridge"

echo "Done: copy everything inside $out (including the hidden .adds and .kobo folders) onto the Kobo, then eject it."

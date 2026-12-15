#!/bin/bash
# Toolshed: keeps one pack's command lines on this Mac, at the versions
# the shed admits. Runs as root, each day. Rendered by `toolshed intune`;
# a change made here is replaced on its next apply.
set -u
PACK='__PACK__'
SERVED='__SERVED__'
BIN='__BIN__'
TOOLS=(__TOOLS__)   # name=version
STATE=${TOOLSHED_STATE:-/usr/local/share/toolshed/packs}
mkdir -p "$STATE/$PACK" "$BIN"
case "$(uname -m)" in arm64) ARCH=arm64 ;; *) ARCH=amd64 ;; esac
status=0
want=" "
for t in ${TOOLS[@]+"${TOOLS[@]}"}; do
  name=${t%%=*} version=${t#*=}
  want="$want$name "
  if [ -x "$BIN/$name" ] && [ "$(cat "$STATE/$PACK/$name" 2>/dev/null)" = "$version" ]; then
    echo "toolshed: $PACK: $name $version current"
    continue
  fi
  file="$name-darwin-$ARCH"
  tmp=$(mktemp -d)
  if curl -fsSL --retry 3 -o "$tmp/$file" "$SERVED/$name/$version/$file" &&
     curl -fsSL --retry 3 -o "$tmp/SHA256SUMS" "$SERVED/$name/$version/SHA256SUMS" &&
     (cd "$tmp" && grep " \*\?$file\$" SHA256SUMS | shasum -a 256 -c - >/dev/null); then
    install -m 0755 "$tmp/$file" "$BIN/$name" && echo "$version" > "$STATE/$PACK/$name"
    echo "toolshed: $PACK: $name $version installed"
  else
    echo "toolshed: $PACK: $name $version failed: not served or checksum differs"
    status=1
  fi
  rm -rf "$tmp"
done
# A tool this pack put here and no longer lists goes, unless another
# pack still keeps it.
for f in "$STATE/$PACK"/*; do
  [ -f "$f" ] || continue
  name=$(basename "$f")
  case "$want" in *" $name "*) continue ;; esac
  rm -f "$f"
  if ! ls "$STATE"/*/"$name" >/dev/null 2>&1; then
    rm -f "$BIN/$name"
    echo "toolshed: $PACK: $name removed"
  fi
done
exit $status

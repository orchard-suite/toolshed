#!/bin/bash
# Toolshed: keeps one pack's command lines on this Mac, at the versions
# the shed admits. Runs as root, each day. Rendered by `toolshed intune`;
# a change made here is replaced on its next apply.
set -u
PACK='__PACK__'
SERVED='__SERVED__'
BIN='__BIN__'
TOOLS=(__TOOLS__)   # name=version
SERVICES=(__SERVICES__)   # name=its settings, base64
STATE=${TOOLSHED_STATE:-/usr/local/share/toolshed/packs}
SETTINGS=${TOOLSHED_SETTINGS:-/Library/Application Support}
# A tool's mark holds its version, and " service" once it runs for every
# person: it reads $SETTINGS/<name>/<name>.yaml, and starts and stops
# with `<name> install --all-users` and `<name> uninstall --all-users`.
# Install runs on every run, not only after a change: it leaves a run of
# the current build alone, starts the service for anyone it stopped for,
# and prints for each person whether it runs. Its words are this script's
# output, so a machine that is silent says why in device management.
service_of() {
  for s in ${SERVICES[@]+"${SERVICES[@]}"}; do
    if [ "${s%%=*}" = "$1" ]; then echo "${s#*=}"; return 0; fi
  done
  return 1
}
mkdir -p "$STATE/$PACK" "$BIN"
case "$(uname -m)" in arm64) ARCH=arm64 ;; *) ARCH=amd64 ;; esac
status=0
want=" "
for t in ${TOOLS[@]+"${TOOLS[@]}"}; do
  name=${t%%=*} version=${t#*=}
  want="$want$name "
  have=$(cat "$STATE/$PACK/$name" 2>/dev/null)
  if [ -x "$BIN/$name" ] && [ "${have% service}" = "$version" ]; then
    echo "toolshed: $PACK: $name $version current"
  else
    file="$name-darwin-$ARCH"
    tmp=$(mktemp -d)
    if curl -fsSL --retry 3 -o "$tmp/$file" "$SERVED/$name/$version/$file" &&
       curl -fsSL --retry 3 -o "$tmp/SHA256SUMS" "$SERVED/$name/$version/SHA256SUMS" &&
       (cd "$tmp" && grep " \*\?$file\$" SHA256SUMS | shasum -a 256 -c - >/dev/null) &&
       install -m 0755 "$tmp/$file" "$BIN/$name"; then
      echo "toolshed: $PACK: $name $version installed"
    else
      echo "toolshed: $PACK: $name $version failed: not served or checksum differs"
      status=1
      rm -rf "$tmp"
      continue
    fi
    rm -rf "$tmp"
  fi
  svc=""
  conf="$SETTINGS/$name/$name.yaml"
  if settings=$(service_of "$name"); then
    svc=" service"
    body=$(printf %s "$settings" | base64 -D)
    if [ "$(cat "$conf" 2>/dev/null)" != "$body" ]; then
      mkdir -p "$SETTINGS/$name" && printf '%s\n' "$body" > "$conf" && chmod 644 "$conf"
    fi
    if said=$("$BIN/$name" install --all-users 2>&1); then
      echo "toolshed: $PACK: $name runs for every person"
    else
      echo "toolshed: $PACK: $name failed to start for every person"
      status=1
    fi
    [ -z "$said" ] || printf '%s\n' "$said" | sed "s/^/toolshed: $PACK: $name: /"
  else
    case "$have" in *" service")
      "$BIN/$name" uninstall --all-users >/dev/null 2>&1
      rm -f "$conf"
      echo "toolshed: $PACK: $name no longer runs for every person" ;;
    esac
  fi
  echo "$version$svc" > "$STATE/$PACK/$name"
done
#KEEP
# A tool this pack put here and no longer lists goes, unless another
# pack still keeps it.
for f in "$STATE/$PACK"/*; do
  [ -f "$f" ] || continue
  name=$(basename "$f")
  case "$want" in *" $name "*) continue ;; esac
  have=$(cat "$f")
  rm -f "$f"
  if ! ls "$STATE"/*/"$name" >/dev/null 2>&1; then
    case "$have" in *" service")
      "$BIN/$name" uninstall --all-users >/dev/null 2>&1
      rm -f "$SETTINGS/$name/$name.yaml" ;;
    esac
    rm -f "$BIN/$name"
    echo "toolshed: $PACK: $name removed"
  fi
done
exit $status

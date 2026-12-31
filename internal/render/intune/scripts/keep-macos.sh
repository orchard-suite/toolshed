# What lets the keeper keep this Mac's tools. It runs as each person and
# asks Toolshed itself; this script gives it a folder on the PATH, and
# Claude Code the settings it starts with.
KEEPER='__KEEPER__'
ALONE='__ALONE__'
HELPER='__HELPER__'
POLICY='__POLICY__'       # Claude Code's managed settings, base64
STARTER='__STARTER__'     # the one that names the helper, base64
MANAGED=${TOOLSHED_MANAGED:-/Library/Application Support/ClaudeCode/managed-settings.d}
KEPTBIN=${TOOLSHED_KEPTBIN:-/usr/local/toolshed/bin}
PATHS=${TOOLSHED_PATHS:-/etc/paths.d}
person=${TOOLSHED_PERSON:-$(stat -f %Su /dev/console 2>/dev/null)}

# settle writes a file whole, only when it differs.
settle() {
  if [ "$(cat "$2" 2>/dev/null)" = "$1" ]; then return 0; fi
  mkdir -p "$(dirname "$2")" && printf '%s\n' "$1" > "$2.new" && chmod 644 "$2.new" && mv -f "$2.new" "$2" &&
    echo "toolshed: wrote $2"
}

case "$person" in ''|root|loginwindow|_mbsetupuser) person='' ;; esac
if [ -n "$person" ]; then
  mkdir -p "$KEPTBIN" && chown "$person" "$KEPTBIN" && settle "$KEPTBIN" "$PATHS/toolshed" || status=1
fi

# The helper is a copy of the keeper, moved into place whole: Claude Code
# does not start while the settings name a helper that is not there.
if ! cmp -s "$BIN/$KEEPER" "$HELPER"; then
  if cp "$BIN/$KEEPER" "$HELPER.new" && chmod 755 "$HELPER.new" && mv -f "$HELPER.new" "$HELPER"; then
    echo "toolshed: $HELPER placed"
  else
    status=1
  fi
fi
settle "$(printf %s "$POLICY" | base64 -D)" "$MANAGED/toolshed.json" || status=1
# Beside the packs, their profile wins over these files, so naming the
# helper here would tell whoever reads them that it is in use.
start='{}'
if said=$("$HELPER" 2>/dev/null) && [ -n "$said" ]; then
  if [ "$ALONE" = yes ]; then start=$(printf %s "$STARTER" | base64 -D); fi
else
  echo "toolshed: $HELPER does not answer, so Claude Code starts without it"
  status=1
fi
settle "$start" "$MANAGED/toolshed-start.json" || status=1

# Once the keeper has kept this person's tools, this script takes over
# what the packs installed, and below it removes what it does not list.
home=${TOOLSHED_HOME:-$(dscl . -read "/Users/$person" NFSHomeDirectory 2>/dev/null | sed 's/^[^ ]* //')}
if [ "$ALONE" = yes ] && [ -n "$person" ] && [ -s "$home/Library/Application Support/tender/toolshed/kept.json" ]; then
  for f in "$STATE"/*/*; do
    [ -f "$f" ] || continue
    case "$want" in *" $(basename "$f") "*) continue ;; esac
    [ "$(basename "$(dirname "$f")")" = "$PACK" ] || mv -f "$f" "$STATE/$PACK/"
  done
fi

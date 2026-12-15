#!/bin/bash
# Toolshed: keeps one pack's Claude Code plugins and skills for the person
# signed in to this Mac. Runs as that person, each day. Rendered by
# `toolshed intune`; a change made here is replaced on its next apply.
set -u
PACK='__PACK__'
SERVED='__SERVED__'
PLUGINS=(__PLUGINS__)   # name@marketplace
SKILLS=(__SKILLS__)     # name=version
export PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:$PATH"
status=0

if [ ${#PLUGINS[@]} -gt 0 ]; then
  if ! command -v claude >/dev/null 2>&1; then
    echo "toolshed: $PACK: plugins wait: Claude Code is not installed"
  else
    installed="$HOME/.claude/plugins/installed_plugins.json"
    for p in ${PLUGINS[@]+"${PLUGINS[@]}"}; do
      if [ -f "$installed" ] && grep -q "\"$p\"" "$installed"; then
        echo "toolshed: $PACK: plugin $p current"
        continue
      fi
      claude plugin marketplace update "${p#*@}" >/dev/null 2>&1
      if claude plugin install "$p" >/dev/null 2>&1; then
        echo "toolshed: $PACK: plugin $p installed"
      else
        echo "toolshed: $PACK: plugin $p failed"
        status=1
      fi
    done
  fi
fi

skills="$HOME/.claude/skills"
want=" "
for s in ${SKILLS[@]+"${SKILLS[@]}"}; do
  name=${s%%=*} version=${s#*=}
  want="$want$name "
  dir="$skills/$name" mark="$skills/$name/.toolshed"
  if [ -f "$dir/SKILL.md" ] && [ "$(cat "$mark" 2>/dev/null)" = "pack=$PACK version=$version" ]; then
    echo "toolshed: $PACK: skill $name $version current"
    continue
  fi
  tmp=$(mktemp -d)
  if curl -fsSL --retry 3 -o "$tmp/$name.zip" "$SERVED/$name/$version/$name.zip" &&
     curl -fsSL --retry 3 -o "$tmp/SHA256SUMS" "$SERVED/$name/$version/SHA256SUMS" &&
     (cd "$tmp" && grep " \*\?$name.zip\$" SHA256SUMS | shasum -a 256 -c - >/dev/null) &&
     mkdir -p "$tmp/x" && unzip -q "$tmp/$name.zip" -d "$tmp/x" && [ -f "$tmp/x/SKILL.md" ]; then
    if [ -d "$dir" ] && [ ! -f "$mark" ]; then
      mkdir -p "$HOME/.claude/skills-replaced"
      mv "$dir" "$HOME/.claude/skills-replaced/$name-$(date +%Y%m%d%H%M%S)"
    fi
    rm -rf "$dir" && mkdir -p "$skills" && mv "$tmp/x" "$dir"
    echo "pack=$PACK version=$version" > "$mark"
    echo "toolshed: $PACK: skill $name $version installed"
  else
    echo "toolshed: $PACK: skill $name $version failed: not served or checksum differs"
    status=1
  fi
  rm -rf "$tmp"
done
# A skill this pack placed and no longer lists goes.
for mark in "$skills"/*/.toolshed; do
  [ -f "$mark" ] || continue
  dir=$(dirname "$mark") name=$(basename "$(dirname "$mark")")
  case "$want" in *" $name "*) continue ;; esac
  if grep -q "^pack=$PACK " "$mark"; then
    rm -rf "$dir"
    echo "toolshed: $PACK: skill $name removed"
  fi
done
exit $status

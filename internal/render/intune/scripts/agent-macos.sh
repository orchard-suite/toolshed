#!/bin/bash
# Toolshed: keeps one pack's Claude Code plugins and skills for the person
# signed in to this Mac. Runs as that person, each day. Rendered by
# `toolshed intune`; a change made here is replaced on its next apply.
set -u
PACK='__PACK__'
SERVED='__SERVED__'
PLUGINS=(__PLUGINS__)   # name@marketplace
SKILLS=(__SKILLS__)     # name=version
MARKETS=(__MARKETS__)   # name=what claude plugin marketplace add takes
export PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:$PATH"
status=0

# oneline squeezes Claude Code's answer onto one short line.
oneline() { tr -s '\r\n\t' '   ' | sed 's/^ *//; s/ *$//' | cut -c1-400; }

# address is where a marketplace is added from.
address() {
  for m in ${MARKETS[@]+"${MARKETS[@]}"}; do
    if [ "${m%%=*}" = "$1" ]; then echo "${m#*=}"; return; fi
  done
}

# attempt installs one plugin, adding its marketplace when the person
# does not have it. On failure it prints Claude Code's answer and returns
# 2 when the marketplace could not be read or lacks the plugin, else 1.
attempt() {
  local mkt=${1#*@} out addr
  if ! out=$(claude plugin marketplace update "$mkt" 2>&1); then
    addr=$(address "$mkt")
    if [ -z "$addr" ] || ! out=$(claude plugin marketplace add "$addr" 2>&1); then
      echo "$out" | oneline
      return 2
    fi
  fi
  if ! out=$(claude plugin install "$1" 2>&1); then
    echo "$out" | oneline
    # A marketplace cached before its plugins moved can lack the plugin.
    case "$out" in *"not found in marketplace"*) return 2 ;; esac
    return 1
  fi
}

if [ ${#PLUGINS[@]} -gt 0 ]; then
  if ! command -v claude >/dev/null 2>&1; then
    # Without Claude Code the plugins cannot be installed, and the Mac
    # does not hold the pack.
    echo "toolshed: $PACK: Claude Code is not installed; plugins wait for it: ${PLUGINS[*]}"
    status=1
  else
    installed="$HOME/.claude/plugins/installed_plugins.json"
    updated=0
    for p in ${PLUGINS[@]+"${PLUGINS[@]}"}; do
      if [ -f "$installed" ] && grep -q "\"$p\"" "$installed"; then
        echo "toolshed: $PACK: plugin $p current"
        continue
      fi
      why=$(attempt "$p")
      rc=$?
      # An old Claude Code cannot read the marketplace, or reads a stale
      # copy without the plugin: update it once.
      if [ $rc -eq 2 ] && [ $updated -eq 0 ]; then
        updated=1
        if out=$(claude update 2>&1); then
          echo "toolshed: $PACK: Claude Code updated"
        else
          echo "toolshed: $PACK: Claude Code update failed: $(echo "$out" | oneline)"
        fi
        why=$(attempt "$p")
        rc=$?
      fi
      if [ $rc -eq 0 ]; then
        echo "toolshed: $PACK: plugin $p installed"
      else
        echo "toolshed: $PACK: plugin $p failed: $why"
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

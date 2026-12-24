#!/usr/bin/env bash
# Check that every agent skill is valid, listed in AGENTS.md and linked for Claude Code.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

failed=0
fail() {
  echo "agents-check: $*" >&2
  failed=1
}

[ -f AGENTS.md ] || fail "AGENTS.md is missing"

count=0
for dir in .agents/skills/*/; do
  [ -d "$dir" ] || continue
  count=$((count + 1))
  name=$(basename "$dir")
  file=".agents/skills/$name/SKILL.md"
  link=".claude/skills/$name"

  if [ ! -f "$file" ]; then
    fail "$file is missing"
    continue
  fi
  # Read only the YAML block that starts on the first line.
  header=$(awk 'NR == 1 { if ($0 != "---") exit; next } $0 == "---" { exit } { print }' "$file")
  grep -qxF "name: $name" <<<"$header" || fail "$file: name must be '$name'"
  grep -qE '^description: .+' <<<"$header" || fail "$file: description is missing"
  grep -qF "($file)" AGENTS.md || fail "$file is not listed in AGENTS.md"
  if [ ! -L "$link" ] || [ "$(readlink "$link")" != "../../.agents/skills/$name" ]; then
    fail "$link must be a link to ../../.agents/skills/$name"
  fi
done
[ "$count" -gt 0 ] || fail "no skills found in .agents/skills"

# Catch links left behind after a skill is renamed or removed, and real copies.
for link in .claude/skills/*; do
  [ -e "$link" ] || [ -L "$link" ] || continue
  [ -d ".agents/skills/$(basename "$link")" ] || fail "$link has no skill in .agents/skills"
done

[ "$failed" -eq 0 ] || exit 1
echo "agents-check: $count skills OK"

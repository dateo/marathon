#!/usr/bin/env bash
# Expose read-only shared skill directories in this agent's private Claude home.
# Never overwrite personal skills, and never delete personal directories/symlinks.
set -euo pipefail
source_dir=/opt/claude-shared-skills
personal_dir="${HOME:?HOME not set}/.claude/skills"
mkdir -p "$personal_dir"
shopt -s nullglob
# Remove only stale links previously managed by this script.
for installed in "$personal_dir"/*; do
  [[ -L "$installed" ]] || continue
  target="$(readlink -- "$installed")"
  case "$target" in
    "$source_dir"/*)
      if [[ ! -d "$target" || ! -f "$target/SKILL.md" ]]; then
        rm -- "$installed"
      fi
      ;;
  esac
done
count=0
for skill in "$source_dir"/*; do
  [[ -d "$skill" && -f "$skill/SKILL.md" ]] || continue
  name="${skill##*/}"
  # Constrain skill directory names; don't follow odd filenames.
  [[ "$name" =~ ^[a-z][a-z0-9-]*$ ]] || {
    printf '[skills] Skipped invalid directory name: %s\n' "$name" >&2
    continue
  }
  if [[ -e "$personal_dir/$name" || -L "$personal_dir/$name" ]]; then
    # Agent-local skills take precedence; don't replace them.
    continue
  fi
  ln -s -- "$skill" "$personal_dir/$name"
  count=$((count+1))
done
printf '[skills] Linked %s shared skill(s) into %s (agent-local skills preserved).\n' "$count" "$personal_dir"

#!/usr/bin/env bash
set -euo pipefail
port=${1:-7797}
repo=$(cd "$(dirname "$0")/../.." && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/appraisal-e2e.XXXXXX")
edit=${E2E_EDIT_DIR:-${TMPDIR:-/tmp}/appraisal-e2e-edit-$$}
case $edit in
  "${TMPDIR:-/tmp}"/appraisal-e2e-edit-*/*|*/..|*/../*|*/.|*/./*) echo "refusing E2E_EDIT_DIR=$edit: must be a direct child of ${TMPDIR:-/tmp} named appraisal-e2e-edit-*" >&2; rm -rf -- "$tmp"; exit 1 ;;
  "${TMPDIR:-/tmp}"/appraisal-e2e-edit-*) ;;
  *) echo "refusing E2E_EDIT_DIR=$edit: must be a direct child of ${TMPDIR:-/tmp} named appraisal-e2e-edit-*" >&2; rm -rf -- "$tmp"; exit 1 ;;
esac
cleanup() { [[ -n ${server:-} ]] && kill "$server" 2>/dev/null || true; rm -rf -- "$tmp" "$edit"; }
trap cleanup EXIT INT TERM

go build -o "$tmp/appraisal" "$repo/cmd/appraisal"
cp -r "$repo/testdata/e2e/home" "$tmp/home"
home=$tmp/home
cwd=$home/projects/example-app
project=$(printf '%s' "$cwd" | sed 's/[^A-Za-z0-9]/-/g')
mkdir -p "$home/.claude/projects/$project"
plugin=$home/.claude/plugins/cache/fixture-market/fixture-plugin/1.0.0
printf '{"version":2,"plugins":{"fixture-plugin@fixture-market":[{"scope":"user","installPath":"%s","version":"1.0.0"}]}}\n' "$plugin" > "$home/.claude/plugins/installed_plugins.json"
sed "s|__CWD__|$cwd|" "$repo/testdata/e2e/session.jsonl" > "$home/.claude/projects/$project/e2e1.jsonl"
memory=$home/.claude/projects/$project/memory
mkdir -p "$memory"
printf -- '---\nname: Deploy notes\ndescription: Invented fixture fact\n---\nDeploys go through the release branch.\n' > "$memory/deploy-notes.md"
printf -- '---\nname: Testing style\n---\nPrefer table tests.\n' > "$memory/testing-style.md"
printf -- '# Memory\n- [Deploy notes](deploy-notes.md) — invented\nHand-written prose stays.\n- [Testing style](testing-style.md)\n' > "$memory/MEMORY.md"

skills=$home/.codex/skills
g() { git -C "$skills" -c user.name=fixture -c user.email=fixture@example.invalid "$@"; }
GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 g init -q -b all
mkdir -p "$skills/branch-only"
printf -- '---\ndescription: Only on the all branch\n---\n# Branch only\n' > "$skills/branch-only/SKILL.md"
GIT_CONFIG_GLOBAL=/dev/null g add branch-only
GIT_CONFIG_GLOBAL=/dev/null g commit -qm all
GIT_CONFIG_GLOBAL=/dev/null g checkout -q -b blank
GIT_CONFIG_GLOBAL=/dev/null g rm -rq branch-only
GIT_CONFIG_GLOBAL=/dev/null g commit -qm blank

rm -rf -- "$edit"
mkdir -p "$edit"
printf -- '---\nname: release-notes\ndescription: Edited in the source folder\n---\n# Release notes\nEdited at the source.\n' > "$edit/SKILL.md"

export HOME=$home XDG_CONFIG_HOME=$home/.config XDG_DATA_HOME=$home/.local/share GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
unset CLAUDE_CONFIG_DIR CODEX_HOME HERMES_HOME APPRAISAL_VAULT HOARD_VAULT_ROOT TYPESAFE_API_KEY
data=$tmp/data
"$tmp/appraisal" sweep --no-judge --data "$data"
"$tmp/appraisal" catalog scan --data "$data"
"$tmp/appraisal" catalog import --data "$data" "$repo/testdata/e2e/teammate.json"
"$tmp/appraisal" serve --data "$data" --locations "$repo/testdata/e2e/locations.json" --addr "127.0.0.1:$port" &
server=$!
wait "$server"

#!/usr/bin/env bash
set -euo pipefail

suite_dir="$(cd "$(dirname "$0")" && pwd)"
repo_dir="$(cd "$suite_dir/../.." && pwd)"
cd "$repo_dir"

if [[ ! -d web/node_modules || ! -d "$suite_dir/node_modules/playwright" ]]; then
  echo "Install dependencies with npm ci --prefix web and npm ci --prefix qa/render." >&2
  exit 2
fi
if [[ "${1:-}" == "--list" || "${1:-}" == "--help" ]]; then
  exec node "$suite_dir/run.mjs" "$@"
fi

mkdir -p "$suite_dir/.cache"
npm --prefix web run build
go test ./qa/render/fixtures -count=1 -run '^TestRenderFixtures$' -args -output "$suite_dir/.cache/fixtures.json"
exec node "$suite_dir/run.mjs" "$@"

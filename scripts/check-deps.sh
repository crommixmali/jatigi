#!/usr/bin/env bash
# Fails if the core module imports anything outside the Go standard library.
# Rule D3.1: the core never imports go.laravel.com (or any other third-party code).
set -euo pipefail

module="$(go list -m)"
bad="$(go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./... \
  | grep -v "^${module}\(/\|$\)" || true)"

if [[ -n "${bad}" ]]; then
  echo "core module must depend on the standard library only; found:" >&2
  echo "${bad}" >&2
  exit 1
fi
echo "ok: core depends on the standard library only"

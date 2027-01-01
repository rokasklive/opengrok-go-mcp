#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Prints the licenses of Go and of every module in the released programs. Their
# licenses require these texts to go along with a program.

set -euo pipefail

echo "opengrok-go-mcp contains the following software."
print() {
	printf '\n%s\n%s\n\n' "================================================================================" "$1"
	shift
	cat "$@"
}
print "Go $(go env GOVERSION)" "$(go env GOROOT)/LICENSE"
for os in linux darwin windows; do
	GOOS=$os CGO_ENABLED=0 go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}	{{.Dir}}{{end}}{{end}}' ./cmd/opengrok-go-mcp
done | sort -u | while IFS=$'\t' read -r module dir; do
	files=$(find "$dir" -maxdepth 1 -type f \( -iname 'license*' -o -iname 'licence*' -o -iname 'notice*' -o -iname 'copying*' \) | sort)
	[ -n "$files" ] || { echo "no license file in $module" >&2; exit 1; }
	while IFS= read -r file; do print "$module" "$file"; done <<<"$files"
done

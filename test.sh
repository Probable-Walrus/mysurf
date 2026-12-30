#!/usr/bin/env bash
# All tests. Needs Go and Node; no internet, Steam or game.
set -euo pipefail
cd "$(dirname "$0")/launcher"
start=$SECONDS
unformatted=$(gofmt -l .); [ -z "$unformatted" ] || { echo "Run gofmt -w on: $unformatted"; exit 1; }
go vet ./...
go test -count=1 ./...
(cd web && npm test --silent)
GOOS=windows GOARCH=amd64 go vet ./... # it must also compile for Windows
echo "All tests passed in $((SECONDS - start)) seconds."

#!/usr/bin/env bash
# dist/surf.exe is the app, dist/surf-dev.exe the same with a console for the dev commands.
set -euo pipefail
cd "$(dirname "$0")/launcher"
mkdir -p ../dist
export GOOS=windows GOARCH=amd64 CGO_ENABLED=0
go build -trimpath -ldflags "-s -w -H windowsgui -X main.gui=1" -o ../dist/surf.exe .
go build -trimpath -ldflags "-s -w" -o ../dist/surf-dev.exe .
ls -lh ../dist/*.exe

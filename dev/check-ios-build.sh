#!/usr/bin/env bash
# pkg/ is the API the iOS app builds against (spec D10). Go treats GOOS=ios as
# darwin, so a darwin-only file reaching pkg/ would compile here and fail on a
# phone; the boundary test in pkg/ catches that without a compiler, this
# catches anything else that does not build.
# CGO_ENABLED=0 skips a cgo file; the boundary test bans cgo in pkg/ instead.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
GOOS=ios GOARCH=arm64 CGO_ENABLED=0 go build ./pkg/...
echo "pkg/ builds for ios/arm64"

#!/usr/bin/env bash
# pkg/ is the API the iOS app builds against (spec D10). Go treats GOOS=ios as
# darwin, so a darwin-only file reaching pkg/ would compile here and fail on a
# phone; the boundary test in pkg/ catches that without a compiler, this
# catches anything else that does not build.
# CGO_ENABLED=0 skips a cgo file; the boundary test bans cgo in pkg/ instead.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
GOOS=ios GOARCH=arm64 CGO_ENABLED=0 go build ./pkg/...
# A program that makes its own connections links no encryption of Go's: package
# web says why. One import of net/http or of a hash would bring all of it back.
crypto=$(GOOS=ios GOARCH=arm64 CGO_ENABLED=0 go list -tags antler_carried -deps ./pkg/... |
  grep -E '^(crypto(/|$)|net/http(/|$)|vendor/golang.org/x/crypto|golang.org/x/crypto)' || true)
if [ -n "$crypto" ]; then
  echo "with antler_carried, pkg/ still links: $crypto" >&2; exit 1
fi
go vet -tags antler_carried ./pkg/transport/web ./pkg/forge/gitlabv4/pathsum
go test -tags antler_carried ./pkg/transport/web ./pkg/forge/gitlabv4/pathsum
echo "pkg/ builds for ios/arm64"
